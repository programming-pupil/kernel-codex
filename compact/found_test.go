package compact

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 100: what stays as it is.

// finds is a search, id, that gives the tools, by their qualified names.
func finds(id string, tools ...string) []codexapi.Item {
	c := codexapi.Item{Type: "tool_search_call", ID: "tsc_" + id, CallID: id, Arguments: `{"query":"q"}`, Execution: "client"}
	var ts []codexapi.Tool
	for _, name := range tools {
		fn := codexapi.FunctionTool(name, "Does "+name+".", json.RawMessage(`{"type":"object","properties":{}}`))
		if space, in, ok := strings.Cut(name, "."); ok {
			fn.Name = in
			if i := slices.IndexFunc(ts, func(t codexapi.Tool) bool { return t.Name == space }); i >= 0 {
				ts[i].Tools = append(ts[i].Tools, fn)
				continue
			}
			fn = codexapi.NamespaceTool(space, "All of "+space+".", fn)
		}
		ts = append(ts, fn)
	}
	return []codexapi.Item{c, codexapi.ToolOutput(c, "").WithLoadedTools(ts)}
}

// uses is a call of the tool, and what came back.
func uses(id, tool string) []codexapi.Item {
	c := codexapi.Item{Type: "function_call", ID: "fc_" + id, CallID: id, Name: tool, Arguments: "{}"}
	if space, in, ok := strings.Cut(tool, "."); ok {
		c.Namespace, c.Name = space, in
	}
	return []codexapi.Item{c, codexapi.ToolOutput(c, "ok")}
}

// looks is items as the test compares them.
func looks(items []codexapi.Item) (out []string) {
	for _, it := range items {
		s := it.Type
		switch {
		case len(it.LoadedTools()) > 0:
			s = it.CallID + " gave " + strings.Join(loaded(it), " ")
		case it.IsToolCall():
			s = it.CallID + " calls " + it.QualifiedName()
		case it.IsToolOutput():
			s = it.CallID + " returned"
		case it.IsContextOutput():
			s = it.Name + ": " + it.Output
		case fragment.Last([]codexapi.Item{it}, fragment.ConversationSummary) == 0:
			s = "summary"
		case it.Type == "message":
			s = it.Role + ": " + it.Content[0].Text
		}
		out = append(out, s)
	}
	return out
}

func TestReplaceFoundTools(t *testing.T) {
	many := []codexapi.Item{}
	var names, last []string
	for i := range MostTools + 3 {
		names = append(names, fmt.Sprintf("shop.t%d", i))
	}
	many = append(many, finds("s1", names...)...)
	for i, name := range names {
		many = append(many, uses(fmt.Sprint("c", i), name)...)
	}
	many = append(many, uses("again", "shop.t0")...) // the oldest is one of the last then
	last = append([]string{"shop.t0"}, names[4:]...)

	for _, tt := range []struct {
		name  string
		items []codexapi.Item
		want  []string // what is before the summary
	}{
		{"none was looked for", slices.Concat([]codexapi.Item{says("一")}, uses("c1", "note")), []string{"user: 一"}},
		{"looked for, and none called", slices.Concat([]codexapi.Item{says("一")}, finds("s1", "shop.get", "shop.pay")), []string{"user: 一"}},
		{"one of three called",
			slices.Concat([]codexapi.Item{says("一")}, finds("s1", "shop.get", "shop.pay", "print"), uses("c1", "shop.pay"), []codexapi.Item{says("二")}),
			[]string{"user: 一", "s1 calls tool_search", "s1 gave shop.pay", "user: 二"}},
		{"in no namespace", slices.Concat(finds("s1", "shop.get", "print"), uses("c1", "print")), []string{"s1 calls tool_search", "s1 gave print"}},
		{"of the same name elsewhere", slices.Concat(finds("s1", "shop.get", "bank.get"), uses("c1", "bank.get")), []string{"s1 calls tool_search", "s1 gave bank.get"}},
		{"found twice: as it was last", slices.Concat(finds("s1", "shop.get", "shop.pay"), uses("c1", "shop.get"), uses("c2", "shop.pay"), finds("s2", "shop.get", "shop.all")),
			[]string{"s1 calls tool_search", "s1 gave shop.pay", "s2 calls tool_search", "s2 gave shop.get"}},
		{"two at once", func() []codexapi.Item {
			a, b := finds("s1", "shop.get"), finds("s2", "shop.pay")
			return slices.Concat([]codexapi.Item{a[0], b[0], a[1], b[1]}, uses("c1", "shop.get"), uses("c2", "shop.pay"))
		}(), []string{"s1 calls tool_search", "s1 gave shop.get", "s2 calls tool_search", "s2 gave shop.pay"}},
		{"too many", many, []string{"s1 calls tool_search", "s1 gave " + strings.Join(last, " ")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := looks(tt.items)
			got := Replace(tt.items, "", "s", UserTokens, 0)
			if g := looks(got.Items); !slices.Equal(g, append(tt.want, "summary")) {
				t.Errorf("got\n%q\nwant\n%q", g, append(tt.want, "summary"))
			}
			for _, it := range got.Items {
				if it.ID != "" {
					t.Errorf("%s has the id %s", it.CallID, it.ID)
				}
			}
			if !slices.Equal(looks(tt.items), before) {
				t.Error("it changed what it was given")
			}
			// Once more, with nothing called since: it is all there.
			if g := looks(Replace(slices.Concat(got.Items, []codexapi.Item{says("三")}), "", "s", UserTokens, 0).Items); !slices.Equal(g, append(tt.want, "user: 三", "summary")) {
				t.Errorf("the second time\n%q\nwant\n%q", g, append(tt.want, "user: 三", "summary"))
			}
		})
	}
}

