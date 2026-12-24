package dynamic

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const refundSchema = `{"type":"object","properties":{"amount":{"type":"number"}},"required":["amount"]}`

// TestJSON: a host writes its tools as data, in Codex's words; written
// out again, for the session's file, they are the same.
func TestJSON(t *testing.T) {
	const data = `[{"type":"function","name":"ping","description":"Says pong","inputSchema":{"type":"object","properties":{}}},` +
		`{"type":"namespace","name":"till","description":"The till","tools":[` +
		`{"type":"function","name":"refund","description":"Pays money back","inputSchema":` + refundSchema + `,"deferLoading":true}]}]`
	var got []Tool
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatal(err)
	}
	refund := Function("refund", "Pays money back", refundSchema)
	refund.DeferLoading = true
	want := []Tool{Function("ping", "Says pong", `{"type":"object","properties":{}}`), Namespace("till", "The till", refund)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v\nwant %+v", got, want)
	}
	if b, err := json.Marshal(want); err != nil || string(b) != data {
		t.Errorf("written %s, %v\nwant    %s", b, err, data)
	}
}

func TestCheck(t *testing.T) {
	ok := Function("refund", "", refundSchema)
	for _, c := range []struct {
		name  string
		check func(Tool) error
		tool  Tool
		want  string // part of the error; "": none
	}{
		{"a function", CheckFunction, ok, ""},
		{"128 characters", CheckFunction, Function(strings.Repeat("a", 128), "", "{}"), ""},
		{"129", CheckFunction, Function(strings.Repeat("a", 129), "", "{}"), "129 characters, at most 128"},
		{"no name", CheckFunction, Function("", "", "{}"), "no name"},
		{"a dot", CheckFunction, Function("till.refund", "", "{}"), "only letters, digits, _ and -"},
		{"not ASCII", CheckFunction, Function("退款", "", "{}"), "only letters, digits, _ and -"},
		{"a space", CheckFunction, Function("refund ", "", "{}"), "only letters, digits, _ and -"},
		{"an MCP server's", CheckFunction, Function("mcp__till__refund", "", "{}"), "reserved"},
		{"mcp in it", CheckFunction, Function("mcp_refund", "", "{}"), ""},
		{"no type", CheckFunction, Tool{Name: "refund"}, `type ""`},
		{"a namespace in a namespace", CheckFunction, Namespace("a", "", ok), `type "namespace"`},
		{"a namespace", CheckNamespace, Namespace("till", strings.Repeat("收", 1024), ok), ""},
		{"64 characters", CheckNamespace, Namespace(strings.Repeat("a", 64), "", ok), ""},
		{"65", CheckNamespace, Namespace(strings.Repeat("a", 65), "", ok), "65 characters, at most 64"},
		{"too much about it", CheckNamespace, Namespace("till", strings.Repeat("收", 1025), ok), "1025 characters, at most 1024"},
		{"the model's own", CheckNamespace, Namespace("python", "", ok), "reserved"},
		{"the API's own", CheckNamespace, Namespace("functions", "", ok), "reserved"},
		{"empty", CheckNamespace, Namespace("till", ""), "without a tool"},
	} {
		err := c.check(c.tool)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", c.name, err, c.want)
		}
	}
}
