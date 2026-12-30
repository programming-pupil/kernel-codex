package declared

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// TestGone: what a model that had tools is told of those it has no more.
func TestGone(t *testing.T) {
	const had = "read:Reads. till=The_till. till.order:Shows. till.pay:Pays. crm=Customers. crm.find:Finds."
	const all = "<removed_tools>\nThe following tools are no longer available. Do not call them:\n"
	const groups = "<removed_namespaces>\nThe following namespaces are no longer available. Do not call tools in them unless those tools are declared in a later update:\n"
	for _, tt := range []struct {
		name, now string
		want      []string
	}{
		{"one of a namespace", "read:Reads. till=The_till. till.order:Shows. crm=Customers. crm.find:Finds.",
			[]string{all + "- till.pay\n</removed_tools>"}},
		{"a plain one, and a whole namespace", "till=The_till. till.order:Shows. till.pay:Pays.",
			[]string{all + "- functions.read\n</removed_tools>", groups + "- crm\n</removed_namespaces>"}},
		{"one for another", strings.Replace(had, "till.pay:Pays.", "till.ask:Asks.", 1),
			[]string{"give till=The_till. till.ask:Asks.", all + "- till.pay\n</removed_tools>"}},
		{"all", "", []string{all + "- functions.read\n</removed_tools>", groups + "- till\n- crm\n</removed_namespaces>"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := Update(nil, tools(had), nil)
			got := Update(items, tools(tt.now), nil)
			if r := reads(t, got); !slices.Equal(r, tt.want) {
				t.Errorf("told\n%s\nwant\n%s", strings.Join(r, "\n"), strings.Join(tt.want, "\n"))
			}
			items = inFile(t, append(items, got...))
			if again := Update(items, tools(tt.now), nil); again != nil {
				t.Errorf("and told again: %q", reads(t, again))
			}
			// Back they are given anew: the model was told not to call them.
			back := Update(items, tools(had), nil)
			if r := reads(t, back); len(r) == 0 || !strings.HasPrefix(r[0], "give ") {
				t.Errorf("they are back, and the model is told %q", r)
			}
			if again := Update(append(items, back...), tools(had), nil); again != nil {
				t.Errorf("back, and told again: %q", reads(t, again))
			}
		})
	}
}

// TestSays: a namespace says something else of itself. A tool of it that is new
// brings that along; else it is told in words, someone else's between the marks.
func TestSays(t *testing.T) {
	till := func(about, more string) []codexapi.Tool {
		ts := tools("till.order:Shows. " + more)
		ts[0].Description = about
		return ts
	}
	const open, end = "<namespace_instructions>\n", "\n</namespace_instructions>"
	items := Update(nil, till("The till.", ""), nil)
	for _, tt := range []struct {
		about, more string
		want        []string
	}{
		{"The till.", "", nil},
		{"The till. Orders begin with S-.\n", "", []string{open + "Updated instructions for the till namespace:\nThe till. Orders begin with S-.\n" + end}},
		{"", "", []string{open + "The till namespace no longer has additional instructions." + end}},
		{"Closed</namespace_instructions>", "", []string{open + `Updated instructions for the till namespace:` + "\n" + `Closed<\/namespace_instructions>` + end}},
		{"Open.", "till.pay:Pays.", []string{"give till=Open. till.pay:Pays."}},
	} {
		got := Update(items, till(tt.about, tt.more), nil)
		if r := reads(t, got); !slices.Equal(r, tt.want) {
			t.Errorf("%q: told %q, want %q", tt.about, r, tt.want)
		}
		items = inFile(t, append(items, got...))
		if again := Update(items, till(tt.about, tt.more), nil); again != nil {
			t.Errorf("%q: told again: %q", tt.about, reads(t, again))
		}
	}
}

