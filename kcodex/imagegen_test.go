package kcodex_test

import (
	"fmt"
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 69: Config.ImageGen and Config.Drawer.

// TestWhoDraws: the Agent that asks OpenAI's own API has the pictures made
// there; one that asks another address has to say where, and a model that
// takes no picture from a tool does not get the tool.
func TestWhoDraws(t *testing.T) {
	const gw = "https://gw.test/v1"
	gateway := &codexapi.Client{BaseURL: gw}
	const nobody = "kcodex: Config.Tools has ImageGen, and there is no Config.Drawer to make the pictures"
	for _, tt := range []struct {
		name    string
		cfg     kcodex.Config
		err     string
		offered bool
	}{
		{"OpenAI", kcodex.Config{APIKey: "test"}, "", true},
		{"a gateway", kcodex.Config{APIKey: "test", BaseURL: gw}, nobody, false},
		{"a gateway that has it", kcodex.Config{APIKey: "test", BaseURL: gw, Drawer: gateway}, "", true},
		{"a Model of one's own", kcodex.Config{Model: model.Streaming{Client: gateway}}, nobody, false},
		{"Chat Completions", kcodex.Config{Model: model.Chat{Client: gateway}, Drawer: gateway}, "", false},
		{"a quality there is not", kcodex.Config{APIKey: "test", ImageGen: kcodex.ImageGenConfig{Quality: "best"}},
			`kcodex: Config.ImageGen: quality "best" is none of low, medium, high, xhigh, max, auto`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg.ModelName, tt.cfg.Tools = "gpt-6-luna", []kcodex.Tool{kcodex.ImageGen(nil)}
			a, err := kcodex.New(tt.cfg)
			if tt.err != "" {
				if err == nil || err.Error() != tt.err {
					t.Errorf("%v, want %s", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			ts, err := a.ToolsFor("gpt-6-luna")
			if err != nil || (len(ts) == 1) != tt.offered {
				t.Errorf("%d tools, %v", len(ts), err)
			}
		})
	}
}

// TestImageGenForked: a picture belongs to the session it was made in; a
// fork has it in its history, with its path, and changes it. What it makes
// goes into a directory of its own.
func TestImageGenForked(t *testing.T) {
	draw := func(id, args string) modeltest.Reply {
		it := modeltest.Call(id, "imagegen", args)
		it.Namespace = "image_gen"
		return modeltest.Calls(it)
	}
	dir := t.TempDir()
	white, blue := apitest.Picture(64, 40, color.White), apitest.Picture(64, 40, color.RGBA{B: 200, A: 255})
	var made string
	api := apitest.New(t, draw("call_1", `{"prompt":"a mug"}`), modeltest.Answer("画好了。"))
	api.ServeImages(func(n int, _ codexapi.ImageRequest) apitest.ImageReply {
		return apitest.ImageReply{Image: [][]byte{white, blue}[n-1]}
	})
	client := &codexapi.Client{BaseURL: api.URL(), APIKey: "test"}
	newAgent := func(m model.Model) *kcodex.Agent {
		a, err := kcodex.New(kcodex.Config{Model: m, Drawer: client, ModelName: "gpt-6-luna", Tools: []kcodex.Tool{kcodex.ImageGen(nil)},
			SessionsDir: filepath.Join(dir, "sessions"), ImageGen: kcodex.ImageGenConfig{Dir: filepath.Join(dir, "pictures"), Quality: "low"}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	ask := func(s *kcodex.Session, q string) {
		t.Helper()
		if _, err := s.Run(t.Context(), q, func(ev kcodex.Event) {
			if d, ok := ev.(kcodex.ImageDrawn); ok {
				made = d.Path
			}
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s := newAgent(model.Streaming{Client: client}).Start(t.Context())
	ask(s, "画一只杯子")
	first := filepath.Join(dir, "pictures", s.ID(), "call_1.png")
	if made != first {
		t.Fatalf("made %q, want %q", made, first)
	}
	m := modeltest.New(t, draw("call_2", `{"prompt":"make it blue","num_last_images_to_include":1}`),
		draw("call_3", fmt.Sprintf(`{"prompt":"make it blue","referenced_image_paths":[%q]}`, first)), modeltest.Answer("换好了。"))
	f, err := newAgent(m).Fork(t.Context(), s.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	ask(f, "换成蓝色")
	if want := filepath.Join(dir, "pictures", f.ID(), "call_3.png"); made != want || f.ID() == s.ID() {
		t.Errorf("the fork made %q, want %q", made, want)
	}
	in := m.Prompts()[1].Input
	if said := in[len(in)-1].Output; !strings.Contains(said, fmt.Sprintf("1. %q, made by image_gen.imagegen", first)) {
		t.Errorf("asked for the last one: %s", said)
	}
	if got := api.Drawn(); len(got) != 2 || len(got[1].Images) != 1 || got[1].Header.Get("Authorization") != "Bearer test" {
		t.Errorf("%d requests for a picture", len(got))
	}
}
