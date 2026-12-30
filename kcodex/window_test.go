package kcodex_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 95: which window of its conversation a request says it is of.

// TestCompactWindows: what Compact returns and reports, and the window each
// request says it is of: the next one from the summary on; a session resumed and
// a fork go on with the number, each under its id; one rolled back to before is
// back in the window it was in.
func TestCompactWindows(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("二。"),
		modeltest.Answer("三。"), modeltest.Answer("四。"), modeltest.Answer("五。"))
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "low")
	s := a.Start(t.Context())
	id := s.ID()
	run(t, s, "一")
	var heard []kcodex.Compacted
	c, err := s.Compact(t.Context(), "端口", func(ev kcodex.Event) {
		if c, ok := ev.(kcodex.Compacted); ok {
			heard = append(heard, c)
		}
	})
	if err != nil || c.Summary != summary || c.Said != 1 || c.Before.Total() <= c.After.Total() || !slices.Equal(heard, []kcodex.Compacted{c}) {
		t.Fatalf("Compact = %+v, %v; it reported %+v", c, err, heard)
	}
	run(t, s, "二")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Open(s.RolloutPath(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err = a.Resume(t.Context(), saved)
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, "三")
	f, err := a.Fork(t.Context(), id, kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	run(t, f, "四")
	s, err = a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 3}) // 三, 二, and the summary
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run(t, s, "五")
	var windows []string
	for _, md := range m.Metas() {
		windows = append(windows, strings.NewReplacer(id, "s", f.ID(), "f").Replace(md.WindowID))
	}
	if want := []string{"s:0", "s:0", "s:1", "s:1", "f:1", "s:0"}; !slices.Equal(windows, want) {
		t.Errorf("windows %q, want %q", windows, want)
	}
	long := []string{"developer 回答只用一句话。", "user 一", "update low", "assistant " + wordy, "user 五"}
	if got := said(m.Prompts()[5]); !slices.Equal(got, long) {
		t.Errorf("rolled back, the request says %q", got)
	}
}
