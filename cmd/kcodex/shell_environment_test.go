package main

import (
	"strings"
	"testing"
)

// Lesson 53: the environment of the commands kcodex runs. Every variable
// here is made up: no test here looks at the real ones.

// TestDebugConfigHidesSet: debug config shows the policy, and not what set
// sets variables to: that may be a key.
func TestDebugConfigHidesSet(t *testing.T) {
	workDir(t)
	configHome(t, "[shell_environment_policy]\ninherit = \"core\"\nset = { DEMO_API_KEY = \"made-up\" }\n", "")
	code, out, stderr := runKcodex(t, "debug", "config")
	if code != 0 || strings.Contains(out, "made-up") {
		t.Errorf("exit code %d, stderr %q:\n%s", code, stderr, out)
	}
	for _, want := range []string{`shell_environment_policy.inherit = "core"`, `shell_environment_policy.set.DEMO_API_KEY = <redacted>`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in:\n%s", want, out)
		}
	}
}
