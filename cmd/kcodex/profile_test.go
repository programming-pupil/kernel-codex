package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// profileHome makes a kcodex home with this config.toml and the profile
// deep, deep.config.toml, for one test.
func profileHome(t *testing.T, user, deep string) string {
	t.Helper()
	home := configHome(t, user, "")
	if err := os.WriteFile(filepath.Join(home, "deep.config.toml"), []byte(deep), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

// TestExecProfile: -p layers the profile on top of config.toml; -c, -m
// and -e still win over it.
func TestExecProfile(t *testing.T) {
	for _, tt := range []struct {
		name          string
		args          []string
		model, effort string
	}{
		{"no -p", nil, "gpt-6.2-sol", "low"}, // the model's default (Lesson 24)
		{"-p", []string{"-p", "deep"}, "gpt-6.2-astra", "high"},
		{"-e over -p", []string{"-p", "deep", "-e", "low"}, "gpt-6.2-astra", "low"},
		{"-c over -p", []string{"-c", "model=gpt-6-luna", "-p", "deep"}, "gpt-6-luna", "high"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			profileHome(t, "model = \"gpt-6.2-sol\"\n", "model = \"gpt-6.2-astra\"\nmodel_reasoning_effort = \"high\"\n")
			m := modeltest.New(t, modeltest.Answer("好。"))
			useModel(t, m)
			workDir(t)
			code, _, stderr := execIn(t, tt.args...)
			if code != 0 {
				t.Fatalf("exit code = %d, stderr: %s", code, stderr)
			}
			p := m.Prompts()[0]
			if p.Model != tt.model || p.Reasoning == nil || p.Reasoning.Effort != tt.effort {
				t.Errorf("request: model %s, reasoning %+v; want %s, %s", p.Model, p.Reasoning, tt.model, tt.effort)
			}
		})
	}
}

// TestExecProfileErrors: a name that cannot be a profile's is a usage
// error; a profile with no file stops exec before any request.
func TestExecProfileErrors(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"not plain", []string{"-p", "../deep"}, 2, `invalid value "../deep" for flag -p: invalid profile name "../deep"`},
		{"no file", []string{"-p", "deeep"}, 1, "kcodex: profile deeep: there is no "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			profileHome(t, "", "")
			m := modeltest.New(t)
			useModel(t, m)
			workDir(t)
			code, _, stderr := execIn(t, tt.args...)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
			if !strings.Contains(stderr, tt.want) {
				t.Errorf("stderr is missing %q:\n%s", tt.want, stderr)
			}
			if n := len(m.Prompts()); n != 0 {
				t.Errorf("%d requests, want none", n)
			}
		})
	}
}

// TestDebugConfigProfile: debug config -p shows the profile's layer, and
// the values it sets.
func TestDebugConfigProfile(t *testing.T) {
	home := profileHome(t, "model = \"gpt-6.2-sol\"\n", "model_reasoning_effort = \"high\"\n")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config", "-p", "deep"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	real, _ := filepath.EvalSymlinks(home)
	for _, want := range []string{
		"  3. user     " + filepath.Join(real, "config.toml") + "\n",
		"  4. profile  " + filepath.Join(real, "deep.config.toml") + "\n",
		"  5. flags    (none)\n",
		`  model = "gpt-6.2-sol"            # 3 user` + "\n",
		`  model_reasoning_effort = "high"  # 4 profile` + "\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout is missing %q:\n%s", want, stdout.String())
		}
	}
}
