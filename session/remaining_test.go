package session

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 106: how much more goes into the conversation, and who is told.

// TestRemaining: each request says how much more goes in after it: up to the line, with what
// nobody has counted yet guessed at; up to the end of the window, if nothing is made short;
// and that it is not known, of a model whose window nobody knows.
func TestRemaining(t *testing.T) {
	for name, tt := range map[string]struct {
		change  func(*Config)
		of      int64 // what it counts down from
		unknown bool
		then    compact.Then
	}{
		"to the line":      {window(10_000, 0), 9_000, false, compact.SummedUp},
		"a line of theirs": {window(10_000, 4_000), 4_000, false, compact.SummedUp},
		"to the end": {func(c *Config) {
			window(10_000, 0)(c)
			c.AutoCompact.Off = true
		}, 9_500, false, compact.Ends},
		"not known": {func(c *Config) { c.Lookup = func(name string) models.Info { return models.Info{Slug: name} } }, 0, true, compact.SummedUp},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config(modeltest.New(t, step(1, 1_200), answers("好了。", 1_500)))
			cfg.Engine.RunTool = func(context.Context, codexapi.Item) string { return "ok" }
			tt.change(&cfg)
			s := Start(t.Context(), cfg)
			t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
			sent := of[engine.RequestSent](hears(t, s, "看一下"))
			if len(sent) != 2 {
				t.Fatalf("%d requests", len(sent))
			}
			for i, e := range sent {
				r := e.Remaining
				if want := tt.of - e.Context.Total(); r.Known == tt.unknown || r.Known && r.Tokens != want || r.Then != tt.then || r.Guessed != e.Context.Estimated {
					t.Errorf("request %d of %+v: %+v, want %d", i+1, e.Context, r, want)
				}
			}
			if e := sent[1]; e.Context.Counted != 1_200 || e.Remaining.Guessed != tokencount.Item(e.Input[len(e.Input)-1]) {
				t.Errorf("after a tool, what it returned is all that is guessed at: %+v", e.Remaining)
			}
		})
	}
}
