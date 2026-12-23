package codexapi

import (
	"encoding/json"
	"os"
	"testing"
)

var searchParams = json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)

// TestNamespaceToolJSON: a namespace goes out with the four fields a
// namespace has, its functions inside as functions always went out; a
// function's JSON is what it was before lesson 47.
func TestNamespaceToolJSON(t *testing.T) {
	crm := NamespaceTool("crm", "客户管理系统。", FunctionTool("search", "按关键词搜客户。", searchParams))
	b, err := json.Marshal([]Tool{FunctionTool("read_file", "读一个文件。", nil), crm})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"type":"function","name":"read_file","description":"读一个文件。","strict":true,"parameters":null},` +
		`{"type":"namespace","name":"crm","description":"客户管理系统。","tools":[` +
		`{"type":"function","name":"search","description":"按关键词搜客户。","strict":true,"parameters":` + string(searchParams) + `}]}]`
	if string(b) != want {
		t.Errorf("tools =\n%s\nwant\n%s", b, want)
	}
	if got := crm.QualifiedNames(); len(got) != 1 || got[0] != "crm.search" {
		t.Errorf("QualifiedNames = %q", got)
	}
}

// TestCallNamespace: the call the server sent when lesson 47 gave the model
// crm's search and tickets' search (testdata, as it came). The namespace
// is read, and written back unchanged into the next request.
func TestCallNamespace(t *testing.T) {
	raw, err := os.ReadFile("testdata/function_call_namespace.json")
	if err != nil {
		t.Fatal(err)
	}
	var it Item
	if err := json.Unmarshal(raw, &it); err != nil {
		t.Fatal(err)
	}
	if it.Name != "search" || it.Namespace != "tickets" || it.QualifiedName() != "tickets.search" {
		t.Fatalf("read %+v, QualifiedName %q", it, it.QualifiedName())
	}
	b, _ := json.Marshal(it)
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil || back["namespace"] != "tickets" {
		t.Errorf("written back as %s", b)
	}
	// A plain call, and one in "functions" (Responses Lite), have no
	// namespace to speak of.
	for _, ns := range []string{"", FunctionsNamespace} {
		if got := (Item{Name: "read_file", Namespace: ns}).QualifiedName(); got != "read_file" {
			t.Errorf("QualifiedName with namespace %q = %q", ns, got)
		}
	}
}

// TestAdditionalToolsNamespaces: Responses Lite puts plain functions in
// "functions", where the first of them was; other namespaces stay their
// own, in order. Without plain functions there is no "functions".
func TestAdditionalToolsNamespaces(t *testing.T) {
	crm := NamespaceTool("crm", "客户。", FunctionTool("search", "", searchParams))
	tickets := NamespaceTool("tickets", "工单。", FunctionTool("search", "", searchParams))
	read := FunctionTool("read_file", "", nil)
	for _, tc := range []struct {
		tools []Tool
		want  []string
	}{
		{[]Tool{crm, read, tickets, FunctionTool("list_dir", "", nil)}, []string{"crm", "functions", "tickets"}},
		{[]Tool{read, crm}, []string{"functions", "crm"}},
		{[]Tool{crm, tickets}, []string{"crm", "tickets"}},
	} {
		it, err := AdditionalTools(tc.tools)
		if err != nil {
			t.Fatal(err)
		}
		ns, err := it.Namespaces()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, n := range ns {
			got = append(got, n.Name)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("namespaces %q, want %q", got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("namespaces %q, want %q", got, tc.want)
			}
		}
	}
}

// TestOutputSchemaNotSent: a function's output schema stays out of the
// request, alone or in a namespace: the bytes are those of the function
// without one.
func TestOutputSchemaNotSent(t *testing.T) {
	plain := FunctionTool("get_weather", "", searchParams)
	with := plain
	with.OutputSchema = json.RawMessage(`{"type":"object","properties":{"temp_c":{"type":"number"}}}`)
	for _, wrap := range []func(Tool) Tool{
		func(t Tool) Tool { return t },
		func(t Tool) Tool { return NamespaceTool("w", "", t) },
	} {
		a, _ := json.Marshal(wrap(plain))
		b, err := json.Marshal(wrap(with))
		if err != nil || string(a) != string(b) {
			t.Errorf("with an output schema %s (%v),\nwithout %s", b, err, a)
		}
	}
}
