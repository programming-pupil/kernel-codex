package codexapi

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// recorded reads a real stream (testdata, from lesson 56, its ids and
// sizes as they came, the encrypted reasoning cut short) and returns its
// events, and the error it ended with.
func recorded(t *testing.T, name string) ([]Event, error) {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := NewSSEReader(f)
	var events []Event
	for {
		e, err := r.Next()
		if errors.Is(err, io.EOF) {
			return events, nil
		}
		if err != nil {
			t.Fatal(err)
		}
		ev, err := decodeEvent(e.Data)
		if err != nil {
			return events, err
		}
		if ev != nil {
			events = append(events, ev)
		}
	}
}

// input joins the pieces of a custom tool call's input among events, and
// returns the call as OutputItemDone brought it.
func input(events []Event) (pieces string, call Item) {
	var b strings.Builder
	for _, ev := range events {
		switch ev := ev.(type) {
		case CustomToolCallInputDelta:
			b.WriteString(ev.Delta)
		case OutputItemDone:
			if ev.Item.Type == "custom_tool_call" {
				call = ev.Item
			}
		}
	}
	return b.String(), call
}

// TestCustomToolCallStream: a real call of apply_patch as a custom tool.
// Its input comes in pieces that are the patch itself, nothing escaped,
// then whole; the call goes back into the next request as it came.
func TestCustomToolCallStream(t *testing.T) {
	events, err := recorded(t, "custom_tool_call.sse")
	if err != nil {
		t.Fatal(err)
	}
	pieces, call := input(events)
	want := "*** Begin Patch\n*** Update File: greet.py\n@@\n def farewell(name):\n" +
		"     \"\"\"Say “goodbye” – politely.\"\"\"\n     if not name:  \n-        return \"hi\"\n+        return \"see you\"\n" +
		"     return f\"goodbye, {name}\"\n*** End Patch\n"
	if pieces != want || call.Input != want || call.CallInput() != want {
		t.Errorf("the pieces make\n%q\nthe call has\n%q\nwant\n%q", pieces, call.Input, want)
	}
	if !call.IsToolCall() || call.IsToolOutput() || call.Name != "apply_patch" || call.CallID == "" || call.Status != "completed" {
		t.Errorf("call = %+v", call)
	}
	b, _ := json.Marshal(call)
	var back map[string]any
	if json.Unmarshal(b, &back) != nil || back["input"] != want || back["type"] != "custom_tool_call" || back["arguments"] != nil {
		t.Errorf("goes back as %s", b)
	}
	if out := ToolOutput(call, "ok"); out.Type != "custom_tool_call_output" || out.CallID != call.CallID || !out.IsToolOutput() {
		t.Errorf("answered with %+v", out)
	}
}

// TestCustomToolCallCut: a real reply the server cut short
// (max_output_tokens) in the middle of a patch. The call comes in
// output_item.done all the same, like any other; only its status says it
// is not whole. Then the stream ends with response.incomplete.
func TestCustomToolCallCut(t *testing.T) {
	events, err := recorded(t, "custom_tool_call_cut.sse")
	var se *StreamError
	if !errors.As(err, &se) || se.Code != "max_output_tokens" {
		t.Errorf("err = %v, want response.incomplete max_output_tokens", err)
	}
	pieces, call := input(events)
	if call.Status != "incomplete" || call.Input != pieces || !strings.HasSuffix(call.Input, "\n*** Add File: logline/logline") {
		t.Errorf("status %q, input %q", call.Status, call.Input)
	}
}

// TestCustomToolJSON: what goes out for a custom tool, with and without a
// grammar, alone and in the "functions" of Responses Lite. No parameters,
// no strict: the API refuses what a type does not have.
func TestCustomToolJSON(t *testing.T) {
	grammar := &ToolFormat{Type: "grammar", Syntax: "lark", Definition: "start: \"a\"+"}
	const custom = `{"type":"custom","name":"say","description":"d","format":{"type":"grammar","syntax":"lark","definition":"start: \"a\"+"}}`
	b, err := json.Marshal([]Tool{CustomTool("say", "d", grammar), CustomTool("any", "", nil)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[` + custom + `,{"type":"custom","name":"any","description":""}]`; string(b) != want {
		t.Errorf("tools =\n%s\nwant\n%s", b, want)
	}
	lite, err := AdditionalTools([]Tool{CustomTool("say", "d", grammar)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"type":"namespace","name":"functions","description":"","tools":[` + custom + `]}]`; string(lite.Tools) != want {
		t.Errorf("additional_tools =\n%s\nwant\n%s", lite.Tools, want)
	}
	// input and output are required, even empty.
	for _, it := range []Item{{Type: "custom_tool_call", CallID: "c"}, {Type: "custom_tool_call_output", CallID: "c"}} {
		b, _ := json.Marshal(it)
		if s := string(b); !strings.Contains(s, `"input":""`) && !strings.Contains(s, `"output":""`) {
			t.Errorf("%s has neither input nor output", s)
		}
	}
}

// TestToolCalls: both kinds of calls are calls, in order.
func TestToolCalls(t *testing.T) {
	r := Response{Output: []Item{{Type: "message"}, {Type: "custom_tool_call", CallID: "a"}, {Type: "function_call", CallID: "b", Arguments: "{}"}}}
	calls := r.ToolCalls()
	if len(calls) != 2 || calls[0].CallID != "a" || calls[1].CallID != "b" || calls[1].CallInput() != "{}" {
		t.Errorf("ToolCalls = %+v", calls)
	}
	if out := ToolOutput(calls[1], ""); out.Type != "function_call_output" {
		t.Errorf("a function's answer is a %s", out.Type)
	}
}

// TestToolChoiceCustom: a choice names a tool by the type the tool has in
// this request, and reads back the same.
func TestToolChoiceCustom(t *testing.T) {
	fn := []Tool{FunctionTool("apply_patch", "", nil), FunctionTool("read_file", "", nil)}
	free := []Tool{CustomTool("apply_patch", "", nil), fn[1]}
	one := &ToolChoice{Function: "apply_patch"}
	some := &ToolChoice{Mode: ToolChoiceRequired, Allowed: []string{"read_file", "apply_patch"}}
	for _, tt := range []struct {
		choice *ToolChoice
		tools  []Tool
		want   string
	}{
		{one, fn, `{"type":"function","name":"apply_patch"}`},
		{one, free, `{"type":"custom","name":"apply_patch"}`},
		{one.For(free), fn, `{"type":"function","name":"apply_patch"}`}, // the next model has it as a function
		{some, free, `{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"read_file"},{"type":"custom","name":"apply_patch"}]}`},
	} {
		if err := tt.choice.Check(tt.tools); err != nil {
			t.Errorf("Check: %v", err)
		}
		b, _ := json.Marshal(tt.choice.For(tt.tools))
		if string(b) != tt.want {
			t.Errorf("sent %s, want %s", b, tt.want)
		}
		var back ToolChoice
		if err := json.Unmarshal(b, &back); err != nil {
			t.Error(err)
		} else if again, _ := json.Marshal(back); string(again) != tt.want {
			t.Errorf("read back as %s, want %s", again, tt.want)
		}
	}
	if (*ToolChoice)(nil).For(free) != nil {
		t.Error("no choice became one")
	}
}
