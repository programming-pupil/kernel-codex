package codexapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// realSearchCall is a tool_search_call gpt-6-luna wrote (Lesson 65), as it
// came but for its ids.
const realSearchCall = `{"id":"tsc_1","type":"tool_search_call","status":"completed","arguments":{"query":"look up order details and issue partial refund order refund amount reason; order lookup then refund"},"call_id":"call_1","execution":"client"}`

// sameJSON says whether a and b are the same JSON, whatever the order of
// their fields.
func sameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	var va, vb any
	if err := json.Unmarshal([]byte(a), &va); err != nil {
		t.Fatalf("%v: %s", err, a)
	}
	if err := json.Unmarshal([]byte(b), &vb); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	ja, _ := json.Marshal(va)
	jb, _ := json.Marshal(vb)
	return string(ja) == string(jb)
}

// TestToolSearchCall: the call's arguments are an object, not a string that
// holds one. It is read, and goes back into the next request, as it came.
func TestToolSearchCall(t *testing.T) {
	var call Item
	if err := json.Unmarshal([]byte(realSearchCall), &call); err != nil {
		t.Fatal(err)
	}
	if !call.IsToolCall() || call.IsToolOutput() || call.CallID != "call_1" || call.QualifiedName() != "tool_search" ||
		!strings.HasPrefix(call.CallInput(), `{"query":"look up order`) {
		t.Errorf("call = %+v", call)
	}
	b, err := json.Marshal(call)
	if err != nil {
		t.Fatal(err)
	}
	if !sameJSON(t, string(b), realSearchCall) {
		t.Errorf("goes back as\n%s\ncame as\n%s", b, realSearchCall)
	}
	r := &Response{Output: []Item{call}}
	if len(r.ToolCalls()) != 1 || len(r.FunctionCalls()) != 0 {
		t.Errorf("ToolCalls() = %v, FunctionCalls() = %v", r.ToolCalls(), r.FunctionCalls())
	}
}

// TestToolSearchCallArguments: whatever the arguments are, the item goes
// back as the API takes it: any JSON as it came, no JSON as {}.
func TestToolSearchCallArguments(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`,"arguments":{}`, `{}`},
		{`,"arguments":{"query":"a<b"}`, `{"query":"a<b"}`},
		{`,"arguments":"{\"query\":\"x\"}"`, `"{\"query\":\"x\"}"`}, // a server that sends a string gets a string
		{``, `{}`}, // output_item.added may have none yet
	} {
		var it Item
		if err := json.Unmarshal([]byte(`{"type":"tool_search_call","call_id":"c"`+tc.in+`}`), &it); err != nil {
			t.Errorf("%s: %v", tc.in, err)
			continue
		}
		b, err := json.Marshal(it)
		if want := `{"type":"tool_search_call","call_id":"c","arguments":` + tc.want + `}`; err != nil || !sameJSON(t, string(b), want) {
			t.Errorf("%s goes back as %s, %v; want %s", tc.in, b, err, want)
		}
	}
	b, err := json.Marshal(Item{Type: "tool_search_call", CallID: "c", Arguments: "{not"})
	if err != nil || !sameJSON(t, string(b), `{"type":"tool_search_call","call_id":"c","arguments":{}}`) {
		t.Errorf("no JSON goes as %s, %v", b, err)
	}
}

