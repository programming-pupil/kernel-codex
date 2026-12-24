package session

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestShellDisabledWhateverRuns: a model without a shell has none however
// the calls are run: Engine.RunOutput is one more way, and wins over the
// other two. Lesson 59.
func TestShellDisabledWhateverRuns(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"echo hi"}`)), modeltest.Answer("没有。"))
	cfg, _ := execConfig(t, m)
	r := tools.MustRegistry(tools.ExecCommand(), tools.WriteStdin())
	cfg.Engine.RunOutput = func(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
		return r.RunOutput(ctx, call)
	}
	cfg.Lookup = func(name string) models.Info { return models.Info{Slug: name, ShellType: models.ShellDisabled} }
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	next(t, s)
	runTurn(t, s, "跑一下")
	in := m.Prompts()[1].Input
	if out := in[len(in)-1].Output; out != "error: unknown tool exec_command" {
		t.Errorf("the call's answer %q", out)
	}
}
