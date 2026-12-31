package models

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestInstructionsTemplate: an entry's system prompt is read where Codex's
// catalog has it now, or else where it had it before; "" is one too, and
// says there is to be none. Written out and read back it is the same.
// Lesson 78.
func TestInstructionsTemplate(t *testing.T) {
	text := func(s string) *string { return &s }
	for _, tt := range []struct {
		field string
		want  *string
	}{
		{``, nil},
		{`, "base_instructions": null`, nil},
		{`, "model_messages": {}`, nil},
		{`, "model_messages": {"instructions_template": "新"}`, text("新")},
		{`, "base_instructions": "旧"`, text("旧")},
		{`, "base_instructions": "旧", "model_messages": {"tools": null}`, text("旧")},
		{`, "base_instructions": "旧", "model_messages": {"instructions_template": "新"}`, text("新")},
		{`, "base_instructions": "旧", "model_messages": {"instructions_template": ""}`, text("")},
		{`, "base_instructions": ""`, text("")},
	} {
		c, err := ParseCatalog([]byte(`{"models": [` + entryJSON(tt.field) + `]}`))
		if err != nil {
			t.Errorf("%s: %v", tt.field, err)
			continue
		}
		if got := c.Models[0].ModelMessages.InstructionsTemplate; !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: read as %s", tt.field, quote(got))
		}
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := ParseCatalog(b); err != nil || !reflect.DeepEqual(back, c) {
			t.Errorf("%s: written out and read back: %s, %v", tt.field, b, err)
		}
	}
	if _, err := ParseCatalog([]byte(`{"models": [` + entryJSON(`, "base_instructions": 1`) + `]}`)); err == nil {
		t.Error("base_instructions 1 was read")
	}
}

func quote(s *string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestBundledHasNoInstructions: the prompts of Codex's catalog are not in
// kcodex's, and every model it knows gets kcodex's own. So it is with what it
// says of the room.
func TestBundledHasNoInstructions(t *testing.T) {
	for _, m := range BundledCatalog().Models {
		if m.ModelMessages.InstructionsTemplate != nil {
			t.Errorf("%s has a prompt of its own", m.Slug)
		}
		if m.ModelMessages.TokenBudget != (TokenBudgetMessages{}) { // Lesson 106
			t.Errorf("%s says when it is told of the room, and how: Codex's words are for tools of Codex's", m.Slug)
		}
	}
}
