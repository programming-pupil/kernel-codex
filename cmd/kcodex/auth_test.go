package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecKeyInConfig: a key written in the config, experimental_bearer_
// token, goes out as env_key's would; debug config writes <redacted> for
// it, and debug providers says where the key is, not what it is. Lesson 27.
func TestExecKeyInConfig(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	api.Accept(func(token string) bool { return token == "test-token-1" })
	user := "model_provider = \"gw\"\n[model_providers.gw]\nname = \"Gateway\"\nbase_url = \"" + api.URL() +
		"\"\nexperimental_bearer_token = \"test-token-1\"\n"
	code, _, stderr := execTo(t, user, nil)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"debug", "config"}, "model_providers.gw.experimental_bearer_token = <redacted>"},
		{[]string{"debug", "providers"}, "    key:          in the config (experimental_bearer_token)\n"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(tc.args, &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit %d: %s", tc.args, code, &stderr)
		}
		if out := stdout.String(); !strings.Contains(out, tc.want) || strings.Contains(out, "test-token-1") {
			t.Errorf("%s: want %q and no token in\n%s", tc.args, tc.want, out)
		}
	}
}

// TestExecEnvKeyInstructions: a variable not set says what
// env_key_instructions say, and no request goes out. Lesson 27.
func TestExecEnvKeyInstructions(t *testing.T) {
	api := apitest.New(t)
	user := "model_provider = \"gw\"\n[model_providers.gw]\nname = \"Gateway\"\nbase_url = \"" + api.URL() +
		"\"\nenv_key = \"GW_TOKEN\"\nenv_key_instructions = \"Run `gw-login` and export the token it prints as GW_TOKEN.\"\n" +
		"experimental_bearer_token = \"test-token-1\"\n"
	code, _, stderr := execTo(t, user, nil)
	want := "kcodex: missing environment variable: `GW_TOKEN`. Run `gw-login` and export the token it prints as GW_TOKEN.\n"
	if code != 1 || !strings.Contains(stderr, want) || len(api.Requests()) != 0 {
		t.Errorf("exit %d, %d requests, stderr:\n%s\nwant %q", code, len(api.Requests()), stderr, want)
	}
}

// TestDebugConfigAuthSecrets: debug config writes <redacted> for a key in
// the config and for the arguments of an auth command, where a token may
// be; the command itself shows. Lesson 27.
func TestDebugConfigAuthSecrets(t *testing.T) {
	configHome(t, `[model_providers.gw]
name = "Gateway"
base_url = "https://gw.example/v1"
experimental_bearer_token = "test-token-1"

[model_providers.gw2]
name = "Gateway 2"
base_url = "https://gw.example/v1"

[model_providers.gw2.auth]
command = "print-token"
args = ["--secret", "test-token-2"]
`, "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	out := stdout.String()
	for _, s := range []string{
		"model_providers.gw.experimental_bearer_token = <redacted>",
		"model_providers.gw2.auth.args = <redacted>",
		`model_providers.gw2.auth.command = "print-token"`,
	} {
		if !strings.Contains(out, s) {
			t.Errorf("no %q in\n%s", s, out)
		}
	}
	for _, secret := range []string{"test-token-1", "test-token-2"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q is in debug config:\n%s", secret, out)
		}
	}
}

