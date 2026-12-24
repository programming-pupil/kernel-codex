package tools

import (
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestWithPrefixes: whose description gets a prefix, and how it is put
// there. The tools handed in are never changed: the next turn's model may
// have other prefixes, or none.
func TestWithPrefixes(t *testing.T) {
	list := func() []codexapi.Tool {
		return []codexapi.Tool{
			{Type: "function", Name: "exec_command", Description: "Runs a command."},
			codexapi.CustomTool("apply_patch", "Edits files.", nil),
			{Type: "function", Name: "bare"},
			codexapi.NamespaceTool("functions", "", codexapi.Tool{Type: "function", Name: "inner", Description: "In functions."}),
			codexapi.NamespaceTool("mcp", "", codexapi.Tool{Type: "function", Name: "exec_command", Description: "Someone else's."}),
		}
	}
	ts := list()
	got, err := WithPrefixes(ts, map[string]string{
		"exec_command": "  Not for editing files. \n",
		"apply_patch":  "Use this for every edit.",
		"bare":         "Now it says something.",
		"inner":        "Seen as functions.inner.",
		"mcp":          "A namespace is not a tool.",
		"write_stdin":  strings.Repeat("not here, so not counted ", 20),
	})
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, tool := range got {
		said = append(said, tool.Description)
		for _, in := range tool.Tools {
			said = append(said, in.Description)
		}
	}
	want := []string{
		"Not for editing files.\n\nRuns a command.",
		"Use this for every edit.\n\nEdits files.",
		"Now it says something.",
		"", "Seen as functions.inner.\n\nIn functions.",
		"", "Someone else's.",
	}
	if !reflect.DeepEqual(said, want) {
		t.Errorf("descriptions:\n%q\nwant:\n%q", said, want)
	}
	if !reflect.DeepEqual(ts, list()) {
		t.Error("the tools handed in were changed")
	}
}

// TestWithPrefixesLimit: 256 bytes in all, two of them for the blank line
// after each; one byte more, and no tool has a prefix.
func TestWithPrefixesLimit(t *testing.T) {
	ts := []codexapi.Tool{{Type: "function", Name: "a", Description: "A."}, {Type: "function", Name: "b", Description: "B."}}
	for _, tt := range []struct {
		a, b int // the prefixes' lengths
		ok   bool
	}{
		{254, 0, true},
		{255, 0, false},
		{126, 126, true},
		{126, 127, false},
	} {
		got, err := WithPrefixes(ts, map[string]string{"a": strings.Repeat("x", tt.a), "b": strings.Repeat("y", tt.b)})
		if (err == nil) != tt.ok {
			t.Errorf("%d and %d bytes: %v", tt.a, tt.b, err)
		}
		if err != nil && !reflect.DeepEqual(got, ts) {
			t.Errorf("%d and %d bytes: refused, and the tools are %+v", tt.a, tt.b, got)
		}
	}
	// Bytes, not characters: a Chinese one takes three.
	if _, err := WithPrefixes(ts, map[string]string{"a": strings.Repeat("改", 85)}); err == nil {
		t.Error("85 Chinese characters are 255 bytes, and were let through")
	}
}
