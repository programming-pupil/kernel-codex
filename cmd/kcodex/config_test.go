package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// testHome is the kcodex home of the tests that make none of their own:
// a temporary directory, with the config.toml of testdata/kcodex-home, an
// empty one. kcodex writes in its home (an installation id, lesson 30),
// and the source tree is not the place for it. TestMain removes it.
var testHome string

// The tests of this package never read the config of whoever runs them:
// the kcodex home is testHome, and the system file is one that is not
// there. init runs before any test. It runs too when the test binary
// plays kcodex (TestMain), in a process a test started, elsewhere: that
// process keeps the home it was given.
func init() {
	if os.Getenv("KCODEX_TEST_MAIN") != "1" {
		config, err := os.ReadFile(filepath.Join("testdata", "kcodex-home", "config.toml"))
		if err != nil {
			panic(err)
		}
		if testHome, err = os.MkdirTemp("", "kcodex-home-"); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(testHome, "config.toml"), config, 0o644); err != nil {
			panic(err)
		}
		if err := os.Setenv("KCODEX_HOME", testHome); err != nil {
			panic(err)
		}
	}
	systemConfigFile = filepath.Join(os.Getenv("KCODEX_HOME"), "no-system-config.toml")
}

// configHome makes a kcodex home with this config.toml for one test, and
// a system file with sys ("" for none).
func configHome(t *testing.T, user, sys string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KCODEX_HOME", home)
	saved := systemConfigFile
	systemConfigFile = filepath.Join(home, "system.toml")
	t.Cleanup(func() { systemConfigFile = saved })
	if sys != "" {
		if err := os.WriteFile(systemConfigFile, []byte(sys), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// TestExecConfig: exec takes the model and the effort from the layers; -c
// wins over the files, -m and -e over -c.
func TestExecConfig(t *testing.T) {
	for _, tt := range []struct {
		name          string
		args          []string
		model, effort string
	}{
		{"files", nil, "gpt-6.2-sol", "high"},
		{"-c", []string{"-c", "model_reasoning_effort=low", "-c", "model=gpt-6.2-astra"}, "gpt-6.2-astra", "low"},
		{"-m over -c", []string{"-m", "gpt-6-luna", "-c", "model=gpt-6.2-astra", "-e", "medium"}, "gpt-6-luna", "medium"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configHome(t, "model = \"gpt-6.2-sol\"\n", "model_reasoning_effort = \"high\"\nmodel = \"gpt-6-luna\"\n")
			m := modeltest.New(t, modeltest.Answer("好。"))
			useModel(t, m)
			workDir(t)
			var stdout, stderr bytes.Buffer
			args := append(append([]string{"exec"}, tt.args...), "说好")
			if code := run(args, &stdout, &stderr); code != 0 {
				t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
			}
			p := m.Prompts()[0]
			if p.Model != tt.model || p.Reasoning == nil || p.Reasoning.Effort != tt.effort {
				t.Errorf("request: model %s, reasoning %+v; want %s, %s", p.Model, p.Reasoning, tt.model, tt.effort)
			}
			if want := "model: " + tt.model; !strings.Contains(stderr.String(), want) {
				t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
			}
		})
	}
}

// TestExecConfigBaseURL: requests go to openai_base_url from the config,
// through the real HTTP client, to a fake API on a local port.
func TestExecConfigBaseURL(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	configHome(t, "openai_base_url = \""+api.URL()+"\"\n", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENAI_API_KEY", "test-key")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if got := stdout.String(); got != "好。\n" {
		t.Errorf("stdout = %q", got)
	}
	if n := len(api.Prompts()); n != 1 {
		t.Errorf("the fake API got %d requests, want 1", n)
	}
}

// TestExecConfigErrors: a bad config stops exec before any request, and
// says where; a bad -c is a usage error.
func TestExecConfigErrors(t *testing.T) {
	for _, tt := range []struct {
		name, user string
		args       []string
		code       int
		want       string
	}{
		{"not TOML", "model = gpt\n", nil, 1, "config.toml:1:9: unexpected character"},
		{"wrong type", "model = 5\n", nil, 1, "config: model = 5 (user "},
		{"-c without =", "", []string{"-c", "model"}, 2, `invalid value "model" for flag -c: want key=value`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configHome(t, tt.user, "")
			useModel(t, modeltest.New(t))
			workDir(t)
			var stdout, stderr bytes.Buffer
			args := append(append([]string{"exec"}, tt.args...), "说好")
			if code := run(args, &stdout, &stderr); code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr is missing %q:\n%s", tt.want, stderr.String())
			}
		})
	}
}

// TestDebugConfigLongLine: one long line does not push every comment far
// to the right; it gets two spaces.
func TestDebugConfigLongLine(t *testing.T) {
	configHome(t, "", "")
	t.Chdir(t.TempDir())
	long := strings.Repeat("x", 50)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config", "-c", "note=" + long}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	for _, want := range []string{
		"  model = \"gpt-6-luna\"             # 1 defaults\n",
		"  note = \"" + long + "\"  # 4 flags\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout is missing %q:\n%s", want, stdout.String())
		}
	}
}

// TestDebugConfig: the layers, lowest first, then each value in force and
// the layer it comes from.
func TestDebugConfig(t *testing.T) {
	home := configHome(t, "model_reasoning_effort = \"high\"\n[tui]\ntheme = \"dark\"\n", "")
	workDir(t)
	cwd, _ := os.Getwd()
	realCwd, _ := filepath.EvalSymlinks(cwd)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config", "-c", "model=gpt-6.2-sol"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	// The home and the key that trusts a project are real paths: on
	// macOS, the temporary folders are under /var, a link to /private/var.
	real, _ := filepath.EvalSymlinks(home)
	want := `project root: ` + cwd + ` (no marker: the working directory)
trust: not said; to trust it, projects."` + realCwd + `".trust_level = "trusted"
layers, lowest precedence first:
  1. defaults (built in)
  2. system   ` + filepath.Join(home, "system.toml") + ` (no file)
  3. user     ` + filepath.Join(real, "config.toml") + `
  4. flags
       model = "gpt-6.2-sol"
values in force:
  model = "gpt-6.2-sol"            # 4 flags
  model_reasoning_effort = "high"  # 3 user
  project_root_markers = [".git"]  # 1 defaults
  tui.theme = "dark"               # 3 user
`
	if got := stdout.String(); got != want {
		t.Errorf("stdout =\n%s\nwant\n%s", got, want)
	}
}

// project makes a git repository with this .kcodex/config.toml, and goes
// into it; it returns the repository's real path.
func project(t *testing.T, config string) string {
	t.Helper()
	workDir(t)
	cwd, _ := os.Getwd()
	for name, text := range map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".kcodex/config.toml": config} {
		if err := os.MkdirAll(filepath.Join(cwd, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cwd, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	real, _ := filepath.EvalSymlinks(cwd)
	return real
}

// TestDebugConfigProject: a project not trusted shows its layer,
// disabled, and why.
func TestDebugConfigProject(t *testing.T) {
	home := configHome(t, "", "")
	root := project(t, "model = \"gpt-6.2-sol\"\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	realHome, _ := filepath.EvalSymlinks(home)
	cwd, _ := os.Getwd()
	for _, want := range []string{
		"project root: " + cwd + " (has .git)\n",
		"  4. project  " + filepath.Join(cwd, ".kcodex") + "\n" +
			"     disabled: To load project config, add " + root + " as a trusted project in " + filepath.Join(realHome, "config.toml") + ".\n",
		`  model = "gpt-6-luna"`,
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout is missing %q:\n%s", want, stdout.String())
		}
	}
}
