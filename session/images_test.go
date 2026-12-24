package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
)

// flat is a PNG of w by h pixels, all black: a few hundred bytes.
func flat(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// chatty is a Model whose API is Chat Completions, as to what it carries.
type chatty struct{ model.Model }

func (chatty) Capabilities() model.Capabilities { return model.Chat{}.Capabilities() }

// showing is cfg with a tool that shows parts, whatever it is asked.
func showing(cfg Config, parts ...codexapi.ContentPart) Config {
	cfg.Engine.RunOutput = func(context.Context, codexapi.Item) (codexapi.Result, bool) {
		return codexapi.Result{Parts: parts}, true
	}
	return cfg
}

// lookCall is a call of the tool of these tests.
var lookCall = modeltest.Call("call_1", "lookup", `{}`)

// TestPicturesMadeReady: what a tool shows goes into the history as it
// can be sent: the next request has it so, and the session's file, and
// the request of a session that goes on from the file. The tool's own
// result, which ToolDone reports, stays as it was. Lesson 59. A picture
// left out only because the model, or its API, takes none is in the file
// all the same: the session that goes on from it, on a model that takes
// pictures, sends it. Lesson 60.
func TestPicturesMadeReady(t *testing.T) {
	small, big, wide := flat(t, 640, 480), flat(t, 2560, 64), flat(t, 7000, 64)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	url := func(b []byte) string { return images.DataURL("image/png", b) }
	entry := func(change func(*models.Info)) func(string) models.Info {
		return func(name string) models.Info {
			m := models.Fallback(name)
			if change != nil {
				change(&m)
			}
			return m
		}
	}
	original := entry(func(m *models.Info) { m.SupportsImageDetailOriginal = true })
	const omitted = "image content omitted because "
	for _, tt := range []struct {
		name   string
		lookup func(string) models.Info
		chat   bool
		url    string
		w, h   int    // of the picture sent; 0: none is
		note   string // the line after it, or, with no picture, how the line starts
	}{
		{"fits", original, false, url(small), 640, 480, ""},
		{"big, and the model takes it so", original, false, url(big), 2560, 64, ""},
		{"big, in Responses Lite's way", entry(func(m *models.Info) { m.UseResponsesLite = true }), false, url(big), 2560, 64, ""},
		{"big", entry(nil), false, url(big), 2048, 51, "The image was resized from 2560x64 to 2048x51 pixels."},
		{"big, no catalog", nil, false, url(big), 2048, 51, "The image was resized from 2560x64 to 2048x51 pixels."},
		{"too wide for any", original, false, url(wide), 6000, 55, "The image was resized from 7000x64 to 6000x55 pixels."},
		{"a JPEG that says it is a PNG", original, false, url(jpg.Bytes()), 64, 64, ""},
		{"cut short", original, false, url(small[:len(small)/2]), 0, 0, omitted + "it could not be processed: "},
		{"not base64", original, false, "data:image/png;base64,!", 0, 0, omitted + "it could not be processed: "},
		{"on the network", original, false, "https://example.com/a.png", 0, 0, omitted + "remote image URLs are not supported"},
		{"the model reads text only", entry(func(m *models.Info) { m.InputModalities = []string{"text"} }), false, url(small), 0, 0,
			omitted + "you do not support image inputs"},
		{"over Chat Completions", original, true, url(small), 0, 0,
			omitted + "the Chat Completions API takes no images in the result of a tool"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(lookCall), modeltest.Answer("看到了。"))
			cfg := showing(config(m), codexapi.TextPart("before"), codexapi.ImagePart(tt.url), codexapi.TextPart("after"))
			cfg.Lookup = tt.lookup
			if tt.chat {
				cfg.Engine.Model = chatty{m}
			}
			cfg.Rollout = newRollout(t, t.TempDir(), nil)
			s := Start(t.Context(), cfg)
			start, err := s.StartTurn(t.Context(), "看看")
			if err != nil {
				t.Fatal(err)
			}
			var shown []codexapi.ContentPart
			for {
				ev := next(t, s)
				if e, ok := ev.Msg.(TurnEvent); ok {
					if d, ok := e.Event.(engine.ToolDone); ok {
						shown = d.Parts
					}
				}
				if done, ok := ev.Msg.(TurnComplete); ok && ev.ID == start.TurnID {
					if done.Err != nil {
						t.Fatal(done.Err)
					}
					break
				}
			}
			if err := s.ShutdownAndWait(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(shown) != 3 || shown[1].ImageURL != tt.url {
				t.Errorf("ToolDone has other parts than the tool gave: %d", len(shown))
			}

			in := m.Prompts()[1].Input
			out := in[len(in)-1]
			parts := out.OutputParts
			if len(parts) < 3 || parts[0].Text != "before" || parts[len(parts)-1].Text != "after" {
				t.Fatalf("sent %s", codexapi.Result{Parts: parts}.String())
			}
			parts = parts[1 : len(parts)-1]
			if tt.w > 0 {
				w, h, ok := images.Size(parts[0].ImageURL)
				if !ok || w != tt.w || h != tt.h {
					t.Errorf("a picture of %dx%d was sent (%v), want %dx%d", w, h, ok, tt.w, tt.h)
				}
				parts = parts[1:]
			}
			switch {
			case tt.note == "" && len(parts) > 0:
				t.Errorf("sent besides: %+v", parts)
			case tt.note != "" && (len(parts) != 1 || parts[0].Type != "input_text" || !strings.HasPrefix(parts[0].Text, tt.note)):
				t.Errorf("sent %+v, want %q", parts, tt.note)
			}
			if strings.Contains(tt.name, "JPEG") && !strings.HasPrefix(out.OutputParts[1].ImageURL, "data:image/jpeg;") {
				t.Errorf("sent as %.30s", out.OutputParts[1].ImageURL)
			}

			m2 := modeltest.New(t, modeltest.Answer("还是那张。"))
			s2, _ := resume(t, cfg.Rollout.Path(), config(m2))
			runTurn(t, s2, "再看看")
			got := m2.Prompts()[0].Input[len(in)-1]
			if strings.Contains(tt.note, "you do not support") || tt.chat {
				if p := got.OutputParts; len(p) != 3 || p[1].ImageURL != url(small) {
					t.Errorf("after a resume the picture is gone: %.300v", got)
				}
				return
			}
			if !reflect.DeepEqual(got, out) {
				t.Errorf("after a resume it is sent\n%.300v\nwant\n%.300v", got, out)
			}
		})
	}
}

