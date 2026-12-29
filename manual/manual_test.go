package manual

import (
	"slices"
	"strings"
	"testing"
)

// till are the pieces of a small shop, as package tools makes them: a tool of no
// namespace, one namespace that says something of itself, in two lines, and one
// that says nothing.
func till() *Manual {
	return &Manual{Fixed: "Write a script.\n\n" + Mark, Parts: []Part{
		{Tool: "read", Text: "// Reads a file.\ntools.read(args: { path: string }): string"},
		{Space: "till", Text: "// ## till: The till.\n// Open till six."},
		{Tool: "till__order", Space: "till", Text: "// Shows an order.\n// All of it.\ntools.till__order(args: { id: string }): string"},
		{Tool: "till__pay", Space: "till", Text: "tools.till__pay(): string"},
		{Space: "crm", Text: "// ## crm"},
		{Tool: "crm__find", Space: "crm", Text: "// ## Usage\n// Finds.\ntools.crm__find(args: { q: string }): string"},
		{Tool: "crm__old", Space: "crm", Text: "tools.crm__old(): string", Later: true},
	}}
}

// TestRead: a description taken apart has every tool and every namespace in it,
// and together they are what it was.
func TestRead(t *testing.T) {
	whole := till().String()
	want := `Write a script.

Your tools. Each gives a promise of what comes after the colon:

// Reads a file.
tools.read(args: { path: string }): string

// ## till: The till.
// Open till six.
// Shows an order.
// All of it.
tools.till__order(args: { id: string }): string

tools.till__pay(): string

// ## crm
// ## Usage
// Finds.
tools.crm__find(args: { q: string }): string`
	if whole != want {
		t.Fatalf("the description is\n%s\nwant\n%s", whole, want)
	}
	m, ok := Read(whole)
	if !ok || m.Fixed != till().Fixed {
		t.Fatalf("Read: %v, %+v", ok, m)
	}
	var names []string
	for _, p := range m.Parts {
		names = append(names, p.Tool+"#"+p.Space)
	}
	if want := []string{"read#", "#till", "till__order#till", "till__pay#", "#crm", "crm__find#crm"}; !slices.Equal(names, want) {
		t.Errorf("it has %q, want %q", names, want)
	}
	if none, ok := Read((&Manual{Fixed: till().Fixed}).String()); !ok || len(none.Parts) != 0 {
		t.Errorf("without a tool: %v, %+v", ok, none)
	}
}

// TestReadCut: what is no such description, or not all of one.
func TestReadCut(t *testing.T) {
	whole := till().String()
	for name, text := range map[string]string{
		"exec beside other tools": "Runs a script.\n\nWhat it can call, and what each gives:\n- tools.read(args): string",
		"the end cut off":         whole[:strings.Index(whole, "// Finds.")],
		"the middle cut out":      strings.Replace(whole, "\ntools.till__order(args: { id: string }): string", "\n… 900 tokens left out …", 1),
		"the start of it alone":   whole[:20],
	} {
		if m, ok := Read(text); ok {
			t.Errorf("%s: it was read: %+v", name, m)
		}
	}
}
