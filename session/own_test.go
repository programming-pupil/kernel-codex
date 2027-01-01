package session

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestOwnAtHome: the user's own rules are in the kcodex home, wherever that is and however one gets
// there. A yes to a change of them is for once. Lesson 116.
func TestOwnAtHome(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "settings")
	if err := os.Symlink(home, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	patch := "apply_patch <<'EOF'\n*** Begin Patch\n*** Add File: " + link + "/rules/a.rules\n+x\n*** End Patch\nEOF"
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch "+home+"/rules/a.rules"), execCall(t, "c2", patch)), modeltest.Answer("好了。"))
	s, _ := shelled(t, m, func(c *Config) {
		c.Remember = keeperAt(t, filepath.Join(t.TempDir(), "shop.rules"))
		c.AgentsMD = &agentsmd.Config{Home: link, Trusted: func(string) bool { return false }}
	})
	begin(t, s, "以后都别问我")
	for _, call := range []string{"c1", "c2"} {
		_, _, q, _ := settled(t, s)
		if q.CallID != call || !q.Once || q.Keep != nil || !slices.Equal(q.Own, []string{filepath.Join(home, "rules/a.rules")}) {
			t.Errorf("%s: once %v, %q, would keep %+v", q.CallID, q.Once, q.Own, q.Keep)
		}
		say(t, s, q.ID, approval.Denied, "")
	}
	settled(t, s)
}
