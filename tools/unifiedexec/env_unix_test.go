//go:build unix

package unifiedexec

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/shellenv"
)

// Lesson 53: the environment of a command. Every variable a test shows is
// made up, and it shows no other: a test that fails must not print what
// the machine it runs on has in its environment.

// showEnv prints the variables these tests are about, "unset" for one the
// command does not have.
const showEnv = `printf '%s|%s|%s|%s|%s|%s' "${DEMO_API_KEY-unset}" "${DEMO_REGION-unset}" ` +
	`"$TERM" "$LANG" "${KCODEX_THREAD_ID-unset}" "${KCODEX_TOOL_CALL_ID-unset}"`

// TestRealRunEnv: a command gets what the policy leaves of Base, with
// execEnv over it but for what the policy sets, and the ids of who runs
// it; on a terminal as on a pipe.
func TestRealRunEnv(t *testing.T) {
	base := []string{"PATH=/usr/bin:/bin", "DEMO_API_KEY=made-up", "DEMO_REGION=eu-1",
		"TERM=xterm", "LANG=zh_CN.UTF-8", "KCODEX_THREAD_ID=outer", "KCODEX_TOOL_CALL_ID=outer"}
	for _, tt := range []struct {
		name   string
		policy shellenv.Policy
		c      Command
		want   string
	}{
		{"all of it", shellenv.Policy{}, Command{ThreadID: "th-1", CallID: "call_1"},
			"made-up|eu-1|dumb|C.UTF-8|th-1|call_1"},
		{"no ids", shellenv.Policy{}, Command{}, "made-up|eu-1|dumb|C.UTF-8|unset|unset"},
		{"excluded", shellenv.Policy{DefaultExcludes: true}, Command{ThreadID: "th-1", CallID: "call_1"},
			"unset|eu-1|dumb|C.UTF-8|th-1|call_1"},
		{"nothing", shellenv.Policy{Inherit: shellenv.None}, Command{ThreadID: "th-1", CallID: "call_1"},
			"unset|unset|dumb|C.UTF-8|th-1|call_1"},
		{"set stands", shellenv.Policy{Set: map[string]string{"LANG": "zh_CN.UTF-8", "DEMO_REGION": "us-2"}},
			Command{ThreadID: "th-1", CallID: "call_1"}, "made-up|us-2|dumb|zh_CN.UTF-8|th-1|call_1"},
	} {
		for _, tty := range []bool{false, true} {
			c := tt.c
			c.Line, c.Dir, c.TTY, c.Env = showEnv, t.TempDir(), tty, shellenv.Env{Policy: tt.policy, Base: base}
			out, err := realManager(t).Run(t.Context(), c, DefaultExecYield)
			if err != nil {
				t.Fatal(err)
			}
			if out.text != tt.want {
				t.Errorf("%s, tty %v: got %s, want %s", tt.name, tty, out.text, tt.want)
			}
		}
	}
}

// TestRealRunEnvOfTheProgram: with no Base, the policy chooses from the
// environment of the program itself. A policy that lets nothing in gives
// the command nothing of it: not all of it, as a nil Env would.
func TestRealRunEnvOfTheProgram(t *testing.T) {
	t.Setenv("DEMO_API_KEY", "made-up")
	t.Setenv("DEMO_REGION", "eu-1")
	for _, tt := range []struct {
		policy shellenv.Policy
		want   string
	}{
		{shellenv.Policy{}, "made-up|eu-1|dumb|C.UTF-8|unset|unset"},
		{shellenv.Policy{Exclude: []string{"demo_api*"}}, "unset|eu-1|dumb|C.UTF-8|unset|unset"},
		{shellenv.Policy{Inherit: shellenv.None}, "unset|unset|dumb|C.UTF-8|unset|unset"},
	} {
		out, err := realManager(t).Run(t.Context(), Command{Line: showEnv, Dir: t.TempDir(),
			Env: shellenv.Env{Policy: tt.policy}}, DefaultExecYield)
		if err != nil {
			t.Fatal(err)
		}
		if out.text != tt.want {
			t.Errorf("%+v: got %s, want %s", tt.policy, out.text, tt.want)
		}
	}
}