// TestTurnKnowsItsImages: a call is told how big a picture may be in its
// turn, and it changes with the model, from the next turn on.
func TestTurnKnowsItsImages(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(lookCall), modeltest.Answer("一。"),
		modeltest.Calls(lookCall), modeltest.Answer("二。"))
	cfg := config(m)
	cfg.Lookup = func(name string) models.Info {
		info := models.Fallback(name)
		if name == "blind" {
			info.InputModalities = []string{"text"}
		}
		return info
	}
	var got []string
	cfg.Engine.RunOutput = func(ctx context.Context, _ codexapi.Item) (codexapi.Result, bool) {
		turn := tools.TurnOf(ctx)
		got = append(got, fmt.Sprintf("%+v %s", turn.Images, turn.NoImages))
		return codexapi.Result{Text: "ok"}, true
	}
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "一")
	switchTo(t, s, "blind")
	turn(t, s, "二")
	want := []string{fmt.Sprintf("%+v ", images.High), "{MaxSide:0 MaxPatches:0} you do not support image inputs"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestEstimateCountsPicturesByPixels: a picture nobody has counted yet
// counts by its size in pixels. This one, noise that does not compress,
// has 900 KB of base64; by the byte it would be 230,000 tokens, and the
// turn on a model with a smaller window would be refused for nothing.
func TestEstimateCountsPicturesByPixels(t *testing.T) {
	noise := image.NewRGBA(image.Rect(0, 0, 320, 544)) // 10 by 17 patches: 204 tokens
	r := rand.New(rand.NewPCG(59, 0))
	for i := range noise.Pix {
		noise.Pix[i] = byte(r.Uint32())
	}
	noise.Set(0, 0, color.RGBA{}) // not opaque: 4 bytes a pixel
	var b bytes.Buffer
	if err := png.Encode(&b, noise); err != nil {
		t.Fatal(err)
	}
	url := images.DataURL("image/png", b.Bytes())
	it := codexapi.ToolResult(lookCall, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart(url)}})
	if n := itemTokens(it); n < 204 || n > 250 || it.OutputParts[0].ImageURL != url {
		t.Errorf("%d tokens for a picture of 204, of %d bytes", n, len(url))
	}
	unknown := codexapi.ToolResult(lookCall, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart("data:image/webp;base64,AAAA")}})
	if n := itemTokens(unknown); n < 3000 || n > 3050 {
		t.Errorf("%d tokens for a picture whose size cannot be told", n)
	}

	// The same through a session: the turn is stopped once the picture is
	// in, so no reply counts it, and the next asks a smaller model.
	m := modeltest.New(t, using(modeltest.Answer("一。"), 200_000), modeltest.Calls(lookCall), modeltest.Answer("三。"))
	cfg := showing(catalogConfig(m), codexapi.ImagePart(url))
	cfg.Engine.ModelName = "gpt-6.1-sol"
	g := &nth{Model: m, n: 3}
	cfg.Engine.Model = g
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "第一轮")
	start, err := s.StartTurn(t.Context(), "看图")
	if err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, start.TurnID); done.Err == nil {
		t.Fatal("the turn's second request went through")
	}
	switchTo(t, s, "gpt-6-luna")
	if done := turn(t, s, "第三轮"); done.Err != nil {
		b, _ := json.Marshal(it)
		t.Errorf("the turn on gpt-6-luna: %v (the picture's item has %d bytes)", done.Err, len(b))
	}
}

// nth is a Model whose n-th request fails for good.
type nth struct {
	model.Model
	n, asked int
}

func (f *nth) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if f.asked++; f.asked == f.n {
		return nil, &model.Unsupported{What: "the third request"}
	}
	return f.Model.Stream(ctx, p)
}
