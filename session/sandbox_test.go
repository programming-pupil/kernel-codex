package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestToldOfTheSandbox: the model hears each time what its command was kept from, and the user the first time. The
// sandbox is one that holds nothing: the command runs a script that says what it would say in another, and no word of
// the file is in the command.
func TestToldOfTheSandbox(t *testing.T) {
	open := func() cage.System {
		return cage.System{Name: "open", Args: func(*cage.Plan) ([]string, error) { return nil, nil }}
	}
	line := `{"cmd":"sh test.sh"}`
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "exec_command", line)), modeltest.Calls(modeltest.Call("c2", "exec_command", line)), modeltest.Answer("好了。"))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test.sh"), []byte("echo \"cat: keys/k.txt: Operation not permitted [$KCODEX_SANDBOX]\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := shelled(t, m, func(c *Config) {
		c.Cwd, c.Cages, c.Approvals = dir, open, ApprovalsOff
		c.Permissions = shop(t, map[string]any{".": "write", "keys": "deny"})
	})
	begin(t, s, "看看 keys")
	_, warned, _, _ := settled(t, s)
	got := outputs(m)
	for _, id := range []string{"c1", "c2"} {
		if !strings.Contains(got[id], "[open]") || !strings.Contains(got[id], "[kcodex: It was the sandbox that said no") || !strings.Contains(got[id], "keys = deny") {
			t.Errorf("%s: %s", id, got[id])
		}
	}
	if n := strings.Count(warned, "the sandbox kept "); n != 1 {
		t.Errorf("the user is told %d times: %s", n, warned)
	}
}