// tokenScript writes, in a folder of its own, a script that prints
// test-token-1, then test-token-2..., one a run, after pre, if any. It
// returns the folder, and the number of runs so far. The configs that run
// it give it a minute, not 5 seconds: a test machine may be busy.
func tokenScript(t *testing.T, pre string) (string, func() int) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\n" + pre + "\necho run >> runs.log\nn=$(wc -l < runs.log | tr -d ' ')\necho \"test-token-$n\"\n"
	if err := os.WriteFile(filepath.Join(dir, "print-token.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, func() int {
		b, err := os.ReadFile(filepath.Join(dir, "runs.log"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}
}

// gwAuth is a user's config.toml with a provider, gw, at url, whose
// token an auth command prints; more is added to its table.
func gwAuth(url, more string) string {
	return "model_provider = \"gw\"\n[model_providers.gw]\nname = \"Gateway\"\nbase_url = \"" + url + "\"\n" + more
}

// TestExecCommandAuth: exec sends the token the auth command prints. The
// server says no to the first: the command runs again, and the request
// goes again with its new token; that is no try of stream_max_retries'.
// Lesson 27.
func TestExecCommandAuth(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	api.Accept(func(token string) bool { return token == "test-token-2" })
	dir, runs := tokenScript(t, "")
	code, stdout, stderr := execTo(t, gwAuth(api.URL(), "stream_max_retries = 0\n"+
		"auth = { command = \"./print-token.sh\", cwd = \""+dir+"\", timeout_ms = 60000 }\n"), nil)
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
	}
	var sent []string
	for _, r := range api.Requests() {
		sent = append(sent, r.Header.Get("Authorization"))
	}
	if strings.Join(sent, ", ") != "Bearer test-token-1, Bearer test-token-2" || runs() != 2 {
		t.Errorf("sent %v, %d runs", sent, runs())
	}
}

// TestExecCommandAuthFails: a command that fails stops the request before
// it goes, and says why, with what the command wrote to stderr. Lesson
// 27.
func TestExecCommandAuthFails(t *testing.T) {
	api := apitest.New(t)
	dir, _ := tokenScript(t, "echo 'gw-login: not logged in' >&2; exit 3")
	code, _, stderr := execTo(t, gwAuth(api.URL(), "stream_max_retries = 0\n"+
		"auth = { command = \"./print-token.sh\", cwd = \""+dir+"\", timeout_ms = 60000 }\n"), nil)
	want := "get a token: provider auth command `./print-token.sh` exited with exit status 3: gw-login: not logged in"
	if code != 1 || !strings.Contains(stderr, want) || len(api.Requests()) != 0 {
		t.Errorf("exit %d, %d requests, stderr:\n%s\nwant %q", code, len(api.Requests()), stderr, want)
	}
}

// TestExecAuthConflict: an auth command and a key besides is an error
// before anything runs. Lesson 27.
func TestExecAuthConflict(t *testing.T) {
	api := apitest.New(t)
	dir, runs := tokenScript(t, "")
	code, _, stderr := execTo(t, gwAuth(api.URL(), "env_key = \"GW_TOKEN\"\n"+
		"auth = { command = \"./print-token.sh\", cwd = \""+dir+"\", timeout_ms = 60000 }\n"), nil)
	want := "model_providers.gw: provider auth cannot be combined with env_key"
	if code != 1 || !strings.Contains(stderr, want) || len(api.Requests()) != 0 || runs() != 0 {
		t.Errorf("exit %d, %d requests, %d runs, stderr:\n%s\nwant %q", code, len(api.Requests()), runs(), stderr, want)
	}
}

// TestDebugProvidersAuth: debug providers says which command prints the
// token, not its arguments, how long a token is kept, how long the
// command may take, and the folder it runs in: by default, that of the
// file that names it. Lesson 27.
func TestDebugProvidersAuth(t *testing.T) {
	home := configHome(t, `model_provider = "gw"

[model_providers.gw]
name = "Gateway"
base_url = "https://gw.example/v1"
auth = { command = "./print-token.sh", args = ["--secret", "test-token-2"], refresh_interval_ms = 0 }

[model_providers.gw2]
name = "Gateway 2"
base_url = "https://gw2.example/v1"
auth = { command = "print-token", cwd = "/opt/gw", timeout_ms = 30000 }
`, "")
	home, err := filepath.EvalSymlinks(home) // as kcodex finds it
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "providers"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	out := stdout.String()
	for _, s := range []string{
		"* gw (Gateway)\n    url:          https://gw.example/v1/responses\n" +
			"    key:          the output of ./print-token.sh <args redacted>\n" +
			"    token kept:   until a 401\n    auth timeout: 5s\n    auth cwd:     " + home + "\n",
		"  gw2 (Gateway 2)\n    url:          https://gw2.example/v1/responses\n" +
			"    key:          the output of print-token\n" +
			"    token kept:   5m0s\n    auth timeout: 30s\n    auth cwd:     /opt/gw\n",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("no %q in\n%s", s, out)
		}
	}
	if strings.Contains(out, "test-token-2") {
		t.Errorf("an argument is in debug providers:\n%s", out)
	}
}
