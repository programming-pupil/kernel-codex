package session

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// sighted is a catalog with a model that takes no pictures, "blind", its
// window small; every other takes them.
func sighted(name string) models.Info {
	info := models.Fallback(name)
	info.ContextWindow = 400_000
	if name == "blind" {
		info.InputModalities, info.ContextWindow = []string{"text"}, 10_000
	}
	return info
}

// lookedAt is cfg after a turn on gpt-6-luna with two pictures in it: one
// the user attached, one a tool showed.
func lookedAt(t *testing.T, cfg Config) *Session {
	t.Helper()
	cfg = showing(cfg, codexapi.TextPart("a chart"), codexapi.ImagePart(images.FileURL(flat(t, 320, 192))))
	cfg.Lookup = sighted
	s := Start(t.Context(), cfg)
	next(t, s)
	r, err := s.StartTurnInput(t.Context(),
		userinput.Input{userinput.Image(flat(t, 640, 480)), userinput.Text("对比一下")}, SettingsUpdate{})
	if err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, r.TurnID); done.Err != nil {
		t.Fatal(done.Err)
	}
	return s
}

// parts is every part of items that is a picture, or the line in the
// place of one.
func parts(items []codexapi.Item) []string {
	var out []string
	for _, it := range items {
		for _, p := range slices.Concat(it.Content, it.OutputParts) {
			switch {
			case p.Type == "input_image":
				out = append(out, images.Describe(p.ImageURL)[:len("PNG, 640x480")])
			case strings.HasPrefix(p.Text, "image content omitted"):
				out = append(out, p.Text)
			}
		}
	}
	return out
}

// TestPicturesAndABlindModel: on a model that takes none, a line stands in
// the place of each picture, and all else is as it was. The history keeps
// them: back on the first model, the request goes on from what it had. So
// does a session that goes on from the file.
func TestPicturesAndABlindModel(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(lookCall), modeltest.Answer("一样。"), modeltest.Answer("看不到。"), modeltest.Answer("一样。"))
	cfg := config(m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := lookedAt(t, cfg)
	switchTo(t, s, "blind")
	if done := turn(t, s, "第二张呢？"); done.Err != nil {
		t.Fatal(done.Err)
	}
	switchTo(t, s, "gpt-6-luna")
	if done := turn(t, s, "再看一次"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}

	const none = "image content omitted because you do not support image inputs"
	both := []string{"PNG, 640x480", "PNG, 320x192"}
	ps := m.Prompts()
	first, blind, back := ps[1].Input, ps[2].Input, ps[3].Input
	if got := parts(first); !reflect.DeepEqual(got, both) {
		t.Errorf("first: %q", got)
	}
	if got := parts(blind); !reflect.DeepEqual(got, []string{none, none}) {
		t.Errorf("on the blind model: %q", got)
	}
	var said []string
	for _, p := range blind[1].Content {
		said = append(said, p.Text)
	}
	if want := []string{"<image name=[Image #1]>", none, "</image>", "对比一下"}; !reflect.DeepEqual(said, want) {
		t.Errorf("the user's message there: %q", said)
	}
	if got := parts(back); !reflect.DeepEqual(got, both) || !hasPrefix(t, back, first) {
		t.Errorf("back on the first: %q, or not what it had", got)
	}

	m2 := modeltest.New(t, modeltest.Answer("一样。"))
	cfg2 := config(m2)
	cfg2.Lookup = sighted
	s2, _ := resume(t, cfg.Rollout.Path(), cfg2)
	runTurn(t, s2, "再看看")
	if got := parts(m2.Prompts()[0].Input); !reflect.DeepEqual(got, both) {
		t.Errorf("after a resume: %q", got)
	}
}

