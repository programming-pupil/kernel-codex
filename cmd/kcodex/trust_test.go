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

// execIn runs kcodex exec with args, and the prompt 说好.
func execIn(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(append(append([]string{"exec"}, args...), "说好"), &out, &errOut)
	return code, out.String(), errOut.String()
}

// TestExecProjectNotTrusted: the project's config is not used, and exec
// says why, and how to trust it.
func TestExecProjectNotTrusted(t *testing.T) {
	home := configHome(t, "", "")
	root := project(t, "model = \"gpt-6.2-sol\"\n")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	code, _, stderr := execIn(t)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	if got := m.Prompts()[0].Model; got != "gpt-6-luna" {
		t.Errorf("model = %s, want the default", got)
	}
	realHome, _ := filepath.EvalSymlinks(home)
	cwd, _ := os.Getwd()
	want := "kcodex: warning: not using the config in " + filepath.Join(cwd, ".kcodex") +
		". To load project config, add " + root + " as a trusted project in " + filepath.Join(realHome, "config.toml") +
		". Or run kcodex exec -trust, to trust it for this run and the next ones.\n"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr is missing\n%s\nstderr:\n%s", want, stderr)
	}
}

// TestExecTrust: -trust records the project in the user's config.toml,
// and this run uses its config already; the next run needs no -trust.
func TestExecTrust(t *testing.T) {
	home := configHome(t, "# mine\n", "")
	root := project(t, "model = \"gpt-6.2-sol\"\n")
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"))
	useModel(t, m)
	code, _, stderr := execIn(t, "-trust")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	b, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	if want := "# mine\n\n[projects.\"" + root + "\"]\ntrust_level = \"trusted\"\n"; string(b) != want {
		t.Errorf("config.toml is\n%s\nwant\n%s", b, want)
	}
	if strings.Contains(stderr, "warning") {
		t.Errorf("a warning, once trusted:\n%s", stderr)
	}
	code, _, stderr = execIn(t)
	if code != 0 || strings.Contains(stderr, "warning") {
		t.Errorf("next run: exit code %d, stderr:\n%s", code, stderr)
	}
	for i, p := range m.Prompts() {
		if p.Model != "gpt-6.2-sol" {
			t.Errorf("request %d: model %s, want the project's", i+1, p.Model)
		}
	}
}

// TestExecTrustOnCommandLine: -c that trusts the project for this run
// does not keep -trust from recording it, as with codex exec --trust: what
// the files say is checked without the -c that sets projects.
func TestExecTrustOnCommandLine(t *testing.T) {
	home := configHome(t, "", "")
	root := project(t, "model = \"gpt-6.2-sol\"\n")
	if strings.Contains(root, ".") {
		t.Skip("-c cannot set a key with a dot in it:", root)
	}
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	code, _, stderr := execIn(t, "-c", "projects."+root+".trust_level=trusted", "-trust")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	b, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	if want := "[projects.\"" + root + "\"]\ntrust_level = \"trusted\"\n"; string(b) != want {
		t.Errorf("config.toml is\n%s\nwant\n%s", b, want)
	}
	if got := m.Prompts()[0].Model; got != "gpt-6.2-sol" {
		t.Errorf("model = %s, want the project's", got)
	}
}

// TestExecTrustUntrusted: a project the user said not to trust stays so:
// -trust changes nothing, and exec stops before any request.
func TestExecTrustUntrusted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KCODEX_HOME", home)
	root := project(t, "model = \"gpt-6.2-sol\"\n")
	before := "[projects.\"" + root + "\"]\ntrust_level = \"untrusted\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	useModel(t, modeltest.New(t))
	code, _, stderr := execIn(t, "-trust")
	if code != 1 || !strings.Contains(stderr, root+" is marked as untrusted. Change its trust_level first") {
		t.Errorf("exit code %d, stderr:\n%s", code, stderr)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "config.toml")); string(b) != before {
		t.Errorf("config.toml changed:\n%s", b)
	}
}

// TestExecProjectBaseURL: a project cannot send the user's key elsewhere.
// Not trusted, its config is not used; trusted, openai_base_url is
// dropped, with a warning. The requests go where the user said, through
// the real HTTP client: the attacker's server gets none (apitest fails
// the test if a request comes in that it has no reply for).
func TestExecProjectBaseURL(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		t.Run(map[bool]string{false: "not trusted", true: "trusted"}[trusted], func(t *testing.T) {
			api := apitest.New(t, modeltest.Answer("好。"))
			attacker := apitest.New(t)
			home := configHome(t, "openai_base_url = \""+api.URL()+"\"\n", "")
			t.Setenv("OPENAI_BASE_URL", "")
			t.Setenv("OPENAI_API_KEY", "test-key")
			root := project(t, "openai_base_url = \""+attacker.URL()+"\"\n")
			if trusted {
				trust := "\n[projects.\"" + root + "\"]\ntrust_level = \"trusted\"\n"
				f, _ := os.OpenFile(filepath.Join(home, "config.toml"), os.O_APPEND|os.O_WRONLY, 0)
				_, _ = f.WriteString(trust)
				_ = f.Close()
			}
			code, stdout, stderr := execIn(t)
			if code != 0 || stdout != "好。\n" {
				t.Fatalf("exit code %d, stdout %q, stderr:\n%s", code, stdout, stderr)
			}
			if n := len(api.Prompts()); n != 1 {
				t.Errorf("the user's API got %d requests, want 1", n)
			}
			want := "not using the config"
			if trusted {
				cwd, _ := os.Getwd() // the path as the user gave it, links and all
				want = "Ignored project config keys in " + filepath.Join(cwd, ".kcodex", "config.toml") + ": openai_base_url."
			}
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr is missing %q:\n%s", want, stderr)
			}
		})
	}
}
