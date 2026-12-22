package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 32.

const wsProvider = "model_provider = \"ws\"\n[model_providers.ws]\nname = \"WS\"\nbase_url = \"%s\"\nsupports_websockets = true\n"

func wsUser(api *apitest.Server) string { return strings.Replace(wsProvider, "%s", api.URL(), 1) }

// TestExecWebsocket: a provider that says supports_websockets. exec's
// turn goes over one WebSocket; the request after the model's call
// carries the call's result alone, and the server has the whole input.
func TestExecWebsocket(t *testing.T) {
	read := modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)
	api := apitest.New(t, modeltest.Calls(read), modeltest.Answer("好。"))
	code, stdout, stderr := execTo(t, wsUser(api), nil)
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
	}
	if n := api.Websockets(); n != 1 {
		t.Fatalf("%d connections, want 1", n)
	}
	reqs := api.Requests()
	if len(reqs) != 3 || !reqs[0].Handshake {
		t.Fatalf("requests: %+v", reqs)
	}
	second := reqs[2]
	if second.PreviousResponseID == "" || len(second.Input) != 1 || second.Input[0].Type != "function_call_output" {
		t.Fatalf("second request: previous %q, input %+v", second.PreviousResponseID, second.Input)
	}
	whole := api.Prompts()[1].Input
	if last := whole[len(whole)-1]; last.CallID != "call_1" || !strings.Contains(last.Output, "module example") {
		t.Fatalf("the server's whole input ends with %+v", last)
	}
	if h := reqs[0].Header; h.Get(codexapi.SessionIDHeader) == "" || h.Get(codexapi.ClientRequestIDHeader) == "" {
		t.Errorf("handshake headers: %v", h)
	}
}

// TestExecWebsocketRefused: a server that has no WebSocket, though the
// provider says it has: the turn goes over HTTP, and says nothing of it.
func TestExecWebsocketRefused(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	api.RefuseWebsocket(&codexapi.APIError{StatusCode: http.StatusNotFound, Message: "404 page not found"})
	code, stdout, stderr := execTo(t, wsUser(api), nil)
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
	}
	if reqs := api.Requests(); len(reqs) != 2 || !reqs[0].Handshake || reqs[1].Websocket != 0 {
		t.Fatalf("requests: %+v", reqs)
	}
}

// TestExecWebsocketFallsBack: a request that keeps failing over the
// WebSocket: its retries used up, the turn falls back to HTTP, says so,
// and the request goes again over HTTP.
func TestExecWebsocketFallsBack(t *testing.T) {
	drop := modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "r"}}} // cut short: the connection drops
	api := apitest.New(t, drop, drop, modeltest.Answer("好。"))
	user := wsUser(api) + "stream_max_retries = 1\n"
	code, stdout, stderr := execTo(t, user, nil)
	if code != 0 || stdout != "好。\n" {
		t.Fatalf("exit %d, stdout %q, stderr: %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "falling back from WebSocket to HTTP: ") {
		t.Errorf("stderr:\n%s", stderr)
	}
	reqs := api.Requests()
	if last := reqs[len(reqs)-1]; last.Websocket != 0 || last.Handshake {
		t.Errorf("the last request went over %+v, want a POST", last)
	}
}

// TestExecProviderWebsocketChat: Chat Completions has no WebSocket.
func TestExecProviderWebsocketChat(t *testing.T) {
	user := "model_provider = \"c\"\n[model_providers.c]\nname = \"C\"\nbase_url = \"http://127.0.0.1:1/v1\"\nwire_api = \"chat\"\nsupports_websockets = true\n"
	code, _, stderr := execTo(t, user, nil)
	if want := "kcodex: model_providers.c: wire_api = \"chat\" cannot be combined with supports_websockets"; code != 1 || !strings.Contains(stderr, want) {
		t.Errorf("exit %d, stderr:\n%s", code, stderr)
	}
}
