package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecOtherProvider: a session that began with OpenAI is resumed with a gateway, whose server
// refuses custom tools. exec says where it goes on, and in what words, and what the server says
// if it was not said in the config; then the config says so, and nothing is refused.
func TestExecOtherProvider(t *testing.T) {
	patch := modeltest.CustomCall("c1", "apply_patch", "*** Begin Patch\n*** Add File: a.txt\n+一\n*** End Patch\n")
	first := apitest.New(t, modeltest.Calls(patch), modeltest.Answer("加好了。"))
	gw := apitest.NewFunc(t, picky(patch.Type))
	const both = "model = \"gpt-6-luna\"\nopenai_base_url = %q\n[model_providers.gw]\nname = \"Gateway\"\nbase_url = %q\n"
	config := fmt.Sprintf(both, first.URL(), gw.URL())
	home := configHome(t, config, "")
	t.Setenv("OPENAI_API_KEY", "test")
	workDir(t)
	id, _ := execRun(t, "-yolo", "加一个 a.txt")

	// What it would be sent, by what the config says it does not read; the session stays as it is.
	before := filesIn(t, home)
	var shown, said bytes.Buffer
	cannot := `model_providers.gw.capabilities.cannot_read=["custom_tools"]`
	if code := run([]string{"debug", "prompt-input", "-yolo", "-c", `model_provider="gw"`, "-c", cannot, "-resume", id, "加了什么？"}, &shown, &said); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, said.String())
	}
	args := `"arguments": "{\"input\":\"*** Begin Patch\\n*** Add File: a.txt\\n+一\\n*** End Patch\\n\"}"`
	if s := shown.String(); !strings.Contains(s, args) || strings.Contains(s, "custom_tool_call") {
		t.Errorf("prompt-input shows\n%s\nwant %s", s, args)
	}
	if want := "kcodex: the session goes on with gw, from openai. In words that gw knows: 1 call of a custom tool. The session itself stays as it is\n"; said.String() != want {
		t.Errorf("prompt-input says %q, want %q", said.String(), want)
	}
	if !maps.Equal(filesIn(t, home), before) {
		t.Error("the session was written to")
	}

	_, stderr := exec0(t, "exec", "resume", "-yolo", "-c", `model_provider="gw"`, id, "加了什么？")
	moved := "the session goes on with gw, from openai. The session itself stays as it is\n"
	refused := "the server does not know custom_tools (HTTP 400 invalid_value: Invalid value: 'custom_tool_call'. Supported values are: 'function_call', 'function_call_output', and 'message'.): " +
		"put into words it knows, 1 call of a custom tool, and asked again\n"
	if !strings.Contains(stderr, moved) || !strings.Contains(stderr, refused) || strings.Index(stderr, moved) > strings.Index(stderr, refused) {
		t.Errorf("stderr:\n%s", stderr)
	}
	if n := len(gw.Requests()); n != 2 {
		t.Errorf("%d requests", n)
	}

	_, stderr = exec0(t, "exec", "resume", "-yolo", "-c", `model_provider="gw"`, "-c", cannot, id, "还有呢？")
	if strings.Contains(stderr, "the server does not know") || strings.Contains(stderr, "goes on with") || len(gw.Requests()) != 3 {
		t.Errorf("%d requests, stderr:\n%s", len(gw.Requests()), stderr)
	}
	var body codexapi.ResponsesRequest
	if err := json.Unmarshal(gw.Requests()[2].Body, &body); err != nil {
		t.Fatal(err)
	}
	for _, tool := range body.Tools {
		if tool.Type == "custom" {
			t.Errorf("the tool %s is a custom one yet", tool.Name)
		}
	}
}

// picky is a server that knows no items of type typ.
func picky(typ string) func(int, model.Prompt) modeltest.Reply {
	return func(_ int, p model.Prompt) modeltest.Reply {
		for i, it := range p.Input {
			if it.Type == typ {
				return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "invalid_value", Param: fmt.Sprintf("input[%d]", i),
					Message: "Invalid value: '" + typ + "'. Supported values are: 'function_call', 'function_call_output', and 'message'."})
			}
		}
		return modeltest.Answer("a.txt。")
	}
}

// TestMovedWords: what is there is said, and what is not is not.
func TestMovedWords(t *testing.T) {
	for want, ev := range map[string]engine.Moved{
		"the session goes on with b, from a. The session itself stays as it is": {From: "a", To: "b"},
		"the session goes on with b, from a. In words that b knows: 2 calls to tools in a namespace, 1 web search. The session itself stays as it is": {
			From: "a", To: "b", Rewritten: dialect.Tally{dialect.Namespaces: 2, dialect.WebSearches: 1}},
		"the session goes on with b, from a. In words that b knows: 1 web search. Not sent: 3 thoughts, 1 search for tools. The session itself stays as it is": {
			From: "a", To: "b", Rewritten: dialect.Tally{dialect.WebSearches: 1}, Thoughts: 3, Lookups: 1},
	} {
		if got := moved(ev); got != want {
			t.Errorf("%s\nwant\n%s", got, want)
		}
	}
	if got, want := notRead(engine.NotRead{Kind: dialect.CustomTools, Err: fmt.Errorf("no.")}), "the server does not know custom_tools (no.): put into words it knows, among the tools, and asked again"; got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
	if got, want := notRead(engine.NotRead{Kind: dialect.PlainThoughts, N: 1, Err: fmt.Errorf("no.")}), "the server does not know plain_thoughts (no.): left out, 1 thought in plain text, and asked again"; got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}
