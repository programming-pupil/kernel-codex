package modeltest_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestRecordedShapes holds the fake's items to replies recorded from the
// real API: a function_call from modeltest.Call and a message from
// modeltest.Message must have the fields the API's have. It is free and
// runs every time; TestLive asks the API itself, in case the recordings
// have gone stale.
func TestRecordedShapes(t *testing.T) {
	fakes := map[string]codexapi.Item{
		"function_call": modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`),
		"message":       modeltest.Message("final_answer", "1.25"),
	}
	seen := map[string]bool{}
	for _, name := range []string{"response_function_call", "chat_reply1_commentary", "chat_reply2_answer"} {
		data, err := os.ReadFile("../../codexapi/testdata/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var r codexapi.Response
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		for _, it := range r.Output {
			if fake, ok := fakes[it.Type]; ok {
				sameShape(t, it.Type, it, fake)
				seen[it.Type] = true
			}
		}
	}
	if len(seen) != len(fakes) {
		t.Errorf("the recordings have %v, want a function_call and a message", seen)
	}
}

// TestLive holds the fake to the real API: the items its builders make
// must have the fields the API's items have, and its 400s must say what
// the API says, word for word. A fake that drifts from the real thing lets
// tests pass that production would fail.
//
// It costs four requests, so it runs only with KCODEX_LIVE=1 (and
// OPENAI_API_KEY; OPENAI_BASE_URL if set). Without them it is skipped, and
// go test stays free and offline. Codex keeps its live tests the same way:
// #[ignore] by default (core/tests/suite/live_cli.rs).
func TestLive(t *testing.T) {
	if os.Getenv("KCODEX_LIVE") != "1" {
		t.Skip("calls the real API (4 requests): set KCODEX_LIVE=1 and OPENAI_API_KEY to run it")
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		t.Fatal("KCODEX_LIVE=1 but OPENAI_API_KEY is not set")
	}
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	api := model.Responses{Client: &codexapi.Client{BaseURL: base, APIKey: key}}
	name := os.Getenv("KCODEX_LIVE_MODEL")
	if name == "" {
		name = "gpt-6-luna"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	readFile := codexapi.FunctionTool("read_file", "读取工作目录里的一个文本文件，返回全文。",
		json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},`+
			`"required":["path"],"additionalProperties":false}`))
	ask := func(input []codexapi.Item) (*codexapi.Response, error) {
		s, err := api.Stream(ctx, model.Prompt{Model: name, Input: input, Tools: []codexapi.Tool{readFile},
			Reasoning: &codexapi.Reasoning{Effort: "low"}})
		if err != nil {
			return nil, err
		}
		return model.Collect(s)
	}

	// Request 1: the model calls a tool. Its function_call has the fields
	// of modeltest.Call's.
	input := []codexapi.Item{
		codexapi.DeveloperMessage("需要看文件时调用 read_file。回答只用一句话。"),
		codexapi.UserMessage("go.mod 里写的 Go 版本是多少？"),
	}
	first, err := ask(input)
	if err != nil {
		t.Fatal(err)
	}
	calls := first.FunctionCalls()
	if len(calls) == 0 {
		t.Fatalf("the model called no tool; it wrote %q", first.OutputText())
	}
	sameShape(t, "function_call", calls[0], modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`))

	// Request 2: the results go back. The answer is a final_answer
	// message with the fields of modeltest.Message's.
	input = append(input, first.Output...)
	for _, c := range calls {
		input = append(input, codexapi.FunctionCallOutput(c.CallID, "module example\n\ngo 1.25\n"))
	}
	second, err := ask(input)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(second.Output, func(it codexapi.Item) bool { return it.IsFinalAnswer() })
	if i < 0 {
		t.Fatalf("no final answer in %+v", second.Output)
	}
	sameShape(t, "message", second.Output[i], modeltest.Message("final_answer", "1.25"))
	t.Logf("answer: %s", second.FinalAnswer())

	// Requests 3 and 4: a call without its result, a result without its
	// call. The API's 400 says what modeltest.PairingError says.
	last := len(input) - 1
	for _, bad := range [][]codexapi.Item{
		slices.Delete(slices.Clone(input), last, last+1),
		append(slices.Clone(input), codexapi.FunctionCallOutput("call_nobody_made_this", "?")),
	} {
		_, err := ask(bad)
		want := modeltest.PairingError(bad)
		if err == nil || want == nil || err.Error() != want.Error() {
			t.Errorf("the API and the fake disagree:\n  api:  %v\n  fake: %v", err, want)
		} else {
			t.Logf("same 400: %v", err)
		}
	}
}

// sameShape checks that the fake's item has the same fields as the real
// one, its content parts included. The values may differ; the fields may not.
func sameShape(t *testing.T, kind string, api, fake codexapi.Item) {
	t.Helper()
	got, want := shape(t, api), shape(t, fake)
	if !slices.Equal(got, want) {
		t.Errorf("%s fields differ:\n  api:  %s\n  fake: %s", kind, strings.Join(got, " "), strings.Join(want, " "))
	} else {
		t.Logf("%s fields match: %s", kind, strings.Join(got, " "))
	}
}

func shape(t *testing.T, it codexapi.Item) []string {
	t.Helper()
	data, err := json.Marshal(it)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	if len(it.Content) > 0 {
		var parts []map[string]json.RawMessage
		_ = json.Unmarshal(m["content"], &parts)
		for k := range parts[0] {
			keys = append(keys, "content."+k)
		}
	}
	slices.Sort(keys)
	return keys
}
