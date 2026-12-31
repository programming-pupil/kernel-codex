//go:build unix

package kcodex_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAheadStarted: a server started before the part that is summed up ends, and another after it.
// The call of the second is still there, word for word, so the model is told of the first only.
// Lesson 104.
func TestAheadStarted(t *testing.T) {
	dir, web := t.TempDir(), t.TempDir()
	at := func(total int, r modeltest.Reply) modeltest.Reply {
		return r.Completing(func(c *codexapi.Completed) {
			c.Usage = &codexapi.Usage{InputTokens: total - 10, OutputTokens: 10, TotalTokens: total}
		})
	}
	poll := modeltest.Calls(modeltest.Call("c3", "write_stdin", `{"session_id":1001,"chars":"","yield_time_ms":250}`))
	turn := []modeltest.Reply{at(1_000, startsOne("c1", dir)), at(1_800, startsOne("c2", web)), at(2_100, poll), at(900, modeltest.Answer("好。"))}
	var mu sync.Mutex
	g := modeltest.NewGate() // the summary is there once the turn has gone on, and not before
	m := &noting{Model: modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		if last := p.Input[len(p.Input)-1]; last.Type == "message" && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
			return modeltest.Answer(summary).Hold(0, g)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(turn) == 0 {
			return modeltest.Fail(errors.New("no reply left"))
		}
		r := turn[0]
		if turn = turn[1:]; len(turn) == 1 {
			g.Open()
		}
		return r
	})}
	cfg := shellConfig(m)
	cfg.Cwd, cfg.ModelOverrides.AutoCompactTokenLimit = dir, 2_000
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	if got := onSide(t, s, "把两个服务起起来"); !slices.Equal(got, []string{"begun", "put in, 4 after it"}) {
		t.Fatalf("%q", got)
	}
	want := []string{fmt.Sprintf("session 1000: %s", untilFile)}
	if got := startedIn(t, m.now()); !slices.Equal(got, want) {
		t.Errorf("told %q\nwant %q", got, want)
	}
}
