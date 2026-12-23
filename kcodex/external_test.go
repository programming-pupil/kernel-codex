package kcodex_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 48: a tool whose schema someone else wrote.

// TestExternalTool: Notion's create_page, its schema from Codex's tests,
// given to an Agent by a program. The request has the schema cut down to
// 343 bytes, not strict. The model calls it as gpt-6-luna did when lesson
// 48 sent it that schema, without parent's "type"; the error goes back to
// it, saying what is missing, and the tool does not run. Its second call,
// as gpt-6-luna's second, runs.
func TestExternalTool(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "tools", "jsonschema", "testdata", "json_schema_policy", "oversized_notion_create_page_input_schema.json"))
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
	s, err := kcodex.PrepareSchema(f.Tools[0].InputSchema, 0)
	if err != nil {
		t.Fatal(err)
	}
	first := codexapi.Item{Type: "function_call", CallID: "call_1", Name: "create_page",
		Arguments: `{"parent":{"page_id":"2f6c0e1a9b7d4c3e8a5b1d2c3e4f5a6b"},"properties":{"title":{"title":[{"text":{"content":"周报"}}]}},"markdown":"本周完成三件事"}`}
	second := first
	second.CallID = "call_2"
	second.Arguments = `{"parent":{"type":"page_id","page_id":"2f6c0e1a9b7d4c3e8a5b1d2c3e4f5a6b"},"properties":{"title":{"type":"title","title":[{"type":"text","text":{"content":"周报"}}]}},"markdown":"本周完成三件事"}`
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			var ran []string
			createPage := kcodex.NewTool(s.Spec("create_page", "Create a Notion page."),
				func(_ context.Context, args json.RawMessage) (string, error) {
					ran = append(ran, string(args))
					return "页面已建好", nil
				})
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{Tools: []kcodex.Tool{createPage}}},
				modeltest.Calls(first), modeltest.Calls(second), modeltest.Answer("建好了。"))
			if _, err := h.Run("在 Notion 里新建一个页面"); err != nil {
				t.Fatal(err)
			}
			ps := h.Prompts()
			if len(ps) != 3 {
				t.Fatalf("%d requests, want 3", len(ps))
			}
			sent := ps[0].Tools[0]
			if sent.Strict || len(sent.Parameters) != 343 {
				t.Errorf("the tool sent: strict %v, parameters %d bytes", sent.Strict, len(sent.Parameters))
			}
			outputs := func(p int) []string {
				var out []string
				for _, it := range ps[p].Input {
					if it.Type == "function_call_output" {
						out = append(out, it.Output)
					}
				}
				return out
			}
			if o := outputs(1); len(o) != 1 || !strings.HasPrefix(o[0], "error: the arguments do not fit the schema of create_page:\n/parent: missing required property \"type\"") {
				t.Errorf("after the first call: %q", o)
			}
			if o := outputs(2); len(o) != 2 || o[1] != "页面已建好" {
				t.Errorf("after the second call: %q", o)
			}
			if len(ran) != 1 || ran[0] != second.Arguments {
				t.Errorf("the tool ran with %q", ran)
			}
		})
	}
}
