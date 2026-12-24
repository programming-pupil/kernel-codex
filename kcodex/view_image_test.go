package kcodex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// gray is a PNG of w by h pixels.
func gray(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestViewImageOnTheWire, at both layers: the model asks for a file and
// for one that is not there, in one reply; the next request has the
// picture for the first and the error for the second. Lesson 59.
func TestViewImageOnTheWire(t *testing.T) {
	file := gray(t, 64, 48)
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.png"), file, 0o600); err != nil {
				t.Fatal(err)
			}
			look := modeltest.Call("call_1", "view_image", `{"path":"a.png"}`)
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Cwd: dir, Tools: []kcodex.Tool{kcodex.ViewImage(nil)}}},
				modeltest.Calls(look, modeltest.Call("call_2", "view_image", `{"path":"b.png"}`)), modeltest.Answer("一片灰。"))
			if _, err := h.Run("a.png 里是什么？"); err != nil {
				t.Fatal(err)
			}
			in := h.Prompts()[1].Input
			want := codexapi.ToolResult(look, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart(images.DataURL("image/png", file))}})
			if got := in[len(in)-2]; !reflect.DeepEqual(got, want) {
				t.Errorf("the model gets %+v, want %+v", got, want)
			}
			if got := in[len(in)-1]; !strings.HasPrefix(got.Output, "error: unable to locate image at `") || got.OutputParts != nil {
				t.Errorf("and %+v", got)
			}
			if log := h.Timeline(); !strings.Contains(log, "[image]") || strings.Contains(log, "base64") {
				t.Errorf("the record of the turn:\n%s", log)
			}
		})
	}
}

// TestPictureStaysInTheHistory: a picture is as much of the conversation
// as the words are: the session resumed from its file, one forked from it
// and one rolled back to it send it again, byte for byte.
func TestPictureStaysInTheHistory(t *testing.T) {
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "a.png"), gray(t, 64, 48), 0o600); err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "view_image", `{"path":"a.png"}`)), modeltest.Answer("一片灰。"),
		modeltest.Answer("二。"), modeltest.Answer("回滚以后。"), modeltest.Answer("分叉。"), modeltest.Answer("恢复。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6.2-sol", Cwd: work, Tools: []kcodex.Tool{kcodex.ViewImage(nil)},
		SessionsDir: filepath.Join(t.TempDir(), "sessions")})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	run(t, s, "a.png 里是什么？")
	run(t, s, "第二轮")
	first := m.Prompts()[2].Input // with the picture, its answer, and the second turn's words
	shown := first[:len(first)-1]
	if b, _ := json.Marshal(shown); !bytes.Contains(b, []byte(`"output":[{"type":"input_image","image_url":"data:image/png;base64,`)) {
		t.Fatalf("the second turn's request has no picture: %s", b)
	}
	// Whatever becomes of the file, the conversation has the picture.
	if err := os.Remove(filepath.Join(work, "a.png")); err != nil {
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
		if in := m.Prompts()[3+i].Input; !prefix(t, in, shown) {
			t.Errorf("%s, the session does not start its request with what the picture's turn left", what)
		}
	}
}

// TestOwnPictures: a program's own tool shows pictures through the
// facade; one is made smaller for the model, and the model is told; over
// Chat Completions, which has no place for them, it reads why there are
// none, and the turn goes on.
func TestOwnPictures(t *testing.T) {
	plot := kcodex.NewPartsTool(kcodex.FunctionTool("plot", "Draws the numbers.",
		json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)),
		func(context.Context, struct{}) (kcodex.ToolResult, error) {
			return kcodex.ToolResult{Parts: []kcodex.ContentPart{kcodex.TextPart("7 points"), kcodex.ImagePart(gray(t, 2560, 64))}}, nil
		})
	for l, want := range map[kcodextest.Layer]string{
		kcodextest.HTTP: "7 points\n[image]\nThe image was resized from 2560x64 to 2048x51 pixels.",
		kcodextest.Chat: "7 points\nimage content omitted because the Chat Completions API takes no images in the result of a tool",
	} {
		t.Run(l.String(), func(t *testing.T) {
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Tools: []kcodex.Tool{plot}}},
				modeltest.Calls(modeltest.Call("call_1", "plot", `{}`)), modeltest.Answer("七个点。"))
			if _, err := h.Run("画出来"); err != nil {
				t.Fatal(err)
			}
			in := h.Prompts()[1].Input
			if got := in[len(in)-1].Result().String(); got != want {
				t.Errorf("the model reads %q, want %q", got, want)
			}
		})
	}
}
