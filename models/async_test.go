package models

import (
	"encoding/json"
	"testing"
)

// TestAsksWithoutWaiting: the catalog says which models may ask and go on,
// most of them by the tool's old name.
func TestAsksWithoutWaiting(t *testing.T) {
	for name, want := range map[string]bool{
		"gpt-6.2-sol": true, "gpt-6.2-astra": true, "gpt-6-luna": true, "gpt-6-sol": true,
		"gpt-5.6-sol": false, "gpt-5.5": false, "no-such-model": false,
	} {
		if m := BundledCatalog().Lookup(name, Bundled); m.AsksWithoutWaiting() != want {
			t.Errorf("%s: %v, want %v (%q)", name, !want, want, m.ExperimentalSupportedTools)
		}
	}
	m := Info{ExperimentalSupportedTools: []string{"clock", "send_message_to_user_async"}}
	if m.AsksWithoutWaiting() {
		t.Errorf("%q: only the tool that sends messages, and none that asks", m.ExperimentalSupportedTools)
	}
}

// TestToolMessage: null and nothing leave the tool's words alone, "" takes
// them away. A copy of an entry is changed on its own.
func TestToolMessage(t *testing.T) {
	read := func(message string) *ToolMessage {
		t.Helper()
		var m Info
		if err := json.Unmarshal([]byte(`{"slug":"m","model_messages":{"tools":{"send_user_message_async":`+message+`}}}`), &m); err != nil {
			t.Fatal(err)
		}
		return m.clone().ModelMessages.Tools.SendUserMessageAsync
	}
	if m := read(`null`); m != nil {
		t.Errorf("null: %+v", m)
	}
	if m := read(`{"description":null}`); m.Description != nil || m.Parameters != nil {
		t.Errorf("a null description: %+v", m)
	}
	if m := read(`{"description":"","parameters":"{}"}`); m.Description == nil || *m.Description != "" || m.Parameters == nil || *m.Parameters != "{}" {
		t.Errorf("an empty description: %+v", m)
	}

	words := "Ask."
	m := Info{ExperimentalSupportedTools: []string{"clock"}, ModelMessages: ModelMessages{Tools: ToolMessages{SendUserMessageAsync: &ToolMessage{Description: &words}}}}
	c := m.clone()
	c.ExperimentalSupportedTools[0] = "changed"
	c.ModelMessages.Tools.SendUserMessageAsync.Description = nil
	if m.ExperimentalSupportedTools[0] != "clock" || m.ModelMessages.Tools.SendUserMessageAsync.Description == nil {
		t.Errorf("changing a copy changed the entry: %+v", m)
	}
}

// TestTellsTime: gpt-6 and later have the tools of the clock, gpt-5 has
// not. Lesson 68.
func TestTellsTime(t *testing.T) {
	for name, want := range map[string]bool{
		"gpt-6.2-sol": true, "gpt-6-luna": true, "gpt-5.6-luna": false, "gpt-5.5": false, "no-such-model": false,
	} {
		if m := BundledCatalog().Lookup(name, Bundled); m.TellsTime() != want {
			t.Errorf("%s: %v, want %v", name, !want, want)
		}
	}
}
