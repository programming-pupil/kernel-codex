package kcodex_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 109: Session.Handoff and StartOptions.From.

// openings is what a request has: the names of the marks, and the user's words.
func openings(p model.Prompt) (all []string) {
	for _, w := range said(p) {
		role, text, _ := strings.Cut(w, " ")
		switch name, _, ok := strings.Cut(strings.TrimPrefix(text, "<"), ">"); {
		case role == "function_call_output":
			all = append(all, "notes")
		case role != "user":
		case ok && strings.HasPrefix(text, "<"):
			all = append(all, name)
		default:
			all = append(all, text)
		}
	}
	return all
}

// From one session to the next and on, and what each of the ways to go on makes of it: it is
// resumed, it is forked, its first turn is taken back, the session before is deleted.
func TestHandoff(t *testing.T) {
	first := "## The user said\n1、2\n## Found out\n一共三处"
	m := modeltest.New(t, modeltest.Answer("改了。"), modeltest.Answer(first), modeltest.Answer("一。"), modeltest.Answer("二。"),
		modeltest.Answer("三。"), modeltest.Answer("四。"), modeltest.Answer("## The user said\n3\n"), modeltest.Answer("五。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "low")
	src := a.Start(t.Context())
	defer src.Close()
	run(t, src, "改 a\n\n别动 legacy/\n\n先别提交")
	var kinds []string
	b, err := src.Handoff(t.Context(), "改 b", func(ev kcodex.Event) {
		switch ev.(type) {
		case kcodex.HandingOff:
			kinds = append(kinds, "handing off")
		case kcodex.HandedOff:
			kinds = append(kinds, "handed off")
		}
	})
	if err != nil || !slices.Equal(kinds, []string{"handing off", "handed off"}) {
		t.Fatalf("Handoff: %v, heard %q", err, kinds)
	}
	// The user looks it over: the first is done, the third holds as well, and the job is another.
	draft := b.Markdown()
	draft = strings.Replace(draft, "- 改 a\n", "- 先别提交\n", 1)
	draft = strings.Replace(draft, "\n改 b\n", "\n改 b，还有 c\n", 1)
	if b, err = kcodex.ParseBrief(draft); err != nil {
		t.Fatal(err)
	}
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{From: b})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, b.Job)
	told := []string{"handed_off_session", "said_before", "notes"}
	start := append(slices.Clone(told), "改 b，还有 c")
	ps := m.Prompts()
	if got := openings(ps[2]); !slices.Equal(got, start) {
		t.Errorf("the new session starts with %q, want %q", got, start)
	}
	if text := strings.Join(said(ps[2]), "\n"); !strings.Contains(text, "\n- 先别提交\n- 别动 legacy/\n") || strings.Contains(text, "改 a") {
		t.Errorf("it is told\n%s", text)
	}
	if o := s.OpenedFrom(); o == nil || o.Left != nil || o.From.Session != src.ID() || src.OpenedFrom() != nil {
		t.Errorf("OpenedFrom %+v", o)
	}
	list, err := a.List(threadstore.ListParams{HandedOffFrom: src.ID()})
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != s.ID() || list.Items[0].Title() != "改 b，还有 c" || list.Items[0].HandedOffFrom != src.ID() {
		t.Errorf("opened from %s: %+v, %v", src.ID(), list, err)
	}

	// Its own fork, and it, with the first turn taken back: told again, with the user's words.
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Before: "1"})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	run(t, f, "只改 c")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	_ = src.Close()
	if err := a.Delete(src.ID()); err != nil {
		t.Errorf("the session it is from cannot be deleted: %v", err)
	}
	if s, err = a.ResumeID(t.Context(), s.ID()); err != nil {
		t.Fatal(err)
	}
	run(t, s, "接着")
	_ = s.Close()
	if s, err = a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Before: "1"}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run(t, s, "重来")
	ps = m.Prompts()
	for i, want := range [][]string{append(slices.Clone(told), "只改 c"), append(slices.Clone(start), "接着"), append(slices.Clone(told), "重来")} {
		if got := openings(ps[3+i]); !slices.Equal(got, want) {
			t.Errorf("request %d has %q, want %q", 4+i, got, want)
		}
	}

	// And on to a third one: what was said in the first is still the user's to be picked.
	b, err = s.Handoff(t.Context(), "改 d", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Said) != 1 || b.Said[0].Text != "重来" || len(b.Left) != 2 || b.From.Session != s.ID() {
		t.Errorf("the second hand-off: %+v", b)
	}
	third, err := a.StartWith(t.Context(), kcodex.StartOptions{From: b})
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	run(t, third, b.Job)
	if got := openings(m.Prompts()[7]); !slices.Equal(got, []string{"handed_off_session", "said_before", "改 d"}) {
		t.Errorf("the third starts with %q", got)
	}
}

// The draft was left for a while: the new session is told what became of the files since. The
// draft is the caller's, and stays as it was.
func TestHandoffLater(t *testing.T) {
	dir := t.TempDir()
	a := forkAgent(t, filepath.Join(t.TempDir(), "sessions"), modeltest.New(t), "low")
	b := &kcodex.Brief{Job: "x", Left: []handoff.Said{{Text: "y"}}, Wrote: "see `out/a.csv`",
		From: handoff.From{Dir: dir, Files: []handoff.File{{Path: filepath.Join(dir, "a.go"), How: "changed", ID: "1"}}}}
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{From: b})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	o := s.OpenedFrom()
	if o.Left != nil || o.From.Files[0].Since != "gone" || !slices.Equal(o.From.Missing, []string{"out/a.csv"}) {
		t.Errorf("it starts with %+v", o)
	}
	if len(b.Left) != 1 || b.From.Files[0].Since != "" || b.From.Missing != nil {
		t.Errorf("the draft is now %+v", b)
	}
}

// What cannot be started from is said before anything is.
func TestHandoffRefused(t *testing.T) {
	m := modeltest.New(t)
	a := forkAgent(t, filepath.Join(t.TempDir(), "sessions"), m, "low")
	if _, err := a.StartWith(t.Context(), kcodex.StartOptions{From: &kcodex.Brief{Wrote: "x"}}); !errors.Is(err, kcodex.ErrNoJob) {
		t.Errorf("no job: %v", err)
	}
	var long *kcodex.BriefTooLongError
	if _, err := a.StartWith(t.Context(), kcodex.StartOptions{From: &kcodex.Brief{Job: "x", Wrote: strings.Repeat("字", 20_000)}}); !errors.As(err, &long) {
		t.Errorf("too long: %v", err)
	}
	if n := len(a.Sessions()); n != 0 {
		t.Errorf("%d sessions are open", n)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	if b, err := s.Handoff(context.Background(), "x", nil); b != nil || !errors.Is(err, kcodex.ErrNothingToHandOff) {
		t.Errorf("nothing said: %+v, %v", b, err)
	}
}
