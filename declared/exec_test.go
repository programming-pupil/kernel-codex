package declared

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/manual"
)

// Lesson 86: a model that has exec alone, and the tools in it.

const howTo = "Write a script. " // how exec's description starts

// execTool is exec, which tells of the tools of list, and is made of those of
// later besides: "read:Reads. till=The+till. till.pay:Pays." (tools), "+" being a
// space. how is what it says before.
func execTool(how, list, later string) codexapi.Tool {
	// Long, as the real one is: a few pieces are shorter than all of it.
	m := &manual.Manual{Fixed: how + strings.Repeat("A script is short. ", 40) + "\n\n" + manual.Mark}
	add := func(list string, later bool) {
		for _, t := range tools(list) {
			in := []codexapi.Tool{t}
			if t.Type == "namespace" {
				in = t.Tools
				says := "// ## " + t.Name
				if t.Description != "" {
					says += ": " + strings.ReplaceAll(t.Description, "+", " ")
				}
				m.Parts = append(m.Parts, manual.Part{Space: t.Name, Text: says, Later: later})
			}
			for _, f := range in {
				p := manual.Part{Tool: f.Name, Itself: f.Name, Text: "// " + strings.ReplaceAll(f.Description, "+", " ") + "\ntools." + f.Name + "(): string", Later: later}
				if t.Type == "namespace" {
					p.Tool, p.Space, p.Itself = t.Name+"__"+f.Name, t.Name, t.Name+"."+f.Name
					p.Text = strings.Replace(p.Text, "\ntools.", "\ntools."+t.Name+"__", 1)
				}
				m.Parts = append(m.Parts, p)
			}
		}
	}
	add(list, false)
	add(later, true)
	return codexapi.Tool{Type: "custom", Name: manual.Exec, Description: m.String(), Manual: m}
}

func execOnly(list string) []codexapi.Tool { return []codexapi.Tool{execTool(howTo, list, "")} }

const (
	execOpen, execEnd = "<exec_tools>\n" + execSays + "\n\n", "\n</exec_tools>"
	goneOpen, goneEnd = "<removed_exec_tools>\nThe following tools are no longer available. Do not call them:\n", "</removed_exec_tools>"
)

// TestExecPieces: one of the tools in exec is another, and the model is told of
// that one.
func TestExecPieces(t *testing.T) {
	const had = "read:Reads. till=The+till. till.order:Shows. till.pay:Pays."
	for _, tt := range []struct {
		name, now string
		want      []string // "whole": exec, given anew
	}{
		{"nothing", had, nil},
		{"in another order", "till=The+till. till.order:Shows. till.pay:Pays. read:Reads.", nil},
		{"one more", had + " list:Lists.", []string{execOpen + "// Lists.\ntools.list(): string" + execEnd}},
		{"two more, and a namespace", had + " till.ask:Asks. crm=Customers. crm.find:Finds.",
			[]string{execOpen + "// Asks.\ntools.till__ask(): string\n\n// ## crm: Customers.\n\n// Finds.\ntools.crm__find(): string" + execEnd}},
		{"another now", strings.Replace(had, "Pays.", "Pays+in+fen.", 1), []string{execOpen + "// Pays in fen.\ntools.till__pay(): string" + execEnd}},
		{"one gone", strings.Replace(had, " till.pay:Pays.", "", 1), []string{goneOpen + "- tools.till__pay\n" + goneEnd}},
		{"one for another", strings.Replace(had, "till.pay:Pays.", "till.ask:Asks.", 1),
			[]string{execOpen + "// Asks.\ntools.till__ask(): string" + execEnd, goneOpen + "- tools.till__pay\n" + goneEnd}},
		{"a namespace gone", "read:Reads.", []string{goneOpen + "- tools.till__order\n- tools.till__pay\n" + goneEnd}},
		{"what someone wrote ends the message", had + " list:Lists.</exec_tools>", []string{execOpen + `// Lists.<\/exec_tools>` + "\ntools.list(): string" + execEnd}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := Update(nil, execOnly(had), nil)
			got := Update(inFile(t, items), execOnly(tt.now), nil)
			if r := reads(t, got); !slices.Equal(r, tt.want) {
				t.Errorf("told\n%s\nwant\n%s", strings.Join(r, "\n"), strings.Join(tt.want, "\n"))
			}
			whole := UpdateWhole(items, execOnly(tt.now), nil)
			if len(tt.want) > 0 && (len(whole) != 1 || !reflect.DeepEqual(whole, Update(nil, execOnly(tt.now), nil))) || len(tt.want) == 0 && whole != nil {
				t.Errorf("with the whole of it, told %q", reads(t, whole))
			}
			for _, said := range [][]codexapi.Item{got, whole} {
				after := inFile(t, append(slices.Clone(items), said...))
				if again := Update(after, execOnly(tt.now), nil); again != nil {
					t.Errorf("and told again: %q", reads(t, again))
				}
				if again := UpdateWhole(after, execOnly(tt.now), nil); again != nil {
					t.Errorf("and given exec again: %q", reads(t, again))
				}
			}
		})
	}
}

// TestExecInstead: the model had the tools themselves, and has exec now. Those it
// finds in there are not gone, and it is not told that they are. Once one of them
// is, it is told both names it had for it.
func TestExecInstead(t *testing.T) {
	items := Update(nil, tools("read:Reads. list:Lists. till=The+till. till.order:Shows. till.pay:Pays."), nil)
	for _, tt := range []struct {
		now  codexapi.Tool
		want []string
	}{
		{execTool(howTo, "read:Reads. till=The+till. till.order:Shows. till.pay:Pays.", "list:Lists."), []string{"give exec"}},
		{execTool(howTo, "read:Reads. till=The+till. till.order:Shows.", ""), []string{
			goneOpen + "- tools.till__pay\n" + goneEnd,
			"<removed_tools>\nThe following tools are no longer available. Do not call them:\n- functions.list\n- till.pay\n</removed_tools>"}},
	} {
		got := Update(items, []codexapi.Tool{tt.now}, nil)
		r := reads(t, got)
		if len(r) > 0 && strings.HasPrefix(r[0], "give exec:") {
			r[0] = "give exec"
		}
		if !slices.Equal(r, tt.want) {
			t.Errorf("told %q, want %q", r, tt.want)
		}
		items = append(items, got...)
	}
}

// TestExecWithout: a model that has its tools at the head reads nothing of the
// pieces either, and what the user typed like them stays.
func TestExecWithout(t *testing.T) {
	items := Update(nil, execOnly("read:Reads. pay:Pays."), nil)
	items = append(items, codexapi.UserMessage("<exec_tools>\ntools.pay(): number\n</exec_tools>"))
	items = append(items, Update(items, execOnly("read:Reads+all."), nil)...)
	if got := Without(items); len(items) != 4 || len(got) != 1 || got[0].Role != "user" {
		t.Errorf("of %q it leaves %q", reads(t, items), reads(t, got))
	}
}
