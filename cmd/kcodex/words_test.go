package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/models"
)

// TestPromptInputWords: -blocks says which words are the catalog's, and of
// those not used, why. When all are kcodex's own, it says nothing: that is
// what TestPromptInputBlocks has. Lesson 79.
func TestPromptInputWords(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	text := func(s string) *string { return &s }
	for _, tt := range []struct {
		name  string
		words models.ModelMessages
		args  []string
		want  string
	}{
		{"both", models.ModelMessages{InstructionsTemplate: text("你是 A。"), ContentFilterGuidance: text("停。"),
			Tools: models.ToolMessages{Prefixes: map[string]string{"b": "二", "a": "一"},
				SendUserMessageAsync: &models.ToolMessage{Description: text("问。")}}}, nil, `
from the model catalog, for gpt-6-luna, in place of kcodex's own words:
    instructions_template                  11 bytes  the instructions
    content_filter_guidance                 6 bytes  when a content filter stops an answer
    tools: description prefixes             6 bytes  in front of what is said of a, b
    tools: send_user_message_async          6 bytes  what is said of request_user_input_async
`},
		{"not used", models.ModelMessages{InstructionsTemplate: text(""), ContentFilterGuidance: text(strings.Repeat("a", 1600))},
			[]string{"-c", "model_instructions_file=mine.md"}, `
from the model catalog, for gpt-6-luna, in place of kcodex's own words:
    instructions_template                   0 bytes  the instructions
                                     not used, kcodex's own is: model_instructions_file goes before it
    content_filter_guidance             1,600 bytes  when a content filter stops an answer
                                     not used, kcodex's own is: has 1600 bytes, more than 512
`},
		{"of the room", models.ModelMessages{InstructionsTemplate: text("你是 A。"), TokenBudget: models.TokenBudgetMessages{ReminderMessageTemplate: text("剩 {n_remaining}。用 `notes` 记下来。")},
			Tools: models.ToolMessages{ContextManagement: models.ContextManagementMessages{GetContextRemaining: &models.ToolMessage{Description: text("还剩多少？")}, NewContext: &models.ToolMessage{Description: text("换一个。")}}}}, nil, `
from the model catalog, for gpt-6-luna, in place of kcodex's own words:
    instructions_template                  11 bytes  the instructions
    token_budget: reminder                 44 bytes  with little room left (the feature token_budget)
                                     not used, kcodex's own is: names notes, a tool the model does not have
    tools: get_context_remaining           15 bytes  what is said of get_context_remaining
    tools: new_context                     12 bytes  what is said of new_context
`}, // Lessons 106 and 107
	} {
		if err := os.WriteFile("mine.md", []byte("你是 B。"), 0o666); err != nil {
			t.Fatal(err)
		}
		c := models.BundledCatalog()
		for i := range c.Models {
			c.Models[i].ModelMessages = models.ModelMessages{InstructionsTemplate: text("别的模型。")}
			if c.Models[i].Slug == "gpt-6-luna" {
				c.Models[i].ModelMessages = tt.words
			}
		}
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		path := t.TempDir() + "/catalog.json"
		if err := os.WriteFile(path, b, 0o666); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "prompt-input", "-blocks", "-c", "model_catalog_json=" + path}, append(tt.args, "你好")...), &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit code = %d, stderr: %s", tt.name, code, stderr.String())
		}
		if !strings.HasSuffix(stdout.String(), tt.want) {
			t.Errorf("%s: got\n%s\nwant it to end\n%s", tt.name, stdout.String(), tt.want)
		}
	}
}