// TestReplaceFoundToolsAgain: what is called after a summary counts for more than what was
// called before it, and what was found twice is there once.
func TestReplaceFoundToolsAgain(t *testing.T) {
	var old []string
	for i := range MostTools {
		old = append(old, fmt.Sprintf("shop.old%d", i))
	}
	items := finds("s1", old...)
	for i, name := range old {
		items = append(items, uses(fmt.Sprint("c", i), name)...)
	}
	items = Replace(items, "", "s", UserTokens, 0).Items
	items = slices.Concat(items, uses("d1", "shop.old3"), finds("s2", "shop.new", "shop.old5"), uses("d2", "shop.new"))
	got := looks(Replace(items, "", "s", UserTokens, 0).Items)
	want := []string{"s1 calls tool_search", "s1 gave shop.old0 shop.old1 shop.old2 shop.old3 shop.old4 shop.old6",
		"s2 calls tool_search", "s2 gave shop.new shop.old5", "summary"}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// TestReplaceFoundRoom: it takes no more than half of the room, the last search first, and
// the user's words have the rest.
func TestReplaceFoundRoom(t *testing.T) {
	a, b := finds("s1", "shop.get"), finds("s2", "shop.pay")
	items := slices.Concat([]codexapi.Item{says(strings.Repeat("鱼", 3000))}, a, uses("c1", "shop.get"), b, uses("c2", "shop.pay"), []codexapi.Item{says("二")})
	one := tokencount.Items(b)
	for _, tt := range []struct {
		room  int64
		found []string
	}{{2*one - 1, nil}, {2 * one, []string{"s2"}}, {2 * tokencount.Items(slices.Concat(a, b)), []string{"s1", "s2"}}} {
		short := Replace(items, "", "s", tt.room, 0)
		var found []string
		for _, it := range short.Items {
			if len(it.LoadedTools()) > 0 {
				found = append(found, it.CallID)
			}
		}
		if !slices.Equal(found, tt.found) {
			t.Errorf("room for %d: %q, want %q", tt.room, found, tt.found)
		}
		if n := tokencount.Items(short.Items[:len(short.Items)-1]); n > tt.room {
			t.Errorf("room for %d, and it takes %d", tt.room, n)
		}
		if g := looks(short.Items); g[len(g)-2] != "user: 二" {
			t.Errorf("room for %d: the user's last words are gone: %q", tt.room, g)
		}
	}
}

// TestReplaceBrought: what a program brought and holds still stays, where it was said
// last; and so the next time.
func TestReplaceBrought(t *testing.T) {
	open := func(text string) codexapi.Item { return fragment.HostContext("open_file", text, false) }
	rule := fragment.HostContext("tone", "短一点", true)
	ticket := codexapi.ContextOutput("ticket", "打不开")
	items := []codexapi.Item{open("a.go"), says("一"), rule, ticket, model("", "好"), open("b.go"), says("二"), fragment.HostContextGone("ticket"),
		says("三"), codexapi.ContextOutput(fragment.StartedEarlier, "session 1000: serve"), codexapi.ContextOutput(fragment.ScriptSays, "好了"), says("四")}
	want := []string{"user: 一", "developer: <tone>短一点</tone>", "user: <external_open_file>b.go</external_open_file>", "user: 二", "user: 三", "user: 四", "summary"}
	short := Replace(items, "", "s", UserTokens, 0)
	if got := looks(short.Items); !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if short.Said != 4 {
		t.Errorf("%d messages of the user's", short.Said)
	}
	if got := looks(Replace(append(short.Items, codexapi.ContextOutput("ticket", "又打不开")), "", "s", UserTokens, 0).Items); !slices.Equal(got, slices.Insert(slices.Clone(want), 6, "ticket: 又打不开")) {
		t.Errorf("the second time %q", got)
	}
	// It goes before the tools, and the last first, where there is no room for all.
	items = slices.Concat([]codexapi.Item{rule, open("b.go")}, finds("s1", "shop.get"), uses("c1", "shop.get"))
	for room, want := range map[int64][]string{
		0:                                 {"summary"},
		2 * tokencount.Item(open("b.go")): {"user: <external_open_file>b.go</external_open_file>", "summary"},
		2 * tokencount.Items([]codexapi.Item{rule, open("b.go")}): {"developer: <tone>短一点</tone>", "user: <external_open_file>b.go</external_open_file>", "summary"},
	} {
		if got := looks(Replace(items, "", "s", room, 0).Items); !slices.Equal(got, want) {
			t.Errorf("room for %d: %q, want %q", room, got, want)
		}
	}
}

func pictured(text string) codexapi.Result {
	return codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart(text), {Type: "input_image", ImageURL: "data:image/png;base64," + strings.Repeat("A", 4000)}}}
}

