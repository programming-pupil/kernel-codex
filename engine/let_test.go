package engine_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestLet: a call runs with what was decided about, as it was at the last look: what the
// tool said of it then is what it does. Lesson 112.
func TestLet(t *testing.T) {
	for _, tt := range []struct {
		name string
		need func(n int) approval.Need
		want string
	}{
		{"free", func(int) approval.Need { return approval.Free }, "look 1"},
		{"agreed to", func(int) approval.Need { return approval.Must }, "look 2"},
		{"free by then", func(n int) approval.Need {
			return map[bool]approval.Need{true: approval.Must, false: approval.Free}[n == 1]
		}, "look 2"},
	} {
		cfg, _ := newTurn(modeltest.New(t, modeltest.Calls(open("c1", "红盒子")), modeltest.Answer("好了。")))
		n, got := 0, ""
		cfg.Approval = func(_ context.Context, c codexapi.Item) approval.Request {
			n++
			return approval.Request{Kind: approval.Command, Need: tt.need(n), Tool: c.Name, Text: c.Arguments, With: []string{fmt.Sprintf("look %d", n)}}
		}
		cfg.Approve = func(_ context.Context, _ codexapi.Item, r approval.Request) func(context.Context) (bool, string) {
			if r.Need == approval.Free {
				return nil
			}
			return func(context.Context) (bool, string) { return true, "" }
		}
		cfg.RunOutput = func(ctx context.Context, _ codexapi.Item) (codexapi.Result, bool) {
			got = strings.Join(approval.Of(ctx).With, " ")
			return codexapi.Result{Text: "ok"}, true
		}
		if _, err := engine.RunTurn(t.Context(), cfg, newHistory(), "打开"); err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("%s: it ran with %q, not %q", tt.name, got, tt.want)
		}
	}
}
