package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	kc "github.com/programming-pupil/kernel-codex/kcodex"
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

// TestPrintEnv: the variables a command sees and those it does not, by
// name, where from and why; no value.
func TestPrintEnv(t *testing.T) {
	var out bytes.Buffer
	printEnv(&out, kc.CommandEnv{
		Policy: kc.EnvPolicy{DefaultExcludes: true, Set: map[string]string{"LANG": "made-up"}},
		Base:   []string{"PATH=/usr/bin", "TERM=made-up", "DATABASE_URL=made-up", "DEMO_API_KEY=made-up"},
	})
	want := `a command the model runs sees: 15
    COLORTERM                  set by kcodex
    DATABASE_URL               inherited
    GH_PAGER                   set by kcodex
    GIT_PAGER                  set by kcodex
    KCODEX_CI                  set by kcodex
    KCODEX_PERMISSION_PROFILE  who runs it
    KCODEX_THREAD_ID           who runs it
    KCODEX_TOOL_CALL_ID        who runs it
    LANG                       set by the policy
    LC_ALL                     set by kcodex
    LC_CTYPE                   set by kcodex
    NO_COLOR                   set by kcodex
    PAGER                      set by kcodex
    PATH                       inherited
    TERM                       set by kcodex
it does not see: 1
    DEMO_API_KEY               default excludes: *KEY*
one that runs in a sandbox sees KCODEX_SANDBOX too, and KCODEX_SANDBOX_NETWORK_DISABLED if it has no network
a command you run (!) sees the same, but for what kcodex sets, KCODEX_PERMISSION_PROFILE and KCODEX_TOOL_CALL_ID
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

// TestDebugEnv: the policy is the config's, the environment kcodex's own.
// What the test shows of the output is the lines about its own variables.
func TestDebugEnv(t *testing.T) {
	workDir(t)
	configHome(t, "[shell_environment_policy]\nexclude = [\"DEMO_*KEY\"]\n", "")
	t.Setenv("DEMO_API_KEY", "made-up")
	t.Setenv("DEMO_REGION", "made-up")
	code, out, stderr := runKcodex(t, "debug", "env")
	var got []string
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); strings.HasPrefix(f[0], "DEMO_") {
			got = append(got, strings.Join(f, " "))
		}
	}
	want := []string{"DEMO_REGION inherited", "DEMO_API_KEY exclude: DEMO_*KEY"}
	if code != 0 || !slices.Equal(got, want) {
		t.Errorf("exit code %d, stderr %q, got %q, want %q", code, stderr, got, want)
	}
	if strings.Contains(out, "made-up") {
		t.Error("it prints values")
	}
	if code, _, _ := runKcodex(t, "debug", "env", "DEMO_REGION"); code != 2 {
		t.Errorf("with an argument: exit code %d, want 2", code)
	}
}
