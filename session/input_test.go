package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 60: what the user says may have pictures in it.

// seen is the user's messages in items that have a picture, a line for
// each part: "PNG 640x480" for the picture, its words otherwise.
func seen(items []codexapi.Item) []string {
	var out []string
	for _, it := range items {
		if it.Role != "user" || !slices.ContainsFunc(it.Content, func(p codexapi.ContentPart) bool { return p.Type == "input_image" }) {
			continue
		}
		for _, p := range it.Content {
			s := p.Text
			if p.Type == "input_image" {
				s = strings.Join(strings.SplitN(images.Describe(p.ImageURL), ", ", 3)[:2], " ")
			}
			out = append(out, s)
		}
	}
	return out
}

// TestPictureOnEveryRoad: however a message with a picture comes into the
// conversation, the next request has it, as it can be sent, and the
// session's file, and the first request of a session that goes on from
// that file.
func TestPictureOnEveryRoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(path, flat(t, 2560, 64), 0o600); err != nil { // the model takes 2048 at most
		t.Fatal(err)
	}
	in := userinput.Input{userinput.File(path), userinput.Text("这是什么？")}
	want := []string{`<image name=[Image #1] path="` + path + `">`, "PNG 2048x51",
		"The image was resized from 2560x64 to 2048x51 pixels.", "</image>", "这是什么？"}

	for _, tt := range []struct {
		name string
		asks int                                                        // the requests the road takes
		road func(t *testing.T, cfg Config, g *modeltest.Gate) *Session // brings in, and lets the turn end
	}{
		{"starts a turn", 1, func(t *testing.T, cfg Config, g *modeltest.Gate) *Session {
			s := Start(t.Context(), cfg)
			start, err := s.StartTurnInput(t.Context(), in, SettingsUpdate{})
			if err != nil {
				t.Fatal(err)
			}
			g.Open()
			complete(t, s, start.TurnID)
			return s
		}},
		{"starts a turn there is no room for", 0, func(t *testing.T, cfg Config, _ *modeltest.Gate) *Session {
			cfg.Admit = func(context.Context, string) (func(), error) { return nil, errors.New("no room") }
			s := Start(t.Context(), cfg)
			start, err := s.StartOrSteerInput(t.Context(), in, SettingsUpdate{})
			if err != nil {
				t.Fatal(err)
			}
			if done := complete(t, s, start.TurnID); done.Err == nil {
				t.Fatal("the turn ran")
			}
			return s
		}},
		{"steered into a turn", 2, func(t *testing.T, cfg Config, g *modeltest.Gate) *Session {
			s := Start(t.Context(), cfg)
			id := held(t, s, g, "先看看目录")
			if r, err := s.SteerInput(t.Context(), in, id); err != nil || !r.Steered {
				t.Fatalf("SteerInput: %+v, %v", r, err)
			}
			g.Open()
			complete(t, s, id)
			return s
		}},
		{"steered into a turn that asks no model", 0, func(t *testing.T, cfg Config, _ *modeltest.Gate) *Session {
			s := Start(t.Context(), cfg)
			flag := filepath.Join(t.TempDir(), "go")
			id := shell(t, s, waitFor(flag))
			for {
				if _, ok := next(t, s).Msg.(ShellStarted); ok {
					break
				}
			}
			if r, err := s.StartOrSteerInput(t.Context(), in, SettingsUpdate{}); err != nil || !r.Steered {
				t.Fatalf("StartOrSteerInput: %+v, %v", r, err)
			}
			release(t, flag)
			complete(t, s, id)
			return s
		}},
		{"suspended before it is written down", 0, func(t *testing.T, cfg Config, _ *modeltest.Gate) *Session {
			asked := make(chan struct{})
			cfg.Admit = func(ctx context.Context, _ string) (func(), error) {
				close(asked)
				<-ctx.Done()
				<-t.Context().Done() // left behind: it never gets to write
				return nil, ctx.Err()
			}
			s := Start(t.Context(), cfg)
			start, err := s.StartTurnInput(t.Context(), in, SettingsUpdate{})
			if err != nil {
				t.Fatal(err)
			}
			<-asked
			if out, err := s.Suspend(t.Context()); err != nil || out.TurnID != start.TurnID {
				t.Fatalf("Suspend = %+v, %v", out, err)
			}
			return nil // over
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := modeltest.NewGate()
			m := modeltest.New(t, []modeltest.Reply{modeltest.Answer("一。").Hold(0, g), modeltest.Answer("二。")}[:tt.asks]...)
			cfg := config(m)
			cfg.Rollout = newRollout(t, t.TempDir(), nil)
			s := tt.road(t, cfg, g)
			if s != nil {
				if got := seen(s.history.ForPrompt()); !reflect.DeepEqual(got, want) {
					t.Errorf("in the history\n%q\nwant\n%q", got, want)
				}
				if err := s.ShutdownAndWait(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if ps := m.Prompts(); len(ps) > 0 {
				if got := seen(ps[len(ps)-1].Input); !reflect.DeepEqual(got, want) {
					t.Errorf("the last request has\n%q\nwant\n%q", got, want)
				}
			}
			m2 := modeltest.New(t, modeltest.Answer("还在。"))
			s2, _ := resume(t, cfg.Rollout.Path(), config(m2))
			runTurn(t, s2, "再看看")
			if got := seen(m2.Prompts()[0].Input); !reflect.DeepEqual(got, want) {
				t.Errorf("after a resume it is sent\n%q\nwant\n%q", got, want)
			}
		})
	}
}

// TestInputThatCannotBeRead: the caller gets the error, and nothing else
// happens: no turn, no request, no file, and the change of settings that
// came with it is not made.
func TestInputThatCannotBeRead(t *testing.T) {
	m := modeltest.New(t)
	cfg := config(m)
	dir := t.TempDir()
	cfg.Rollout = newRollout(t, dir, nil)
	s := Start(t.Context(), cfg)
	next(t, s) // SessionConfigured
	in := userinput.Input{userinput.File(filepath.Join(dir, "none.png")), userinput.Text("这是什么？")}
	u := SettingsUpdate{Model: Value("gpt-6.1-sol")}
	for name, submit := range map[string]func() (TurnStart, error){
		"StartTurnInput":    func() (TurnStart, error) { return s.StartTurnInput(t.Context(), in, u) },
		"StartOrSteerInput": func() (TurnStart, error) { return s.StartOrSteerInput(t.Context(), in, u) },
		"SteerInput":        func() (TurnStart, error) { return s.SteerInput(t.Context(), in, "1") },
	} {
		if r, err := submit(); !errors.Is(err, os.ErrNotExist) || r != (TurnStart{}) {
			t.Errorf("%s: %+v, %v", name, r, err)
		}
	}
	if got := s.Settings().Model; got != "gpt-6-luna" {
		t.Errorf("the model is %s", got)
	}
	if evs := queued(s); len(evs) > 0 {
		t.Errorf("events: %q", describeAll(evs))
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Errorf("files: %v, %v", files, err)
	}
}

// TestInputTakenAsItWas: the file changes while the message waits for the
// turn's next request: the model gets the picture the user attached.
func TestInputTakenAsItWas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(path, flat(t, 640, 480), 0o600); err != nil {
		t.Fatal(err)
	}
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("一。").Hold(0, g), modeltest.Answer("二。"))
	s := Start(t.Context(), config(m))
	id := held(t, s, g, "先看看目录")
	if _, err := s.SteerInput(t.Context(), userinput.Input{userinput.File(path)}, id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, flat(t, 32, 32), 0o600); err != nil {
		t.Fatal(err)
	}
	g.Open()
	complete(t, s, id)
	if got := seen(m.Prompts()[1].Input); len(got) != 3 || got[1] != "PNG 640x480" {
		t.Errorf("sent %q", got)
	}
}

// TestEstimateCountsTheUsersPictures: a picture in a message of the user's
// counts by its size in pixels, as one in a tool's result does.
func TestEstimateCountsTheUsersPictures(t *testing.T) {
	in, err := userinput.Input{userinput.Image(flat(t, 1024, 1024)), userinput.Text("看看")}.Load(images.High)
	if err != nil {
		t.Fatal(err)
	}
	it := in.Message()
	url := it.Content[1].ImageURL
	if n := itemTokens(it); n < 1229 || n > 1229+80 || it.Content[1].ImageURL != url {
		t.Errorf("%d tokens for a picture of 1229 and few words", n)
	}
}

// TestReadyImagesCopies: the items it is given are the caller's still.
func TestReadyImagesCopies(t *testing.T) {
	url := images.FileURL(flat(t, 7000, 64))
	in := []codexapi.Item{{Type: "message", Role: "user", Content: []codexapi.ContentPart{codexapi.ImagePart(url)}}}
	if out := readyImages(in, images.High); len(out[0].Content) != 2 {
		t.Errorf("not made smaller: %d parts", len(out[0].Content))
	}
	if len(in[0].Content) != 1 || in[0].Content[0].ImageURL != url {
		t.Error("the caller's item was changed")
	}
}
