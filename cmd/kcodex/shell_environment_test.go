package main

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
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

// TestExecEnvironmentPolicy: with nothing said, the model's command prints
// a key of the environment kcodex runs in, and the next request carries it
// to the server. With shell_environment_policy, from a file or -c, it
// prints none.
func TestExecEnvironmentPolicy(t *testing.T) {
	t.Setenv("DEMO_API_KEY", "made-up")
	t.Setenv("DEMO_REGION", "eu-1")
	for _, tt := range []struct {
		name, config string
		args         []string
		want         string
	}{
		{"nothing said", "", nil, "made-up eu-1"},
		{"the old way", "[shell_environment_policy]\nexclude = [\"DEMO_*KEY\"]\n", nil, "unset eu-1"},
		{"filters", "[shell_environment_policy.filters]\n\"DEMO_*KEY\" = \"exclude\"\n", nil, "unset eu-1"},
		{"the default excludes", "", []string{"-c", "shell_environment_policy.ignore_default_excludes=false"}, "unset eu-1"},
		{"set", "", []string{"-c", `shell_environment_policy={inherit="core", set={DEMO_REGION="us-2"}}`}, "unset us-2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t,
				modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"echo ${DEMO_API_KEY-unset} ${DEMO_REGION-unset}"}`)),
				modeltest.Answer("看完了。"))
			useModel(t, m)
			workDir(t)
			configHome(t, tt.config, "")
			code, _, stderr := runKcodex(t, append(append([]string{"exec", "-yolo"}, tt.args...), "看看环境")...)
			if code != 0 {
				t.Fatalf("exit code %d, stderr:\n%s", code, stderr)
			}
			var sent string
			for _, it := range m.Prompts()[1].Input {
				if it.Type == "function_call_output" {
					sent = it.Output
				}
			}
			if !strings.HasSuffix(sent, "Output:\n"+tt.want+"\n") {
				t.Errorf("the next request carries %q, want it to end with %q", sent, tt.want)
			}
		})
	}
}
