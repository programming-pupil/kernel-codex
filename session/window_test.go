package session

import (
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 97: what a session learns of how much its models take.

func TestWindows(t *testing.T) {
	vllm := func(limit, had int64) model.TooLong { return model.TooLong{Limit: limit, Had: had} }
	type refused struct {
		size int64
		long model.TooLong
	}
	for _, tt := range []struct {
		name    string
		window  int64 // by the catalog
		refused []refused
		want    int64
		told    int64
	}{
		{"nothing yet", 272_000, nil, 272_000, 0},
		{"no more than what it refused", 272_000, []refused{{40_000, model.TooLong{}}}, 40_000, 40_000},
		{"the smallest of those", 272_000, []refused{{40_000, model.TooLong{}}, {30_000, model.TooLong{}}, {60_000, model.TooLong{}}}, 30_000, 30_000},
		{"it says how much", 272_000, []refused{{40_000, vllm(32_768, 0)}}, 32_768, 32_768},
		{"and how much that was, by its own count", 272_000, []refused{{40_000, vllm(32_768, 50_000)}}, 26_214, 26_214},
		{"what it says is more than what it refused", 272_000, []refused{{40_000, vllm(272_000, 0)}}, 40_000, 40_000},
		{"more than the catalog says", 32_000, []refused{{40_000, model.TooLong{}}}, 32_000, 0},
		{"a guess that was a little short", 272_000, []refused{{260_000, model.TooLong{}}}, 260_000, 0},
		{"nobody said how large it is", 0, []refused{{40_000, model.TooLong{}}}, 40_000, 40_000},
		{"too many bytes", 272_000, []refused{{40_000, model.TooLong{Bytes: true}}}, 272_000, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var w windows
			for _, r := range tt.refused {
				w.refused("m", r.size, r.long)
			}
			m := w.on("m", models.Info{Slug: "m", ContextWindow: tt.window})
			if got := m.ResolvedContextWindow(); got != tt.want {
				t.Errorf("the window is %d, want %d", got, tt.want)
			}
			if got := w.news("m", tt.window); got != tt.told {
				t.Errorf("the user is told %d, want %d", got, tt.told)
			}
			if got := w.news("m", tt.window); got != 0 {
				t.Errorf("the user is told %d again", got)
			}
			if got := w.on("other", models.Info{ContextWindow: 1_000_000}).ResolvedContextWindow(); got != 1_000_000 {
				t.Errorf("another model's window is %d", got)
			}
		})
	}
}

func warnings(evs []Event) (out []string) {
	for _, w := range of[engine.Warning](evs) {
		out = append(out, w.Message)
	}
	return out
}

// TestWindowLearned: the server finds the request for the summary too long, and takes a
// shorter one. The session has a line then, and keeps to it. What it knows is what the
// server refused, not what it takes, so that may happen again, a little lower: but no
// turn fails for it, and it gets less.
func TestWindowLearned(t *testing.T) {
	srv := &strict{reply: asksFor(1)}
	s, _ := against(t, srv, 6_000, window(272_000, 0))
	for range 4 {
		hears(t, s, "查一个")
	}
	srv.limit = 24_000
	evs, done := compactNow(t, s, "")
	if done.Err != nil {
		t.Fatal(done.Err)
	}
	if w := warnings(evs); len(w) == 0 || !strings.Contains(w[0], "kcodex took it for 272000") {
		t.Errorf("the user reads %q", w)
	}
	n := len(srv.got)
	for i := range 20 {
		if done := ended(hears(t, s, "查一个")); done.Err != nil {
			t.Fatalf("turn %d: %v", i, done.Err)
		}
	}
	again := 0
	for _, g := range srv.got[n:] {
		if strings.HasSuffix(g, "refused") {
			again++
		}
	}
	if w := s.Model().ResolvedContextWindow(); again > 2 || w < 24_000 || w > 27_000 {
		t.Errorf("refused %d times more, and the window is taken for %d: %q", again, w, srv.got[n:])
	}
}

// TestWindowNotLearned: a server that takes nothing at all, for whatever reason, says
// nothing of how much it takes.
func TestWindowNotLearned(t *testing.T) {
	srv := &strict{reply: asksFor(1)}
	s, _ := against(t, srv, 6_000, window(272_000, 0))
	hears(t, s, "查一个")
	srv.limit = 1
	evs, done := compactNow(t, s, "")
	var refused *codexapi.APIError
	if !errors.As(done.Err, &refused) || len(of[engine.Warning](evs)) != 0 {
		t.Errorf("%v, %q", done.Err, warnings(evs))
	}
	if w := s.Model().ResolvedContextWindow(); w != 272_000 {
		t.Errorf("the window is taken for %d", w)
	}
}