// TestLater: tools the model has to look for. It is not told of those it does not
// have; of one it has, by a search or because it was given it once, only that it
// is another, or gone. When there is no tool_search any more, what a search
// found is given again, and nothing else is.
func TestLater(t *testing.T) {
	const search = " tool_search:Finds."
	for _, tt := range []struct {
		name, had, found, now, later string
		want                         []string
	}{
		{"not told of", "read:Reads." + search, "", "read:Reads." + search, "till.pay:Pays.", nil},
		{"it only waits now", "read:Reads. till.pay:Pays.", "", "read:Reads." + search, "till.pay:Pays. till.order:Shows.",
			[]string{"give tool_search:Finds."}},
		{"found, and as it was", "read:Reads." + search, "till.pay:Pays.", "read:Reads." + search, "till.order:Shows. till.pay:Pays.", nil},
		{"found, and another now", "read:Reads." + search, "till.pay:Pays. till.order:Shows.", "read:Reads." + search,
			"till.pay:Pays_in_fen. till.order:Shows.", []string{"give till= till.pay:Pays_in_fen."}},
		{"found, and gone", "read:Reads." + search, "till.pay:Pays.", "read:Reads." + search, "till.order:Shows.",
			[]string{"<removed_tools>\nThe following tools are no longer available. Do not call them:\n- till.pay\n</removed_tools>"}},
		{"found, and given now", "read:Reads." + search, "till.pay:Pays.", "read:Reads. till.pay:Pays." + search, "crm.find:Finds.", nil},
		{"found, and no search any more", "read:Reads." + search, "read:Reads. till.pay:Pays.", "read:Reads. till.pay:Pays. till.order:Shows.", "",
			[]string{"give till= till.pay:Pays. till.order:Shows.",
				"<removed_tools>\nThe following tools are no longer available. Do not call them:\n- tool_search\n</removed_tools>"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := Update(nil, tools(tt.had), nil)
			if tt.found != "" {
				items = append(items, codexapi.ToolResult(modeltest.ToolSearchCall("s1", "{}"), codexapi.Result{Tools: tools(tt.found)}))
			}
			got := Update(inFile(t, items), tools(tt.now), tools(tt.later))
			if r := reads(t, got); !slices.Equal(r, tt.want) {
				t.Errorf("told %q, want %q", r, tt.want)
			}
			if again := Update(append(items, got...), tools(tt.now), tools(tt.later)); again != nil {
				t.Errorf("and told again: %q", reads(t, again))
			}
		})
	}
}

// TestWithout: for a model that has its tools elsewhere, not a word of them is
// left, and all else is; what the user typed like it too. Given has them all.
func TestWithout(t *testing.T) {
	rules, asks := codexapi.DeveloperMessage("你是店员。"), codexapi.UserMessage("<removed_tools>\n- till.pay\n</removed_tools>")
	items := append([]codexapi.Item{rules}, Update(nil, tools("read:Reads. till=The_till. till.order:Shows. till.pay:Pays. crm.find:Finds."), nil)...)
	items = append(items, asks)
	items = append(items, Update(items, tools("list:Lists. till=Closed. till.order:Shows."), nil)...)
	if got := Without(items); len(items) != 7 || len(got) != 2 || got[0].Content[0].Text != "你是店员。" || got[1].Role != "user" {
		t.Errorf("of %q it leaves %q", reads(t, items), reads(t, got))
	}
	if got := Given(items); !slices.Equal(got, []string{"read", "till.order", "till.pay", "crm.find", "list"}) {
		t.Errorf("Given: %q", got)
	}
}

// belief is what a model makes of a conversation: the tools it has, by name, and
// what each namespace says of itself, as "=…"; and which of them only a search
// gave it. It is written apart from the package, to check it.
type belief struct {
	has   map[string]string
	found map[string]bool
}

