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

// requirements writes the admin's requirements.toml, next to the system
// file of configHome.
func requirements(t *testing.T, req string) string {
	t.Helper()
	file := filepath.Join(filepath.Dir(systemConfigFile), "requirements.toml")
	if err := os.WriteFile(file, []byte(req), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// TestExecRequirements: exec runs with the model the requirements allow,
// whatever -m says, and says so on stderr, with where the requirement is.
func TestExecRequirements(t *testing.T) {
	configHome(t, "model = \"gpt-6.2-sol\"\n", "")
	req := requirements(t, "allowed_models = [\"gpt-6-luna\", \"gpt-6-mini\"]\n")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-m", "gpt-6.2-astra", "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if got := m.Prompts()[0].Model; got != "gpt-6-luna" {
		t.Errorf("request: model %s, want gpt-6-luna", got)
	}
	for _, want := range []string{
		`kcodex: warning: model = "gpt-6.2-astra" (flags) is not allowed by allowed_models = ["gpt-6-luna", "gpt-6-mini"] (requirements, system ` + req + `). Using "gpt-6-luna".`,
		"model: gpt-6-luna",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
		}
	}
}

// TestExecRequiredBaseURL: openai_base_url in the requirements is where
// requests go: not the -c the user gave, not $OPENAI_BASE_URL either.
// Each of them gets a warning.
func TestExecRequiredBaseURL(t *testing.T) {
	gateway := apitest.New(t, modeltest.Answer("好。"))
	elsewhere := apitest.New(t) // a request here fails the test
	configHome(t, "", "")
	requirements(t, "openai_base_url = \""+gateway.URL()+"\"\n")
	t.Setenv("OPENAI_BASE_URL", elsewhere.URL())
	t.Setenv("OPENAI_API_KEY", "test-key")
	workDir(t)
	var stdout, stderr bytes.Buffer
	args := []string{"exec", "-c", "openai_base_url=\"" + elsewhere.URL() + "\"", "说好"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if n := len(gateway.Prompts()); n != 1 {
		t.Errorf("the gateway got %d requests, want 1", n)
	}
	for _, want := range []string{
		`kcodex: warning: openai_base_url = "` + elsewhere.URL() + `" (flags) is overridden by openai_base_url = "` + gateway.URL() + `" (requirements, system `,
		`kcodex: warning: OPENAI_BASE_URL = "` + elsewhere.URL() + `" is ignored: the requirements set openai_base_url = "` + gateway.URL() + `".`,
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
		}
	}
}

// TestFeaturesListPinned: features list shows the value a requirement
// pins, -enable or not, and says where the pin comes from.
func TestFeaturesListPinned(t *testing.T) {
	configHome(t, "", "")
	req := requirements(t, "[features]\ninstant_interrupt = false\n")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"features", "list", "-enable", "instant_interrupt"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := "api_key_cyber_access_programs   stable             true\n" +
		"async_compaction                under development  true\n" +
		"auto_compaction                 stable             true\n" +
		"cli_daybreak                    stable             true\n" +
		"code_mode                       under development  false\n" +
		"code_mode_only                  under development  false\n" +
		"command_sessions_world_state    under development  true\n" +
		"current_time_reminder           under development  false\n" +
		"deferred_tool_world_state       stable             true\n" +
		"fitted_outputs                  stable             false\n" +
		"idle_compaction                 under development  false\n" +
		"image_generation                stable             false\n" +
		"incremental_exec_tools          under development  true\n" +
		"incremental_tools               stable             true\n" +
		"instant_interrupt               under development  false  pinned by requirements, system " + req + "\n" +
		"local_thread_store_compression  under development  false\n" +
		"read_only_commands              stable             true\n" +
		"saved_outputs                   stable             true\n" +
		"shell_snapshot                  stable             true\n" +
		"shortened_outputs               stable             true\n" +
		"sleep_tool                      stable             true\n" +
		"terminal_screens                stable             true\n" +
		"token_budget                    under development  false\n" +
		"ui_plugins                      experimental       false\n" +
		"unbounded_connection_retries    stable             true\n" +
		"unified_exec_tty                stable             true\n" +
		"untrusted_as_tool_output        stable             true\n" +
		"view_image                      stable             true\n" +
		"washed_outputs                  stable             true\n"
	if stdout.String() != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), want)
	}
	if !strings.Contains(stderr.String(), "features.instant_interrupt = true (flags) is overridden by features.instant_interrupt = false") {
		t.Errorf("stderr: %s", stderr.String())
	}
}

// TestDebugConfigRequirements: debug config lists the requirements after
// the layers, each with the layer it comes from, and warns of a key the
// requirements do not have.
func TestDebugConfigRequirements(t *testing.T) {
	configHome(t, "", "")
	req := requirements(t, "allowed_models = [\"gpt-6-luna\"]\nallowed_modles = []\n[features]\ninstant_interrupt = false\n")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `requirements, lowest precedence first:
  1. system   ` + req + `
requirements in force:
  allowed_models = ["gpt-6-luna"]     # 1 system
  allowed_modles = []                 # 1 system
  features.instant_interrupt = false  # 1 system
`
	if !strings.HasSuffix(stdout.String(), want) {
		t.Errorf("stdout =\n%s\nwant it to end with\n%s", stdout.String(), want)
	}
	if !strings.Contains(stderr.String(), "system "+req+": `allowed_modles` is ignored.") {
		t.Errorf("stderr: %s", stderr.String())
	}
}

// TestDebugConfigEnforced: the values in force debug config shows are
// those the requirements let through. One they replaced says so, and what
// the layer had set; a feature they pin, which no layer sets, is there
// too.
func TestDebugConfigEnforced(t *testing.T) {
	configHome(t, "model = \"gpt-6.2-sol\"\n", "")
	requirements(t, "allowed_models = [\"gpt-6-mini\"]\n[features]\ninstant_interrupt = false\n")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `values in force:
  features.instant_interrupt = false  # requirements
  model = "gpt-6-mini"                # requirements; 3 user set "gpt-6.2-sol"
  project_root_markers = [".git"]     # 1 defaults
requirements,`
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout =\n%s\nwant it to have\n%s", stdout.String(), want)
	}
}
