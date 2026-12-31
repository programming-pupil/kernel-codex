package kcodex_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 60: what the user says may have pictures in it.

// TestInputOnTheWire, at both layers: a prompt with a file in it and one
// steered in with a picture from memory.
func TestInputOnTheWire(t *testing.T) {
	file := gray(t, 64, 48)
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.png")
			if err := os.WriteFile(path, file, 0o600); err != nil {
				t.Fatal(err)
			}
			g := modeltest.NewGate()
			h := kcodextest.New(t, l, modeltest.Answer("一片灰。").Hold(0, g), modeltest.Answer("也是灰的。"))
			ended := make(chan error, 1)
			go func() {
				_, err := h.Session.RunInput(t.Context(), kcodex.Input{kcodex.InputFile(path), kcodex.InputText("这是什么？")}, kcodex.SettingsUpdate{}, nil)
				ended <- err
			}()
			g.Wait(t)
			if err := h.Session.SteerInput(t.Context(), kcodex.Input{kcodex.InputImage(file), kcodex.InputText("这张呢？")}); err != nil {
				t.Fatal(err)
			}
			g.Open()
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			in := h.Prompts()[1].Input
			b, err := json.Marshal([]codexapi.Item{in[len(in)-1], in[0]})
			if err != nil {
				t.Fatal(err)
			}
			url := images.DataURL("image/png", file)
			if got := in[len(in)-1].Content; len(got) != 4 || got[0].Text != "<image name=[Image #1]>" || got[1].ImageURL != url || got[3].Text != "这张呢？" {
				t.Errorf("steered in: %.300s", b)
			}
			if got := modeltest.Snapshot(at(h.Prompts(), path, "/shop/a.png")); !strings.Contains(got, `<image name=[Image #1] path="/shop/a.png">[image]</image>这是什么？`) || strings.Contains(got, "base64") {
				t.Errorf("the requests:\n%s", got)
			}
		})
	}
}

// at is prompts with name for the path of a file in what is said. The directory of a test is
// another on each machine, and a snapshot keeps the start of a line: after a long path nothing
// would be left of what comes behind it.
func at(prompts []model.Prompt, path, name string) []model.Prompt {
	prompts = slices.Clone(prompts)
	for i := range prompts {
		in := slices.Clone(prompts[i].Input)
		for j := range in {
			in[j].Content = slices.Clone(in[j].Content)
			for k := range in[j].Content {
				in[j].Content[k].Text = strings.ReplaceAll(in[j].Content[k].Text, path, name)
			}
		}
		prompts[i].Input = in
	}
	return prompts
}

// TestInputStaysInTheHistory: the picture of a prompt is as much of the
// conversation as its words: the session rolled back, one forked from it,
// one resumed send it again, byte for byte, the file long gone.
func TestInputStaysInTheHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(path, gray(t, 64, 48), 0o600); err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Answer("一片灰。"), modeltest.Answer("二。"),
		modeltest.Answer("回滚以后。"), modeltest.Answer("分叉。"), modeltest.Answer("恢复。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6.2-sol", SessionsDir: filepath.Join(t.TempDir(), "sessions")})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	if _, err := s.RunInput(t.Context(), kcodex.Input{kcodex.InputFile(path), kcodex.InputText("这是什么？")}, kcodex.SettingsUpdate{}, nil); err != nil {
		t.Fatal(err)
	}
	run(t, s, "第二轮")
	first := m.Prompts()[1].Input
	shown := first[:len(first)-1]
	if b, _ := json.Marshal(shown); !bytes.Contains(b, []byte(`{"type":"input_image","image_url":"data:image/png;base64,`)) {
		t.Fatalf("the second turn's request has no picture: %s", b)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	back, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
	if err != nil {
		t.Fatal(err)
	}
	run(t, back, "换个问法")
	fork, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Through: "1"})
	if err != nil {
		t.Fatal(err)
	}
	run(t, fork, "分出去")
	if err := fork.Close(); err != nil {
		t.Fatal(err)
	}
	if err := back.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := a.ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	run(t, again, "接着说")
	for i, what := range []string{"rolled back", "forked", "resumed"} {
		if in := m.Prompts()[2+i].Input; !prefix(t, in, shown) {
			t.Errorf("%s, the session does not start its request with what the picture's turn left", what)
		}
	}
}

// TestInputRefused: a file that is no picture runs no turn, and leaves the
// session as it was.
func TestInputRefused(t *testing.T) {
	h := kcodextest.New(t, kcodextest.Engine, modeltest.Answer("好。"))
	_, err := h.Session.RunInput(t.Context(), kcodex.Input{kcodex.InputImage([]byte("%PDF-1.7")), kcodex.InputText("总结")}, kcodex.SettingsUpdate{}, nil)
	if err == nil || !strings.Contains(err.Error(), "its content is not an image but application/pdf") {
		t.Errorf("RunInput: %v", err)
	}
	if err := h.Session.SteerInput(t.Context(), kcodex.Input{kcodex.InputText("改一下")}); !errors.Is(err, kcodex.ErrNoTurn) {
		t.Errorf("SteerInput: %v", err)
	}
	if _, err := h.Run("你好"); err != nil {
		t.Fatal(err)
	}
	if n := len(h.Prompts()); n != 1 {
		t.Errorf("%d requests", n)
	}
}

// TestPictureOverAWebSocket: carried on, a request has only what is new:
// the picture goes up once. A model that takes none is sent the history
// anew, without it; the first model, back again, needs it once more.
func TestPictureOverAWebSocket(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("一片灰。"), modeltest.Answer("64x48。"), modeltest.Answer("看不到。"), modeltest.Answer("灰的。"))
	sock := &model.WebSocket{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test"}}
	defer sock.Close()
	c := models.BundledCatalog()
	for i := range c.Models {
		if c.Models[i].Slug == "gpt-6-sol" {
			c.Models[i].InputModalities = []string{"text"}
		}
	}
	a, err := kcodex.New(kcodex.Config{Model: sock, ModelName: "gpt-6-luna", Catalog: &c})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	if _, err := s.RunInput(t.Context(), kcodex.Input{kcodex.InputImage(gray(t, 64, 48)), kcodex.InputText("这是什么？")}, kcodex.SettingsUpdate{}, nil); err != nil {
		t.Fatal(err)
	}
	run(t, s, "多大？")
	for _, to := range []string{"gpt-6-sol", "gpt-6-luna"} {
		if _, err := s.RunWith(t.Context(), "现在呢？", kcodex.SettingsUpdate{Model: kcodex.Value(to)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, r := range srv.Requests() {
		if r.Handshake {
			continue
		}
		b, _ := json.Marshal(r.Input)
		switch {
		case bytes.Contains(b, []byte("base64")):
			got = append(got, "picture")
		case bytes.Contains(b, []byte("image content omitted")):
			got = append(got, "a line")
		default:
			got = append(got, "neither")
		}
	}
	if s := strings.Join(got, ", "); s != "picture, neither, a line, picture" {
		t.Errorf("the requests carry: %s", s)
	}
}