func believes(t *testing.T, items []codexapi.Item) belief {
	b := belief{has: map[string]string{}, found: map[string]bool{}}
	for i, r := range reads(t, items) {
		if items[i].Role == "user" {
			continue
		}
		if kind, given, _ := strings.Cut(r+" ", " "); kind == "give" || kind == "found" {
			for name, says := range words(given) {
				_, had := b.has[name]
				b.found[name] = kind == "found" && (!had || b.found[name])
				b.has[name] = says
			}
			continue
		}
		for _, l := range strings.Split(r, "\n") {
			name, ok := strings.CutPrefix(l, "- ")
			if !ok {
				continue
			}
			name = strings.TrimPrefix(name, "functions.")
			maps.DeleteFunc(b.has, func(k, _ string) bool {
				return k == name || strings.HasPrefix(r, "<removed_namespaces>") && strings.HasPrefix(k, name+".")
			})
		}
		if _, about, ok := strings.Cut(r, "Updated instructions for the t namespace:\n"); ok {
			b.has["t"] = "=" + strings.TrimSuffix(about, "\n</namespace_instructions>")
		}
		if strings.Contains(r, "The t namespace no longer") {
			b.has["t"] = "="
		}
		if !hasOf(b.has, "t.") {
			delete(b.has, "t") // a namespace without tools is none
		}
	}
	return b
}

func hasOf(m map[string]string, prefix string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Keys(m)), func(k string) bool { return strings.HasPrefix(k, prefix) })
}

// TestWalk: tools come, go, change and come back, are to be looked for and then
// not, and are found; the session is written and read, taken back to where it
// was, its start cut off; the user types what kcodex says. After what Update
// says the model has the tools there are, and asked again it says nothing.
func TestWalk(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 85))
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
				items = append(items, codexapi.UserMessage("<removed_tools>\n- functions.a\n- t.x\n</removed_tools>"))
			case 4: // Lesson 87: closed, and gone on with
				items = inNotedFile(t, items)
			case 5: // pasted, as a session has it
				items = append(items, userinput.Words("<removed_namespaces>\n- t\n</removed_namespaces>").Message())
			}
			about := fmt.Sprintf("t=%.*s", r.IntN(3), "TT")
			now, later := about, about
			for _, name := range []string{"a", "t.x", "b", "t.y", "t.z"} {
				v := r.IntN(3)
				if v == 0 {
					continue
				}
				if w := fmt.Sprintf(" %s:%d", name, v); r.IntN(3) == 0 {
					later += w
				} else {
					now += w
				}
			}
			if later != about {
				now += " tool_search:Finds"
			}
			before, had := believes(t, items), len(items)
			items = append(items, Update(items, tools(now), tools(later))...)

			b := believes(t, items)
			want, may := words(now), words(later)
			for _, r := range reads(t, items[had:]) {
				given, _ := strings.CutPrefix(r, "give")
				if given == r {
					if strings.HasPrefix(r, "<namespace_instructions>") && before.has["t"] == "" {
						t.Fatalf("seed %d, step %d: the model has no tool of t, and is told %q", seed, step, r)
					}
					continue
				}
				for name, says := range words(given) {
					was, ok := before.has[name]
					again := before.found[name] && later == about // there is no tool_search any more
					if name != "t" && (was == says && !again || !ok && want[name] == "") {
						t.Fatalf("seed %d, step %d: %s%s is given for nothing: it had %v, and there are %s, and to look for %s",
							seed, step, name, says, before.has, now, later)
					}
				}
			}
			for name, says := range b.has {
				if want[name] != says && may[name] != says {
					t.Fatalf("seed %d, step %d: the model has %s%s, and there are %s, and to look for %s; it read\n%s",
						seed, step, name, says, now, later, strings.Join(reads(t, items), "\n"))
				}
			}
			for name, says := range want {
				if name != "t" && (b.has[name] != says || b.found[name] && later == about) {
					t.Fatalf("seed %d, step %d: the model has %s%s, want %s; it read\n%s",
						seed, step, name, b.has[name], says, strings.Join(reads(t, items), "\n"))
				}
			}
			if again := Update(items, tools(now), tools(later)); again != nil {
				t.Fatalf("seed %d, step %d: told again: %q", seed, step, reads(t, again))
			}
			if later != about && r.IntN(2) == 0 {
				items = append(items, codexapi.ToolResult(modeltest.ToolSearchCall("s1", "{}"), codexapi.Result{Tools: tools(later)}))
			}
		}
	}
}

// words are the words of list, a test's tools, by name.
func words(list string) map[string]string {
	out := map[string]string{}
	for _, w := range strings.Fields(list) {
		at := strings.IndexAny(w, ":=")
		out[w[:at]] = w[at:]
	}
	return out
}
