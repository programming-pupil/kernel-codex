//go:build unix

package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/shellenv"
)

// TestCommandEnv: the model's command, the user's, and the user's that
// runs beside a turn get the environment the same policy leaves, with the
// session's id. Only the model's gets the id of its call and what kcodex
// sets for a reader that is a model: TERM=dumb, say. Every variable is
// made up. Lesson 53.
func TestCommandEnv(t *testing.T) {
	const show = `printf '%s|' "${DEMO_API_KEY-unset}" "${DEMO_REGION-unset}" "$TERM" "${KCODEX_THREAD_ID-unset}" "${KCODEX_TOOL_CALL_ID-unset}"; echo`
	args, err := json.Marshal(map[string]string{"cmd": show})
	if err != nil {
		t.Fatal(err)
	}
	g := modeltest.NewGate()
	cfg, _ := execConfig(t, modeltest.New(t, modeltest.Calls(modeltest.Call("call_1", "exec_command", string(args))),
		modeltest.Answer("看完了。"), modeltest.Answer("好。").Hold(0, g), modeltest.Answer("看到了。")))
	cfg.ID = "th-1"
	cfg.CommandEnv = shellenv.Env{
		Policy: shellenv.Policy{Exclude: []string{"*_KEY"}},
		Base: []string{"PATH=/usr/bin:/bin", "TERM=xterm", "DEMO_API_KEY=made-up", "DEMO_REGION=eu-1",
			"KCODEX_THREAD_ID=outer", "KCODEX_TOOL_CALL_ID=outer"},
	}
	s := Start(t.Context(), cfg)
	defer shutdown(s)

	turn, err := s.StartTurn(t.Context(), "看看环境")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, turn.TurnID)
	var got string
	for _, it := range s.history.ForPrompt() {
		if it.Type == "function_call_output" {
			got = it.Output
		}
	}
	if want := "Output:\nunset|eu-1|dumb|th-1|call_1|\n"; !strings.HasSuffix(got, want) {
		t.Errorf("the model's command: %q, want it to end with %q", got, want)
	}

	const want = "unset|eu-1|xterm|th-1|unset|\n"
	complete(t, s, shell(t, s, show))
	if got := lastRecord(s); !strings.Contains(got, "Output:\n"+want) {
		t.Errorf("the user's command: %q, want it to say %q", got, want)
	}

	id := held(t, s, g, "想想")
	if _, done := shellDone(t, s, shellBeside(t, s, show)); done.Output != want {
		t.Errorf("the user's command beside a turn: %q, want %q", done.Output, want)
	}
	g.Open()
	complete(t, s, id)
}
