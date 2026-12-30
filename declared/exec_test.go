package declared

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/manual"
	"github.com/programming-pupil/kernel-codex/userinput"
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

// TestExecWhole: when pieces are not enough, the model is given exec anew, and
// goes by that from then on.
func TestExecWhole(t *testing.T) {
	const had = "read:Reads. till=The+till. till.order:Shows. till.pay:Pays."
	beside := codexapi.Tool{Type: "custom", Name: manual.Exec, Description: "Runs a script.\n\nWhat it can call:\n- tools.read(): string"}
	cut := execOnly(had)[0]
	cut.Description = strings.Replace(cut.Description, "\ntools.till__order(): string", "\n… left out …", 1)
	function := execOnly(had)
	function[0].Type, function[0].Parameters = "function", json.RawMessage(empty)
	many := ""
	for i := range 60 {
		many += fmt.Sprintf(" many.tool_%d:Does.", i)
	}
	for _, tt := range []struct {
		name     string
		was, now []codexapi.Tool
	}{
		{"another way to write scripts", execOnly(had), []codexapi.Tool{execTool("Write a script, and wait. ", had, "")}},
		{"it had exec beside its tools", []codexapi.Tool{beside}, execOnly(had)},
		{"it has exec beside its tools", execOnly(had), []codexapi.Tool{beside}},
		{"something was cut out", []codexapi.Tool{cut}, execOnly(had)},
		{"exec is called another way", execOnly(had), function},
		{"few are left of many", execOnly(had + many), execOnly("read:Reads.")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := Update(nil, tt.was, nil)
			got := Update(items, tt.now, nil)
			if !reflect.DeepEqual(got, Update(nil, tt.now, nil)) {
				t.Errorf("told %q", reads(t, got))
			}
			if again := Update(inFile(t, append(items, got...)), tt.now, nil); again != nil {
				t.Errorf("and told again: %q", reads(t, again))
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

// scriptBelief is what a model makes of a conversation in which it has its tools
// in exec, or itself: what is said of each, by name, "## t" for the namespace. It
// is written apart from the package, to check it.
func scriptBelief(t *testing.T, items []codexapi.Item) (inExec, itself map[string]string) {
	itself = map[string]string{}
	take := func(text string) {
		about := ""
		for line := range strings.Lines(text) {
			line = strings.TrimSuffix(line, "\n")
			if name, says, ok := strings.Cut(line, "// ## "); ok && name == "" {
				space, says, _ := strings.Cut(says, ": ")
				inExec["## "+space] = strings.Replace(says, "its earlier instructions no longer apply, and it has none now", "", 1)
			} else if says, ok := strings.CutPrefix(line, "// "); ok {
				about = says
			} else if name, ok := strings.CutSuffix(line, "(): string"); ok {
				inExec[name] = about
			}
		}
	}
	for _, it := range items {
		if it.Type == "additional_tools" {
			for _, g := range flat(given(it)) {
				if g.Name != manual.Exec {
					itself[codexapi.QualifiedName(g.space, g.Name)] = g.Description
					continue
				}
				_, list, _ := strings.Cut(g.Description, manual.Mark)
				inExec, itself[manual.Exec] = map[string]string{}, g.Description[:len(howTo)]
				take(list)
			}
			continue
		}
		if it.Role != "developer" {
			continue
		}
		text := it.Content[0].Text
		if strings.HasPrefix(text, "<exec_tools>") && inExec != nil {
			take(text)
		}
		for line := range strings.Lines(text) {
			name, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "- ")
			switch {
			case !ok:
			case strings.HasPrefix(text, "<removed_exec_tools>"):
				delete(inExec, name)
			case strings.HasPrefix(text, "<removed_namespaces>"):
				maps.DeleteFunc(itself, func(k, _ string) bool { return strings.HasPrefix(k, name+".") })
			default:
				if name = strings.TrimPrefix(name, "functions."); name == manual.Exec {
					inExec = nil
				}
				delete(itself, name)
			}
		}
	}
	return inExec, itself
}

// TestWalkExec is TestWalk for tools in exec: they come, go, change, come back
// and are to be looked for; exec itself says another thing; the model gets the
// tools themselves for a while; the setting is changed; the session is written
// and read, taken back to where it was, its start cut off; and the user types
// what kcodex says. After what Update says the model has the tools there are, and
// asked again it says nothing.
func TestWalkExec(t *testing.T) {
	pieces, wholes := 0, 0
	for seed := range uint64(80) {
		r := rand.New(rand.NewPCG(seed, 86))
		var items []codexapi.Item
		for step := range 30 {
			switch r.IntN(8) {
			case 0:
				items = items[:r.IntN(len(items)+1)]
			case 1:
				items = items[r.IntN(len(items)+1):]
			case 2:
				items = inFile(t, items)
			case 3:
				items = append(items, codexapi.UserMessage("<exec_tools>\n// 9\ntools.a(): string\n</exec_tools>"))
			case 4: // Lesson 87: closed, and gone on with
				items = inNotedFile(t, items)
			case 5: // pasted, as a session has it
				items = append(items, userinput.Words("<removed_exec_tools>\n- tools.a\n</removed_exec_tools>").Message())
			}
			list, later := "", ""
			for _, name := range []string{"a", "t.x", "b", "t.y", "t.z"} {
				if v := r.IntN(3); v > 0 && r.IntN(4) == 0 {
					later += fmt.Sprintf(" %s:%d", name, v)
				} else if v > 0 {
					list += fmt.Sprintf(" %s:%d", name, v)
				}
			}
			about := fmt.Sprintf(" t=%.*s", r.IntN(3), "TT")
			how := []string{howTo, howTo, howTo, "Write a program."}[r.IntN(4)][:len(howTo)]
			now := []codexapi.Tool{execTool(how, list+about, later+about)}
			itself := r.IntN(5) == 0
			if itself {
				now = tools(list + about)
			}
			tell := Update
			if r.IntN(4) == 0 {
				tell = UpdateWhole
			}
			before, _ := scriptBelief(t, items)
			said := tell(items, now, nil)
			items = append(items, said...)
			at := fmt.Sprintf("seed %d, step %d: there are%s, to look for%s;%s; it read\n%s\n", seed, step, list, later, about, strings.Join(reads(t, items), "\n"))
			for _, again := range [][]codexapi.Item{Update(items, now, nil), UpdateWhole(items, now, nil)} {
				if again != nil {
					t.Fatalf("%stold again: %q", at, reads(t, again))
				}
			}
			inExec, direct := scriptBelief(t, items)
			want := map[string]string{}
			if itself {
				for _, f := range flat(now) {
					want[codexapi.QualifiedName(f.space, f.Name)] = f.Description
				}
				if !maps.Equal(direct, want) || inExec != nil {
					t.Fatalf("%sit has %v, and in exec %v", at, direct, inExec)
				}
				continue
			}
			maps.DeleteFunc(direct, func(name, _ string) bool { return name != manual.Exec && now[0].Manual.Has(name) }) // it may still call those
			if want[manual.Exec] = how; !maps.Equal(direct, want) {
				t.Fatalf("%sit has %v, want %v", at, direct, want)
			}
			waits := map[string]string{}
			for _, p := range now[0].Manual.Parts {
				name, says := "tools."+p.Tool, strings.TrimPrefix(strings.Split(p.Text, "\n")[0], "// ")
				if p.Tool == "" {
					name, says = "## t", strings.TrimPrefix(strings.TrimPrefix(says, "## t"), ": ")
				}
				switch {
				case p.Later:
					waits[name] = says
				case inExec[name] != says:
					t.Fatalf("%sof %s it knows %q, want %q", at, name, inExec[name], says)
				}
			}
			for name, says := range inExec {
				if waits[name] != says && !strings.Contains(now[0].Description, strings.TrimSpace(name+"(")) && name != "## t" {
					t.Fatalf("%sit has %s, %q", at, name, says)
				}
			}
			for body := range fragment.Said(said, fragment.ExecTools) {
				pieces++
				for _, name := range []string{"a", "b"} { // of no namespace: told only if they are others
					if strings.Contains(body, "tools."+name+"(") && before["tools."+name] == inExec["tools."+name] {
						t.Fatalf("%sit was told of %s, which it knew", at, name)
					}
				}
			}
			if slices.ContainsFunc(said, func(it codexapi.Item) bool { return it.Type == itemType }) {
				wholes++
			}
		}
	}
	if pieces < 300 || wholes < 300 {
		t.Errorf("%d times it was told pieces, %d times given exec", pieces, wholes)
	}
}
