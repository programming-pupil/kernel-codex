package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 36.

const plainProvider = "model = \"gpt-6-luna\"\nmodel_provider = \"plain\"\n[model_providers.plain]\nname = \"Plain\"\nbase_url = \"%s\"\n"

// rerouted is a reply the server says model m wrote.
func rerouted(m string, r modeltest.Reply) modeltest.Reply {
	r.Header = http.Header{codexapi.ServerModelHeader: {m}}
	return r
}

// TestExecRerouted: both replies of the turn come from another model,
// over HTTP and over a WebSocket. exec says so once, in Codex's words, and
// both requests still ask for gpt-6-luna.
func TestExecRerouted(t *testing.T) {
	for _, tc := range []struct {
		name string
		user func(*apitest.Server) string
	}{
		{"http", func(api *apitest.Server) string { return strings.Replace(plainProvider, "%s", api.URL(), 1) }},
		{"websocket", func(api *apitest.Server) string { return "model = \"gpt-6-luna\"\n" + wsUser(api) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)
			api := apitest.New(t,
				rerouted("gpt-6-safe", modeltest.Calls(read)),
				rerouted("gpt-6-safe", modeltest.Answer("好。")),
			)
			code, stdout, stderr := execTo(t, tc.user(api), nil)
			if code != 0 || stdout != "好。\n" {
				t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
			}
			if n := strings.Count(stderr, "model rerouted: gpt-6-luna -> gpt-6-safe\n"); n != 1 {
				t.Errorf("said %d times, want once:\n%s", n, stderr)
			}
			for i, p := range api.Prompts() {
				if p.Model != "gpt-6-luna" {
					t.Errorf("request %d asked for %q", i+1, p.Model)
				}
			}
		})
	}
}