// TestPictureForABlindModel: attached for a model that takes none, a
// picture is not lost: the next model has it.
func TestPictureForABlindModel(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("看不到。"), modeltest.Answer("看到了。"))
	cfg := config(m)
	cfg.Lookup, cfg.Engine.ModelName = sighted, "blind"
	s := Start(t.Context(), cfg)
	next(t, s)
	r, err := s.StartTurnInput(t.Context(), userinput.Input{userinput.Image(flat(t, 640, 480))}, SettingsUpdate{})
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, r.TurnID)
	switchTo(t, s, "gpt-6-luna")
	turn(t, s, "现在呢？")
	for i, want := range []string{"image content omitted because you do not support image inputs", "PNG, 640x480"} {
		if got := parts(m.Prompts()[i].Input); len(got) != 1 || got[0] != want {
			t.Errorf("request %d: %q, want %q", i+1, got, want)
		}
	}
}

// TestLeftOutWithItsSize: the line on how much smaller a picture was made
// goes with the picture; words that only start like it stay.
func TestLeftOutWithItsSize(t *testing.T) {
	text := codexapi.TextPart
	said := text("The image was resized from what I sent?")
	in := readyParts([]codexapi.ContentPart{codexapi.ImagePart(images.FileURL(flat(t, 7000, 64))), text("看看"), said}, images.High, "")
	if len(in) != 4 || !strings.HasPrefix(in[1].Text, "The image was resized from 7000x64") {
		t.Fatalf("made ready: %.300v", in)
	}
	if got, want := without(in, "x"), []codexapi.ContentPart{text("image content omitted because x"), text("看看"), said}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestPicturesOverChatCompletions: that API takes the pictures of a
// message, and none in the result of a tool.
func TestPicturesOverChatCompletions(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(lookCall), modeltest.Answer("一样。"))
	cfg := config(m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := lookedAt(t, cfg)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	m2 := modeltest.New(t, modeltest.Answer("一样。"))
	cfg2 := config(chatty{m2})
	cfg2.Lookup = sighted
	s2, _ := resume(t, cfg.Rollout.Path(), cfg2)
	runTurn(t, s2, "再看看")
	want := []string{"PNG, 640x480",
		"image content omitted because the Chat Completions API takes no images in the result of a tool"}
	if got := parts(m2.Prompts()[0].Input); !reflect.DeepEqual(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

// TestBlindWarmup: a warmup sends the history as the turn after it does.
// With the pictures in it, the server would refuse it.
func TestBlindWarmup(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Calls(lookCall), modeltest.Answer("一样。"), modeltest.Answer("看不到。"))}
	s := lookedAt(t, config(m))
	switchTo(t, s, "blind")
	submit(t, s, Prewarm{})
	if done := turn(t, s, "第二张呢？"); done.Err != nil {
		t.Fatal(done.Err)
	}
	warm := m.warmed()
	if len(warm) != 1 {
		t.Fatalf("%d warmups", len(warm))
	}
	if sent := m.Prompts()[2].Input; !hasPrefix(t, sent, warm[0].Input) {
		t.Errorf("the warmup has %q, the turn %q", parts(warm[0].Input), parts(sent))
	}
}

// TestPicturesLeftOutTakeNoRoom: whether the history fits a smaller model
// goes by what that model is sent.
func TestPicturesLeftOutTakeNoRoom(t *testing.T) {
	m := modeltest.New(t, using(modeltest.Answer("一。"), 1000), modeltest.Answer("二。"))
	cfg := config(m)
	cfg.Lookup = sighted
	cfg.Engine.Model = &nth{Model: m, n: 2} // no reply counts the pictures
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "第一轮")
	var in userinput.Input
	for range 5 { // 2458 tokens each
		in = append(in, userinput.Image(flat(t, 2048, 1000)))
	}
	r, err := s.StartTurnInput(t.Context(), in, SettingsUpdate{})
	if err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, r.TurnID); done.Err == nil {
		t.Fatal("the turn's request went through")
	}
	if n := estimate(s.history.ForPrompt(), 0); n < 12_000 {
		t.Fatalf("the history holds %d tokens: it would fit anyway", n)
	}
	switchTo(t, s, "blind")
	if done := turn(t, s, "第三轮"); done.Err != nil {
		t.Errorf("the turn on the blind model: %v", done.Err)
	}
}
