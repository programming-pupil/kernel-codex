package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
)

// Lesson 48: tools whose schema someone else wrote.

// notionCreatePage is the schema of Notion's create_page from Codex's
// tests (tools/jsonschema/testdata/json_schema_policy).
func notionCreatePage(t *testing.T) json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("jsonschema", "testdata", "json_schema_policy", "oversized_notion_create_page_input_schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Tools []struct {
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f.Tools[0].InputSchema
}

// The arguments gpt-6-luna gave create_page when lesson 48 sent it the
// schema compacted to 343 bytes: parent without its "type", which the
// compacted schema does not show; then, told what was missing, all of it.
const (
	firstTry  = `{"parent":{"page_id":"2f6c0e1a9b7d4c3e8a5b1d2c3e4f5a6b"},"properties":{"title":{"title":[{"text":{"content":"周报"}}]}},"markdown":"本周完成三件事"}`
	secondTry = `{"parent":{"type":"page_id","page_id":"2f6c0e1a9b7d4c3e8a5b1d2c3e4f5a6b"},"properties":{"title":{"type":"title","title":[{"type":"text","text":{"content":"周报"}}]}},"markdown":"本周完成三件事"}`
)

// TestPrepareSchema: create_page is cut to 343 bytes to send, its whole
// schema kept to check against; the tool is not strict.
func TestPrepareSchema(t *testing.T) {
	s, err := tools.PrepareSchema(notionCreatePage(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Full) != 9365 || len(s.Sent) != 343 || len(s.Passes) != 2 {
		t.Errorf("full %d bytes, sent %d, %d passes; want 9365, 343, 2", len(s.Full), len(s.Sent), len(s.Passes))
	}
	spec := s.Spec("create_page", "Create a Notion page.")
	if spec.Strict || string(spec.Parameters) != string(s.Sent) || string(spec.FullParameters) != string(s.Full) {
		t.Errorf("spec: strict %v, parameters %d bytes, full parameters %d bytes", spec.Strict, len(spec.Parameters), len(spec.FullParameters))
	}
	if err := tools.Check(spec); err != nil {
		t.Errorf("Check: %v", err)
	}

	// Under budget: one schema, nothing to check against but it.
	small, err := tools.PrepareSchema(json.RawMessage(`{"type":"object","properties":{"q":{"type":"string","title":"Q"}}}`), 0)
	if err != nil {
		t.Fatal(err)
	}
	if spec := small.Spec("search", ""); string(spec.Parameters) != `{"type":"object","properties":{"q":{"type":"string"}}}` || spec.FullParameters != nil || len(small.Changes) != 1 {
		t.Errorf("small: %s, full %s, changes %v", spec.Parameters, spec.FullParameters, small.Changes)
	}
}

// TestPrepareSchemaBudget: 0 is the default, 5,000 bytes; a budget of
// its own cuts less or more; below 0, nothing is cut.
func TestPrepareSchemaBudget(t *testing.T) {
	for _, tc := range []struct {
		budget, sent int
		passes       int
	}{
		{0, 343, 2},
		{jsonschema.DefaultBudget, 343, 2},
		{7000, 6845, 1},
		{20000, 9365, 0},
		{-1, 9365, 0},
		{100, 343, 4},
	} {
		s, err := tools.PrepareSchema(notionCreatePage(t), tc.budget)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Sent) != tc.sent || len(s.Passes) != tc.passes {
			t.Errorf("budget %d: sent %d bytes, %d passes; want %d, %d", tc.budget, len(s.Sent), len(s.Passes), tc.sent, tc.passes)
		}
	}
}

// TestPrepareSchemaRefuses: what cannot be the arguments of a tool.
func TestPrepareSchemaRefuses(t *testing.T) {
	for _, in := range []string{`{"type":"null"}`, `[1]`, `{"type":`} {
		if _, err := tools.PrepareSchema(json.RawMessage(in), 0); err == nil {
			t.Errorf("PrepareSchema(%s) took it", in)
		}
	}
}

// TestFullParametersNotSent: the whole schema stays here; the request
// has the cut-down one.
func TestFullParametersNotSent(t *testing.T) {
	s, err := tools.PrepareSchema(notionCreatePage(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s.Spec("create_page", "Create a Notion page."))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"function","name":"create_page","description":"Create a Notion page.","strict":false,"parameters":` + string(s.Sent) + `}`
	if string(b) != want {
		t.Errorf("sent  %s\nwant %s", b, want)
	}
}

// TestRunChecksTheWholeSchema: the model's first try fits the 343 bytes it
// was shown, but not the whole schema; Run says where, without running
// the tool. Its second try runs.
func TestRunChecksTheWholeSchema(t *testing.T) {
	s, err := tools.PrepareSchema(notionCreatePage(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := jsonschema.Validate(s.Sent, json.RawMessage(firstTry)); err != nil {
		t.Fatalf("the first try does not fit the schema sent: %v", err)
	}
	var got []string
	createPage := tools.New(s.Spec("create_page", "Create a Notion page."), func(_ context.Context, args json.RawMessage) (string, error) {
		got = append(got, string(args))
		return "created", nil
	})
	reg := tools.MustRegistry(createPage)
	call := codexapi.Item{Type: "function_call", CallID: "call_1", Name: "create_page", Arguments: firstTry}
	want := "error: the arguments do not fit the schema of create_page:\n" +
		`/parent: missing required property "type"` + "\n" +
		`/properties/title: missing required property "type"` + "\n" +
		`/properties/title/title/0: missing required property "type"`
	if out := reg.Run(context.Background(), call); out != want {
		t.Errorf("first try:\n%s\nwant:\n%s", out, want)
	}
	call.Arguments = secondTry
	if out := reg.Run(context.Background(), call); out != "created" {
		t.Errorf("second try: %s", out)
	}
	if len(got) != 1 || got[0] != secondTry {
		t.Errorf("the tool ran with %q", got)
	}
}

// TestCheckFullParameters: full parameters that are not JSON are a
// mistake, found when the tool is registered.
func TestCheckFullParameters(t *testing.T) {
	spec := codexapi.Tool{Type: "function", Name: "f", Parameters: []byte(`{"type":"object","properties":{}}`), FullParameters: []byte(`{"type":`)}
	if err := tools.Check(spec); err == nil || !strings.Contains(err.Error(), "full parameters are not JSON") {
		t.Errorf("Check = %v", err)
	}
}
