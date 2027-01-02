//go:build unix

package unifiedexec

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/shellenv"
)

// TestRealCaged: what makes the cage is started, with the command behind it; the command hears that it is in one; and
// what there is to say of it stands below the output, however little of that is asked for. Here the cage is env, which
// puts a variable in, and holds nothing. Lesson 120.
func TestRealCaged(t *testing.T) {
	const note = "[kcodex: it was the cage]"
	for _, tty := range []bool{false, true} {
		asked := ""
		c := Command{Dir: t.TempDir(), TTY: tty, Env: shellenv.Env{Base: []string{"PATH=/usr/bin:/bin"}},
			Line: `i=0; while [ $i -lt 300 ]; do echo "line $i"; i=$((i+1)); done; echo "$HELD $KCODEX_SANDBOX $KCODEX_SANDBOX_NETWORK_DISABLED"`,
			Cage: &Caged{Args: []string{"/usr/bin/env", "HELD=it's held"}, Name: "made-up", NoNetwork: true, Said: func(text string, failed bool) string {
				asked = fmt.Sprint(text, failed)
				return note
			}}}
		out, err := realManager(t).Run(t.Context(), c, DefaultExecYield)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(strings.ReplaceAll(strings.TrimSpace(asked), "\r", ""), "it's held made-up 1\nfalse") {
			t.Errorf("tty %v: %s", tty, asked)
		}
		for _, most := range []int{DefaultMaxOutputTokens, 50} {
			if s, _ := out.Read(most, excerpt.InTokens(DefaultMaxOutputTokens)); !strings.Contains(s, "it's held") || strings.Count(s, note) != 1 {
				t.Errorf("tty %v, %d tokens: %s", tty, most, s)
			}
			if d := out.Data(&most); strings.Count(d.Output, note) != 1 {
				t.Errorf("tty %v, %d tokens, for a script: %s", tty, most, d.Output)
			}
		}
		c.Cage.Said, c.Line = nil, "echo ok"
		if out, err = realManager(t).Run(t.Context(), c, DefaultExecYield); err != nil || strings.TrimSpace(out.text) != "ok" {
			t.Errorf("with nothing to say: %q, %v", out.text, err)
		}
	}
}
