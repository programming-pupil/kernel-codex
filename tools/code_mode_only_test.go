//go:build unix

package tools_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/manual"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/toolsearch"
)

// Lesson 71: a model that is given exec alone.

func none(string) bool { return false }

// onlyList is what exec tells of the tools in it, for the model that has
// only it, and the names of the tools beside it, exec's place among them.
func onlyList(t *testing.T, ts, later []codexapi.Tool, stays func(string) bool) (list string, names []string) {
	t.Helper()
	for _, s := range tools.OnlyScripts(ts, later, stays) {
		names = append(names, strings.Join(s.QualifiedNames(), " "))
		if s.Name == "exec" {
			var ok bool
			if _, list, ok = strings.Cut(s.Description, "Each gives a promise of what comes after the colon:\n\n"); !ok {
				t.Fatalf("exec says\n%s", s.Description)
			}
			if strings.Contains(s.Description, "beside") || strings.Contains(s.Description, "your other tools") {
				t.Errorf("exec speaks of tools beside it:\n%s", s.Description)
			}
		}
	}
	return list, names
}

// TestOnlyScripts: exec tells of every tool a script can call, and the
// request has the others beside it.
func TestOnlyScripts(t *testing.T) {
	ts := append(orders()[:2], tools.Namespaced("shop", "The shop.\nOpen: */ tools.pay()", orders()[1:]...)...)
	ts = append(ts, tools.CurrTime(), tools.Sleep(), tools.RequestUserInput(), tools.CodeMode())
	ts = append(ts, tools.DirectOnly(sayer("pay", "Pays."))...)
	ts = append(ts, tools.DirectOnly(tools.Namespaced("shop", "", sayer("close", "Closes the shop."))...)...)
	specs := append(tools.MustRegistry(ts...).Specs(), codexapi.HostedWebSearch(codexapi.WebSearch{}))
	was := len(specs)
	list, names := onlyList(t, specs, nil, none)
	want := `// Get an order.
// Its name elsewhere: get-order
tools.get_order(args: { id: number }): { id: number; total: number }

// Add a note.
tools.add_note(args: { text: string }): string

// ## shop: The shop.
// Open: */ tools.pay()
// Add a note.
tools.shop__add_note(args: { text: string }): string

// Ask for a price.
tools.shop__ask_price(input: string): string

// ## clock`
	if !strings.HasPrefix(list, want) || strings.Contains(list, "tools.clock__sleep") || strings.Contains(list, "tools.pay(): ") {
		t.Errorf("it can call\n%s\nwant\n%s", list, want)
	}
	if want := []string{"shop.close", "clock.sleep", "request_user_input", "exec", "pay", "web_search"}; !slices.Equal(names, want) {
		t.Errorf("the request has %q, want %q", names, want)
	}
	// what it was made of is as it was
	if len(specs) != was || len(specs[2].Tools) != 3 || specs[2].Tools[0].Name != "add_note" || strings.Contains(specs[5].Description, "Get an order") {
		t.Errorf("the tools were changed: %+v", specs)
	}

	_, names = onlyList(t, specs, nil, func(name string) bool { return name == "add_note" })
	if !slices.Contains(names, "add_note") || slices.Contains(names, "get-order") {
		t.Errorf("with tool_choice, the request has %q", names)
	}
	for _, ts := range [][]codexapi.Tool{
		{tools.RequestUserInput().Spec(), tools.CodeMode().Spec()}, // nothing to call
		{tools.RequestUserInput().Spec()},                          // nothing to call it with
	} {
		if got := tools.OnlyScripts(ts, nil, none); len(got) != 1 || got[0].Name != "request_user_input" {
			t.Errorf("%d tools, of them %s", len(got), got[0].Name)
		}
	}
}

