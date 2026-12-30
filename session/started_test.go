//go:build unix

package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestLeastHasWhatWasStarted: what the model is told of a command that runs on comes
// with every summary. So it is part of what is there in any case, and a line below that
// is no reason to ask for one.
func TestLeastHasWhatWasStarted(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"echo $$ > pid; sleep 60","yield_time_ms":250}`)), modeltest.Answer("好。"))
	cfg, dir := execConfig(t, m)
	cfg.TellCommands = true
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	hears(t, s, "起个服务")
	startedCommand(t, s, dir)
	tc := s.turnContext("9", &permit{})
	tc.pending = newPendingInput()
	tc.setUp(tc.cfg.model(), func(error) {})
	if items := tc.least(tc.cfg.model(), tc.history.ForPrompt(), false).items; !slices.ContainsFunc(items, func(it codexapi.Item) bool {
		key, _ := fragment.HostKey(it)
		return key == fragment.StartedEarlier
	}) {
		t.Errorf("without what was started: %s", describeItems(items))
	}
}
