package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// runKcodex runs kcodex with args.
func runKcodex(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// readFile is the text of file; "" if it is not there.
func readFile(t *testing.T, file string) string {
	t.Helper()
	b, _ := os.ReadFile(file)
	return string(b)
}

// TestConfigSet: set changes one value in place, the comments and the rest
// as they were, and prints the file's new version; version prints it too;
// unset removes the line.
func TestConfigSet(t *testing.T) {
	home := configHome(t, "# mine\nmodel = \"gpt-6-mini\" # cheap\n\n[tui]\ntheme = \"dark\"\n", "")
	workDir(t)
	file := filepath.Join(home, "config.toml")
	real, _ := filepath.EvalSymlinks(file)

	code, stdout, stderr := runKcodex(t, "config", "set", "model", "gpt-6-luna")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	if want := "# mine\nmodel = \"gpt-6-luna\" # cheap\n\n[tui]\ntheme = \"dark\"\n"; readFile(t, file) != want {
		t.Errorf("config.toml is\n%s\nwant\n%s", readFile(t, file), want)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 || lines[0] != `set model = "gpt-6-luna" in `+real || !strings.HasPrefix(lines[1], "sha256:") {
		t.Errorf("stdout:\n%s", stdout)
	}
	_, version, _ := runKcodex(t, "config", "version")
	if want := lines[1] + " " + real + "\n"; version != want {
		t.Errorf("version prints %q, want %q", version, want)
	}

	if code, stdout, _ := runKcodex(t, "config", "set", "model", "gpt-6-luna"); code != 0 || !strings.HasPrefix(stdout, real+" says so already\n") {
		t.Errorf("the same again: %d, %q", code, stdout)
	}
	if code, _, stderr := runKcodex(t, "config", "set", "features.instant_interrupt", "false"); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	if code, stdout, _ := runKcodex(t, "config", "unset", "model"); code != 0 || !strings.HasPrefix(stdout, "removed model from "+real+"\n") {
		t.Errorf("unset: %d, %q", code, stdout)
	}
	if want := "# mine\n\n[tui]\ntheme = \"dark\"\n\n[features]\ninstant_interrupt = false\n"; readFile(t, file) != want {
		t.Errorf("config.toml is\n%s\nwant\n%s", readFile(t, file), want)
	}
}

// TestConfigSetExpect: -expect with the version read; someone changed the
// file since: nothing is written, and kcodex says how to go on.
func TestConfigSetExpect(t *testing.T) {
	home := configHome(t, "model = \"gpt-6-mini\"\n", "")
	workDir(t)
	file := filepath.Join(home, "config.toml")
	_, out, _ := runKcodex(t, "config", "version")
	read, _, _ := strings.Cut(out, " ")

	other := "model = \"gpt-6-mini\"\nmodel_reasoning_effort = \"high\"\n"
	if err := os.WriteFile(file, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runKcodex(t, "config", "set", "-expect", read, "model", "gpt-6-luna")
	if code != 1 || !strings.Contains(stderr, "the file was changed since it was read") ||
		!strings.Contains(stderr, "kcodex: nothing was written.") {
		t.Errorf("exit code %d, stderr:\n%s", code, stderr)
	}
	if readFile(t, file) != other {
		t.Errorf("config.toml is %q", readFile(t, file))
	}
	_, out, _ = runKcodex(t, "config", "version")
	now, _, _ := strings.Cut(out, " ")
	if code, _, stderr := runKcodex(t, "config", "set", "-expect", now, "model", "gpt-6-luna"); code != 0 {
		t.Errorf("the version now: exit code %d, stderr:\n%s", code, stderr)
	}
}

// TestConfigSetProfile: with -p, the profile's file is written.
func TestConfigSetProfile(t *testing.T) {
	home := profileHome(t, "model = \"gpt-6-mini\"\n", "model = \"gpt-6.2-astra\"\n")
	workDir(t)
	if code, _, stderr := runKcodex(t, "config", "set", "-p", "deep", "model_reasoning_effort", "high"); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	if got := readFile(t, filepath.Join(home, "deep.config.toml")); got != "model = \"gpt-6.2-astra\"\nmodel_reasoning_effort = \"high\"\n" {
		t.Errorf("deep.config.toml is %q", got)
	}
	if got := readFile(t, filepath.Join(home, "config.toml")); got != "model = \"gpt-6-mini\"\n" {
		t.Errorf("config.toml is %q", got)
	}
}

// TestConfigSetChecks: a key the requirements set is refused; a model they
// do not allow is written, with a warning; a value that would not load is
// refused; a value a trusted project overrides is written, with a warning
// that says which layer is in force. A key with a dot in a part is quoted.
func TestConfigSetChecks(t *testing.T) {
	home := configHome(t, "# mine\n", "")
	file := filepath.Join(home, "config.toml")
	requirements(t, "allowed_models = [\"gpt-6-mini\"]\nopenai_base_url = \"https://llm.corp.example/v1\"\n")
	workDir(t)
	for _, c := range []struct {
		args   []string
		code   int
		stderr string
	}{
		{[]string{"openai_base_url", "https://other.example/v1"}, 1, "kcodex: openai_base_url is set by requirements (system "},
		{[]string{"model", "gpt-6-luna"}, 0, `kcodex: warning: model = "gpt-6-luna" is written to `},
		{[]string{"model_reasoning_effort", "[1, 2]"}, 1, "kcodex: cannot write model_reasoning_effort: config: model_reasoning_effort = [1, 2]"},
		{[]string{"projects..trust_level", "trusted"}, 2, `kcodex: "projects..trust_level" is not a TOML key`},
	} {
		code, _, stderr := runKcodex(t, append([]string{"config", "set"}, c.args...)...)
		if code != c.code || !strings.Contains(stderr, c.stderr) {
			t.Errorf("%q: exit code %d, stderr:\n%s\nwant %d and %q", c.args, code, stderr, c.code, c.stderr)
		}
	}
	if got := readFile(t, file); got != "# mine\nmodel = \"gpt-6-luna\"\n" {
		t.Errorf("config.toml is %q", got)
	}

	root := project(t, "model = \"gpt-6.2-sol\"\n")
	if code, _, stderr := runKcodex(t, "config", "set", `projects."`+root+`".trust_level`, "trusted"); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	if got := readFile(t, file); !strings.HasSuffix(got, "\n[projects.\""+root+"\"]\ntrust_level = \"trusted\"\n") {
		t.Errorf("config.toml is %q", got)
	}
	_, _, stderr := runKcodex(t, "config", "set", "model", "gpt-6-mini")
	cwd, _ := os.Getwd()
	if want := "kcodex: warning: model = \"gpt-6-mini\" is written to "; !strings.Contains(stderr, want) ||
		!strings.Contains(stderr, ", but project "+filepath.Join(cwd, ".kcodex")+" sets model = \"gpt-6.2-sol\": that is in force.") {
		t.Errorf("stderr:\n%s", stderr)
	}
}

// TestConfigUsage: what is not a config command is a usage error.
func TestConfigUsage(t *testing.T) {
	configHome(t, "", "")
	for _, args := range [][]string{
		{"config"}, {"config", "get", "model"}, {"config", "set", "model"}, {"config", "unset"},
		{"config", "version", "x"}, {"config", "version", "-expect", "v"},
	} {
		if code, _, stderr := runKcodex(t, args...); code != 2 || !strings.Contains(stderr, "Usage: kcodex config set") {
			t.Errorf("%q: exit code %d, stderr:\n%s", args, code, stderr)
		}
	}
}

// TestFeaturesEnable: enable and disable write config.toml in place; a
// feature under development warns as it is turned on; list says what is
// on. A feature the requirements pin is not turned the other way; one
// that is no feature, or -p, is a usage error.
func TestFeaturesEnable(t *testing.T) {
	home := configHome(t, "# mine\n", "")
	workDir(t)
	file := filepath.Join(home, "config.toml")
	real, _ := filepath.EvalSymlinks(file)

	code, stdout, stderr := runKcodex(t, "features", "disable", "instant_interrupt")
	if code != 0 || stdout != "Disabled feature instant_interrupt in "+real+".\n" || stderr != "" {
		t.Errorf("disable: %d, %q, %q", code, stdout, stderr)
	}
	if got := readFile(t, file); got != "# mine\n\n[features]\ninstant_interrupt = false\n" {
		t.Errorf("config.toml is %q", got)
	}
	if _, out, _ := runKcodex(t, "features", "list"); !strings.Contains(out, "instant_interrupt               under development  false") {
		t.Errorf("list:\n%s", out)
	}
	code, stdout, stderr = runKcodex(t, "features", "enable", "instant_interrupt")
	if code != 0 || stdout != "Enabled feature instant_interrupt in "+real+".\n" ||
		!strings.Contains(stderr, "kcodex: warning: under-development features enabled: instant_interrupt.") {
		t.Errorf("enable: %d, %q, %q", code, stdout, stderr)
	}
	if got := readFile(t, file); got != "# mine\n\n[features]\ninstant_interrupt = true\n" {
		t.Errorf("config.toml is %q", got)
	}

	requirements(t, "[features]\nunbounded_connection_retries = true\n")
	if code, _, stderr := runKcodex(t, "features", "disable", "unbounded_connection_retries"); code != 1 ||
		!strings.Contains(stderr, "the feature is pinned to true, set by requirements") {
		t.Errorf("pinned: %d, %q", code, stderr)
	}
	for _, args := range [][]string{{"enable", "instant_stop"}, {"enable", "-p", "deep", "instant_interrupt"}, {"disable"}} {
		if code, _, _ := runKcodex(t, append([]string{"features"}, args...)...); code != 2 {
			t.Errorf("%q: exit code %d", args, code)
		}
	}
}

// TestFeatureEdit: turning off a feature off by default removes its key;
// any other change writes the value.
func TestFeatureEdit(t *testing.T) {
	reg := features.Registry{
		{Key: "on_by_default", Stage: features.Stable, Default: true},
		{Key: "off_by_default", Stage: features.Experimental},
	}
	for _, c := range []struct {
		key  string
		on   bool
		want string
	}{
		{"on_by_default", false, "features.on_by_default = false"},
		{"on_by_default", true, "features.on_by_default = true"},
		{"off_by_default", true, "features.off_by_default = true"},
		{"off_by_default", false, "unset features.off_by_default"},
	} {
		if got := featureEdit(reg, c.key, c.on).String(); got != c.want {
			t.Errorf("%s, %t: %s, want %s", c.key, c.on, got, c.want)
		}
	}
}

// TestExecTrustProfile: -trust with -p records the trust in the profile's
// file, as codex exec --trust does.
func TestExecTrustProfile(t *testing.T) {
	home := profileHome(t, "# mine\n", "model = \"gpt-6.2-astra\"\n")
	root := project(t, "model_reasoning_effort = \"low\"\n")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	code, _, stderr := execIn(t, "-p", "deep", "-trust")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	if got := readFile(t, filepath.Join(home, "deep.config.toml")); got != "model = \"gpt-6.2-astra\"\n\n[projects.\""+root+"\"]\ntrust_level = \"trusted\"\n" {
		t.Errorf("deep.config.toml is %q", got)
	}
	if got := readFile(t, filepath.Join(home, "config.toml")); got != "# mine\n" {
		t.Errorf("config.toml is %q", got)
	}
	if p := m.Prompts()[0]; p.Reasoning == nil || p.Reasoning.Effort != "low" {
		t.Errorf("the project's config is not used: %+v", p.Reasoning)
	}
}