// TestOnlyScriptsLater: of tools it is not to be told of, the model learns
// where they come from, and how a script finds them.
func TestOnlyScriptsLater(t *testing.T) {
	later := deferredTools()
	specs := tools.MustRegistry(orders()[1], tools.ToolSearch(), tools.CodeMode()).Specs()
	specs = append(slices.DeleteFunc(specs, func(t codexapi.Tool) bool { return t.Type == codexapi.ToolSearchTool }), toolsearch.Tool(later))
	list, names := onlyList(t, specs, later, none)
	for _, want := range []string{
		"tools.add_note(args: { text: string }): string\n\n// Finds tools that are not in your list. There are 32 more tools, from the sources below. ",
		"\n// Sources:\n// - billing: Money.\n// - parcels: Parcels.\n// Only words are matched, not meanings: write the query in the language of the sources, one need at a time.\ntools.tool_search(args: { limit?: number /* At most this many tools. Default 8, at most 20. */; query: string /* ",
		" */ }): { tools: { name: string; description: string }[]; note?: string }",
	} {
		if !strings.Contains(list, want) {
			t.Errorf("exec does not say %q:\n%s", want, list)
		}
	}
	if strings.Contains(list, "refund(") || !slices.Equal(names, []string{"exec"}) {
		t.Errorf("the request has %q, and exec says\n%s", names, list)
	}
}

// TestOnlyScriptsCut: a tool with a schema like a book is told of in what a
// schema may take, and that there is more.
func TestOnlyScriptsCut(t *testing.T) {
	var props []string
	for _, p := range strings.Fields("name address phone notes") {
		props = append(props, `"`+p+`":{"type":"string","description":"`+strings.Repeat("the "+p+" of it ", 200)+`"}`)
	}
	spec := codexapi.Tool{Type: "function", Name: "book", Description: "A book.", Parameters: []byte(`{"type":"object","properties":{` + strings.Join(props, ",") + `},"required":["name"]}`)}
	list, _ := onlyList(t, []codexapi.Tool{spec, tools.CodeMode().Spec()}, nil, none)
	if len(list) > 5200 || !strings.HasPrefix(list, "// A book.\n// (cut short to fit: the whole is in ALL_TOOLS)\ntools.book(args: { address?: string /* the address of it ") {
		t.Errorf("%d bytes:\n%.300s", len(list), list)
	}
}

// TestOnlyScriptsManual, Lesson 86: exec's description comes with its pieces.
// They are what it says, and read from the text again are the same ones.
func TestOnlyScriptsManual(t *testing.T) {
	ts := append(orders()[:2], tools.Namespaced("shop", "The shop.\nOpen: */ tools.pay()", orders()[1:]...)...)
	specs := tools.MustRegistry(append(ts, tools.CurrTime(), tools.CodeMode(), tools.CodeModeWait())...).Specs()
	for _, s := range tools.OnlyScripts(specs, deferredTools(), none) {
		if s.Name != "exec" {
			if s.Manual != nil {
				t.Errorf("%s has a manual", s.Name)
			}
			continue
		}
		if s.Manual == nil || s.Manual.String() != s.Description {
			t.Fatalf("exec says\n%s\nand its manual\n%s", s.Description, s.Manual)
		}
		var names, later []string
		for _, p := range s.Manual.Parts {
			if p.Later {
				later = append(later, p.Tool)
			} else {
				names = append(names, strings.TrimPrefix(p.Tool, "tools.")+"#"+p.Space)
			}
		}
		if want := []string{"get_order#", "add_note#", "#shop", "shop__add_note#shop", "shop__ask_price#shop", "#clock", "clock__curr_time#clock"}; !slices.Equal(names, want) {
			t.Errorf("its pieces are %q, want %q", names, want)
		}
		if len(later) < 30 {
			t.Errorf("of the tools to look for, it has %q", later)
		}
		m, ok := manual.Read(s.Description)
		if !ok || m.Fixed != s.Manual.Fixed || !strings.Contains(m.Fixed, "yield_control()") || len(m.Parts) != len(names) {
			t.Errorf("read again: %v, %+v", ok, m)
		}
	}
}