// TestReplaceUnseen: a picture that came after the model's last word stays, with the call
// that asked for it; one the model has said something after does not, nor does an output
// without a picture.
func TestReplaceUnseen(t *testing.T) {
	looksAt := func(id string) codexapi.Item {
		return codexapi.Item{Type: "function_call", ID: "fc_" + id, CallID: id, Name: "view_image", Arguments: `{"path":"a.png"}`}
	}
	a, b, c := looksAt("a"), looksAt("b"), looksAt("c")
	items := []codexapi.Item{says("一"), a, codexapi.ToolResult(a, pictured("a")), {Type: "reasoning", ID: "rs_1"}, b, call("ls"), c,
		codexapi.ToolResult(b, pictured("b")), codexapi.ToolOutput(call("ls"), "a.png"), codexapi.ToolResult(c, pictured("c"))}
	short := Replace(items, "", "s", UserTokens, 0)
	want := []string{"user: 一", "b calls view_image", "b returned", "c calls view_image", "c returned", "summary"}
	if got := looks(short.Items); !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if !short.Items[2].Result().HasImage() || short.Items[1].ID != "" {
		t.Errorf("it is there as %+v, %+v", short.Items[1], short.Items[2])
	}
	one := tokencount.Item(b) + tokencount.Item(items[7])
	if got := looks(Replace(items, "", "s", 2*one, 0).Items); !slices.Equal(got, []string{"user: 一", "c calls view_image", "c returned", "summary"}) {
		t.Errorf("room for one: %q", got)
	}
	for _, last := range []codexapi.Item{model("", "这是一个杯子。"), {Type: "reasoning", ID: "rs_2"}, call("ls")} {
		if got := looks(Replace(append(slices.Clip(items), last), "", "s", UserTokens, 0).Items); !slices.Equal(got, []string{"user: 一", "summary"}) {
			t.Errorf("after %s: %q", last.Type, got)
		}
	}
}

// TestReplacePictureNoFile: the user is asked for a picture that is in no file; that is
// said once, however often the conversation is made short, and not of one that has a file.
func TestReplacePictureNoFile(t *testing.T) {
	it := userinput.Input{userinput.Text("这两张哪张对？"), {Path: "/work/a.png", Image: []byte("a")}, userinput.Image([]byte("b"))}.Message()
	items := []codexapi.Item{it, model("", "第二张。")}
	for n := range 3 {
		items = append(Replace(items, "", "s", UserTokens, 0).Items, model("", "好。"))
		var got []string
		for _, p := range items[0].Content {
			if strings.HasPrefix(p.Text, noPicture) {
				got = append(got, p.Text)
			}
		}
		if want := []string{noPicture, noPicture + noFile}; !slices.Equal(got, want) {
			t.Errorf("time %d: %q, want %q", n+1, got, want)
		}
		if len(items[0].Notes) != len(items[0].Content) {
			t.Errorf("time %d: %d parts, %d notes", n+1, len(items[0].Content), len(items[0].Notes))
		}
	}
}
