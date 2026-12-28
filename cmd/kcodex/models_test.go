package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// localCatalog is a catalog of one model, the way a user may write one for
// a model served on their own machine.
const localCatalog = `{"models": [{"slug": "local-coder", "display_name": "Local Coder",
	"visibility": "list", "priority": 1, "supported_in_api": true, "supported_reasoning_levels": [],
	"support_verbosity": false, "shell_type": "shell_command",
	"truncation_policy": {"mode": "bytes", "limit": 10000}, "context_window": 32000,
	"model_messages": {"instructions_template": "你是本机的编程助手。"}}]}`

// TestDebugModels: the catalog in force, one model a line; the entry a
// name finds, with the config's overrides; the same as JSON.
func TestDebugModels(t *testing.T) {
	configHome(t, "model_context_window = 1000000\n", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "models"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	for _, s := range []string{"catalog: built in, 14 models\n",
		"gpt-6-luna                 list     272,000   872,000  10,000 tokens  medium of low, medium, high, xhigh, max\n"} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
		}
	}

	stdout.Reset()
	if code := run([]string{"debug", "models", "-c", "tool_output_token_limit=2500", "gpt-6-luna-2026-11-01"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	for _, s := range []string{"model:             gpt-6-luna-2026-11-01\n", "from:              bundled, entry GPT-6-Luna\n",
		"context window:    872,000, max 872,000 (model_context_window = 1,000,000: held to the max)\n",
		"usable:            828,400 (95%)\n", "tool output:       2,500 tokens (tool_output_token_limit)\n"} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr: %s", stderr.String())
	}

	stdout.Reset()
	if code := run([]string{"debug", "models", "-json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	c, err := models.ParseCatalog(stdout.Bytes())
	if err != nil || len(c.Models) != 14 {
		t.Errorf("-json: %v, %d models", err, len(c.Models))
	}
}

// TestDebugModelsCatalogFile: model_catalog_json takes the place of the
// built-in catalog, all of it; its path is relative to the config file's
// folder; a model it does not have gets the fallback entry, with a
// warning.
func TestDebugModelsCatalogFile(t *testing.T) {
	home := configHome(t, "model_catalog_json = \"models.json\"\n", "")
	if err := os.WriteFile(filepath.Join(home, "models.json"), []byte(localCatalog), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir()) // not the home: the path is relative to the file
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "models"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	real, err := filepath.EvalSymlinks(home) // KCODEX_HOME is taken at its real path
	if err != nil {
		t.Fatal(err)
	}
	if want := "catalog: model_catalog_json " + filepath.Join(real, "models.json") + ", 1 model\n"; !strings.HasPrefix(stdout.String(), want) {
		t.Errorf("stdout:\n%s\nwant it to start with %q", stdout.String(), want)
	}
	stdout.Reset()
	if code := run([]string{"debug", "models", "-json", "gpt-6-luna"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	var m models.Info
	if err := json.Unmarshal(stdout.Bytes(), &m); err != nil || m.ContextWindow != 272_000 || m.TruncationPolicy.Mode != models.Bytes {
		t.Errorf("gpt-6-luna from a catalog without it: %v, %+v", err, m)
	}
	if want := "kcodex: warning: Model metadata for `gpt-6-luna` not found."; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
	}
}

// TestExecModel: exec's header says the model's window; a model no entry
// fits runs all the same, after a warning; a catalog file that cannot be
// read stops exec before any request.
func TestExecModel(t *testing.T) {
	for _, tc := range []struct {
		name, config, model string
		want                []string
		warn                bool
	}{
		{"bundled", "", "gpt-6-luna", []string{"context window: 258,400 tokens (95% of 272,000)\n"}, false},
		{"overridden", "model_context_window = 128000\n", "gpt-6-luna", []string{"context window: 121,600 tokens (95% of 128,000)\n"}, false},
		{"unknown", "", "llama3.1:8b", []string{"model: llama3.1:8b\ncontext window: 258,400 tokens (95% of 272,000)\n"}, true},
		{"its catalog", "model_catalog_json = \"models.json\"\n", "local-coder", []string{"context window: 30,400 tokens (95% of 32,000)\n"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := configHome(t, tc.config, "")
			if err := os.WriteFile(filepath.Join(home, "models.json"), []byte(localCatalog), 0o644); err != nil {
				t.Fatal(err)
			}
			m := modeltest.New(t, modeltest.Answer("好。"))
			useModel(t, m)
			workDir(t)
			var stdout, stderr bytes.Buffer
			if code := run([]string{"exec", "-m", tc.model, "说好"}, &stdout, &stderr); code != 0 {
				t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
			}
			for _, s := range tc.want {
				if !strings.Contains(stderr.String(), s) {
					t.Errorf("stderr is missing %q:\n%s", s, stderr.String())
				}
			}
			warned := strings.Contains(stderr.String(), "kcodex: warning: Model metadata for `"+tc.model+"` not found.")
			if warned != tc.warn {
				t.Errorf("warned %v, want %v:\n%s", warned, tc.warn, stderr.String())
			}
			if p := m.Prompts(); len(p) != 1 || p[0].Model != tc.model {
				t.Errorf("requests: %+v", p)
			}
		})
	}

	configHome(t, "model_catalog_json = \"none.json\"\n", "")
	m := modeltest.New(t)
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "说好"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "kcodex: model_catalog_json: open ") {
		t.Errorf("exit code %d, stderr: %s", code, stderr.String())
	}
	if n := len(m.Prompts()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}
