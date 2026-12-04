package main

import (
	"bytes"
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