// TestToolSearchOutput: the answer has the tools found, each function
// marked defer_loading, the namespace not. The caller's tools are left as
// they were: the same slices go into every request.
func TestToolSearchOutput(t *testing.T) {
	call := Item{Type: "tool_search_call", CallID: "c1", Execution: "client"}
	schema := json.RawMessage(`{"type":"object"}`)
	ns := NamespaceTool("billing", "Money.", Tool{Type: "function", Name: "refund", Description: "Give back.", Parameters: schema})
	found := []Tool{ns, {Type: "function", Name: "ping", Description: "p", Parameters: schema}, CustomTool("say", "d", nil)}
	out := ToolResult(call, Result{Tools: found})
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"type":"tool_search_output","call_id":"c1","execution":"client","status":"completed","tools":[
		{"type":"namespace","name":"billing","description":"Money.","tools":[
			{"type":"function","name":"refund","description":"Give back.","strict":false,"defer_loading":true,"parameters":{"type":"object"}}]},
		{"type":"function","name":"ping","description":"p","strict":false,"defer_loading":true,"parameters":{"type":"object"}},
		{"type":"custom","name":"say","description":"d","defer_loading":true}]}`
	if !sameJSON(t, string(b), want) {
		t.Errorf("output =\n%s\nwant\n%s", b, want)
	}
	if ns.Tools[0].DeferLoading || found[1].DeferLoading {
		t.Error("the caller's own tools were marked")
	}
	var back Item
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !back.IsToolOutput() || back.IsToolCall() || back.CallID != "c1" {
		t.Errorf("read back: %+v", back)
	}
	if got := back.Result().String(); got != "3 tools: billing.refund, ping, say" {
		t.Errorf("for a person: %q", got)
	}
}

// TestToolSearchOutputWithout: a search that found nothing, one that failed
// and one that was stopped are answered with no tools. What went wrong is
// not sent: the item has no field for it.
func TestToolSearchOutputWithout(t *testing.T) {
	call := Item{Type: "tool_search_call", CallID: "c1", Execution: "client"}
	for _, r := range []Result{{}, {Text: "error: no query"}, {Text: "aborted"}} {
		b, err := json.Marshal(ToolResult(call, r))
		if err != nil || !sameJSON(t, string(b), `{"type":"tool_search_output","call_id":"c1","execution":"client","status":"completed","tools":[]}`) {
			t.Errorf("%+v: %s, %v", r, b, err)
		}
	}
	if b, _ := json.Marshal(Item{Type: "tool_search_output", CallID: "c1"}); !strings.Contains(string(b), `"tools":[]`) {
		t.Errorf("without tools: %s: the API requires the field", b)
	}
}

// TestServerToolSearch: a search the server ran by itself has nothing to
// answer. Its call_id is null.
func TestServerToolSearch(t *testing.T) {
	for _, in := range []string{
		`{"type":"tool_search_call","execution":"server","call_id":null,"arguments":{"paths":["crm"]}}`,
		`{"type":"tool_search_output","execution":"server","call_id":null,"tools":[]}`,
	} {
		var it Item
		if err := json.Unmarshal([]byte(in), &it); err != nil {
			t.Fatal(err)
		}
		if it.IsToolCall() || it.IsToolOutput() {
			t.Errorf("%s is a call or an answer", in)
		}
	}
}

// TestToolSearchTool: the tool as requests have it, in the tools field and
// in Responses Lite's item, where it is beside "functions", not in it; and
// read back from there.
func TestToolSearchTool(t *testing.T) {
	const wire = `{"type":"tool_search","execution":"client","description":"Look.","parameters":{"type":"object"}}`
	search := ToolSearch("Look.", json.RawMessage(`{"type":"object"}`))
	b, err := json.Marshal(search)
	if err != nil || string(b) != wire {
		t.Errorf("tool = %s, %v\nwant %s", b, err, wire)
	}
	var back Tool
	if err := json.Unmarshal(b, &back); err != nil || back.Name != "tool_search" || back.Description != "Look." {
		t.Errorf("read back: %+v, %v", back, err)
	}
	fn := Tool{Type: "function", Name: "ping", Description: "p", Parameters: json.RawMessage(`{"type":"object"}`)}
	item, err := AdditionalTools([]Tool{fn, search, fn, NamespaceTool("crm", "c", fn)})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := json.Marshal(fn)
	want := `[{"type":"namespace","name":"functions","description":"","tools":[` + string(f) + `,` + string(f) + `]},` + wire +
		`,{"type":"namespace","name":"crm","description":"c","tools":[` + string(f) + `]}]`
	if string(item.Tools) != want {
		t.Errorf("Lite's tools =\n%s\nwant\n%s", item.Tools, want)
	}
	ns, err := item.Namespaces()
	if err != nil || len(ns) != 3 || ns[1].Type != "tool_search" || ns[1].Name != "tool_search" {
		t.Errorf("Namespaces() = %+v, %v", ns, err)
	}
}
