//go:build unix

package kcodex_test

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestCommandEnv, at both layers: a program that serves others hands its
// commands an environment of its own making (Config.CommandEnv), and what
// it changes in it later does not reach the Agent. Every variable is made
// up. Lesson 53.
func TestCommandEnv(t *testing.T) {
	for _, l := range kcodextest.Layers {
		env := kcodex.CommandEnv{
			Policy: kcodex.EnvPolicy{Exclude: []string{"*_KEY"}, Set: map[string]string{"DEMO_TENANT": "a"}},
			Base:   []string{"PATH=/usr/bin:/bin", "DEMO_API_KEY=made-up", "DEMO_REGION=eu-1"},
		}
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l,
			Config: kcodex.Config{BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand()}, CommandEnv: env}},
			modeltest.Calls(modeltest.Call("c1", "exec_command",
				`{"cmd":"echo ${DEMO_API_KEY-unset} $DEMO_REGION $DEMO_TENANT"}`)),
			modeltest.Answer("看完了。"))
		env.Policy.Exclude[0], env.Policy.Set["DEMO_TENANT"], env.Base[2] = "nothing", "b", "DEMO_REGION=us-2"
		if _, err := h.Run("看看环境"); err != nil {
			t.Fatal(err)
		}
		in := h.Prompts()[1].Input
		if got := in[len(in)-1].Output; !strings.HasSuffix(got, "Output:\nunset eu-1 a\n") {
			t.Errorf("%s: the command says %q, want unset eu-1 a", l, got)
		}
	}
}

// TestCommandEnvChecked: New refuses a policy that starts from nothing it
// knows.
func TestCommandEnvChecked(t *testing.T) {
	_, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "fake",
		CommandEnv: kcodex.CommandEnv{Policy: kcodex.EnvPolicy{Inherit: "some"}}})
	want := `kcodex: Config.CommandEnv: inherit is "some": want "all", "core" or "none"`
	if err == nil || err.Error() != want {
		t.Errorf("New: %v, want %s", err, want)
	}
}
