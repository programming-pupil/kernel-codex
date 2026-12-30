package declared

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

const empty = `{"type":"object","properties":{}}`

func fn(name, about string) codexapi.Tool {
	return codexapi.Tool{Type: "function", Name: name, Description: about, Parameters: json.RawMessage(empty)}
}

// tools reads "read:Reads. till.pay:Pays." and "till=The till." into tools: a
// name with a dot is a namespace's, "=" says what a namespace says of itself.
func tools(list string) []codexapi.Tool {
	var out []codexapi.Tool
	about := map[string]string{}
	for _, w := range strings.Fields(list) {
		if name, says, ok := strings.Cut(w, "="); ok {
			about[name] = says
			continue
		}
		name, says, _ := strings.Cut(w, ":")
		if name == codexapi.ToolSearchTool {
			out = append(out, codexapi.ToolSearch(says, json.RawMessage(empty)))
			continue
		}
		space, member, ok := strings.Cut(name, ".")
		if !ok {
			out = append(out, fn(name, says))
			continue
		}
		i := slices.IndexFunc(out, func(t codexapi.Tool) bool { return t.Type == "namespace" && t.Name == space })
		if i < 0 {
			i = len(out)
			out = append(out, codexapi.NamespaceTool(space, about[space]))
		}
		out[i].Tools = append(out[i].Tools, fn(member, says))
	}
	return out
}

// reads is what items say, as a person reads it: an item that gives tools as
// tools takes them.
func reads(t *testing.T, items []codexapi.Item) []string {
	t.Helper()
	var out []string
	for _, it := range items {
		kind := map[string]string{"additional_tools": "give", "tool_search_output": "found"}[it.Type]
		if kind == "" {
			out = append(out, it.Content[0].Text)
			continue
		}
		if kind == "give" && it.Role != "developer" || it.Tools == nil {
			t.Errorf("the API refuses %+v", it)
		}
		var ts []codexapi.Tool
		if err := json.Unmarshal(it.Tools, &ts); err != nil {
			t.Fatal(err)
		}
		words := []string{kind}
		for _, tool := range ts {
			switch {
			case tool.Type != "namespace":
				words = append(words, tool.Name+":"+tool.Description)
				continue
			case tool.Name != codexapi.FunctionsNamespace:
				words = append(words, tool.Name+"="+tool.Description)
			}
			for _, f := range tool.Tools {
				words = append(words, codexapi.QualifiedName(tool.Name, f.Name)+":"+f.Description)
			}
		}
		out = append(out, strings.Join(words, " "))
	}
	return out
}

// inFile is items as they come back from a session's file.
func inFile(t *testing.T, items []codexapi.Item) []codexapi.Item {
	t.Helper()
	b, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	var out []codexapi.Item
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// inNotedFile is inFile of a kcodex that writes the notes down. Lesson 87.
func inNotedFile(t *testing.T, items []codexapi.Item) []codexapi.Item {
	t.Helper()
	var out []codexapi.Item
	for _, it := range items {
		b, err := json.Marshal(codexapi.Filed(it))
		if err != nil {
			t.Fatal(err)
		}
		var back codexapi.Filed
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		out = append(out, codexapi.Item(back))
	}
	return out
}

// TestFirst: a model that was told nothing is given all the tools there are, in
// the item that was at the head of each request till now, byte for byte; none,
// if there are none: that says that they are told of here.
func TestFirst(t *testing.T) {
	for _, list := range []string{"read:Reads. till=The_till. till.pay:Pays. list:Lists. tool_search:Finds.", "read:Reads.", ""} {
		got := Update([]codexapi.Item{codexapi.UserMessage("在吗")}, tools(list), nil)
		want, err := codexapi.AdditionalTools(tools(list))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("%s: the model is told\n%+v\nwant\n%+v", list, got, want)
		}
		if !Any(got) || Any(nil) {
			t.Error("Any does not see where the tools are")
		}
		if again := Update(inFile(t, got), tools(list), nil); again != nil {
			t.Errorf("%s: told again: %+v", list, again)
		}
	}
}

// TestChanges: what a model with some tools is told when it has others.
func TestChanges(t *testing.T) {
	const had = "read:Reads. till=The_till. till.order:Shows. till.pay:Pays."
	for _, tt := range []struct {
		name, now string
		want      []string
	}{
		{"nothing", had, nil},
		{"another order", "till=The_till. till.pay:Pays. till.order:Shows. read:Reads.", nil},
		{"one more", had + " list:Lists.", []string{"give list:Lists."}},
		{"one more in a namespace", had + " till.refund:Refunds.", []string{"give till=The_till. till.refund:Refunds."}},
		{"two more, and a namespace", had + " list:Lists. crm=Customers. crm.find:Finds. find:Finds.",
			[]string{"give list:Lists. find:Finds. crm=Customers. crm.find:Finds."}},
		{"another now", strings.Replace(had, "Pays.", "Pays_in_fen.", 1), []string{"give till=The_till. till.pay:Pays_in_fen."}},
		{"the same name elsewhere", had + " pay:Pays.", []string{"give pay:Pays."}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := Update(nil, tools(had), nil)
			got := Update(items, tools(tt.now), nil)
			if r := reads(t, got); !slices.Equal(r, tt.want) {
				t.Errorf("told %q, want %q", r, tt.want)
			}
			if again := Update(inFile(t, append(items, got...)), tools(tt.now), nil); again != nil {
				t.Errorf("and told again: %q", reads(t, again))
			}
		})
	}
}

// TestSchemaChanged: the words are the same, the parameters are not.
func TestSchemaChanged(t *testing.T) {
	pay := fn("pay", "Pays.")
	items := Update(nil, []codexapi.Tool{pay}, nil)
	pay.Parameters = json.RawMessage(`{"type":"object","properties":{"fen":{"type":"integer"}}}`)
	got := Update(items, []codexapi.Tool{pay}, nil)
	if len(got) != 1 || !strings.Contains(string(got[0].Tools), `"fen"`) {
		t.Fatalf("told %+v", got)
	}
	pay.FullParameters = json.RawMessage(`{}`) // it is not sent (Lesson 48)
	if again := Update(append(items, got...), []codexapi.Tool{pay}, nil); again != nil {
		t.Errorf("told again, of what no model sees: %+v", again)
	}
}

// TestHosted: what the server runs is not told of. In the history it takes the
// item, 200, and leaves the tool out.
func TestHosted(t *testing.T) {
	ts := append(tools("read:Reads."), codexapi.HostedWebSearch(codexapi.WebSearch{}))
	got := Update(nil, ts, nil)
	if r := reads(t, got); !slices.Equal(r, []string{"give read:Reads."}) {
		t.Errorf("told %q", r)
	}
	if again := Update(got, ts, nil); again != nil {
		t.Errorf("told again: %+v", again)
	}
}

// TestNotOurs: an item in the history that kcodex cannot read gives nothing.
func TestNotOurs(t *testing.T) {
	items := []codexapi.Item{{Type: "additional_tools", Role: "developer", Tools: json.RawMessage(`{"a":1}`)}}
	if r := reads(t, Update(items, tools("read:Reads."), nil)); !slices.Equal(r, []string{"give read:Reads."}) {
		t.Errorf("told %q", r)
	}
}
