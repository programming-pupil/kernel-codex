package dialect_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	. "github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

func in(space string, it codexapi.Item) codexapi.Item {
	it.Namespace = space
	return it
}

// lines are items for a person: one line for each, what the server is sent of it.
func lines(items []codexapi.Item) []string {
	var out []string
	for _, it := range items {
		var text []string
		for _, p := range it.Content {
			text = append(text, p.Text+p.ImageURL)
		}
		line := strings.Join([]string{it.Type, it.Role, it.CallID, codexapi.QualifiedName(it.Namespace, it.Name), it.CallInput(), it.Output, strings.Join(text, "|")}, " ")
		out = append(out, strings.TrimSpace(regexp.MustCompile(` +`).ReplaceAllString(line, " ")))
	}
	return out
}

func write(t *testing.T, not Set, r Request) (Request, Names, Tally) {
	t.Helper()
	before, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	out, back, tally := not.Write(r)
	if after, _ := json.Marshal(r); string(after) != string(before) {
		t.Errorf("Write changed what it was given:\n%s\nwas\n%s", after, before)
	}
	again, _, _ := not.Write(out)
	if a, b := asJSON(t, again), asJSON(t, out); a != b {
		t.Errorf("written once more it is another:\n%s\nwas\n%s", a, b)
	}
	return out, back, tally
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func check(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("sent\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

var (
	refund = codexapi.NamespaceTool("orders", "订单和退款", codexapi.FunctionTool("refund", "退款", nil), codexapi.FunctionTool("find", "查订单", nil))
	patch  = codexapi.CustomTool("apply_patch", "改文件", nil)
)

// TestNamespaces: a call to a tool in a namespace, and the tool, have one name in one word;
// a call in the reply is the session's own again.
func TestNamespaces(t *testing.T) {
	call := in("orders", modeltest.Call("c1", "refund", `{"id":"A1042"}`))
	r, back, tally := write(t, Namespaces, Request{Tools: []codexapi.Tool{refund, codexapi.FunctionTool("shell", "", nil)},
		Input: []codexapi.Item{codexapi.UserMessage("退"), call, codexapi.ToolOutput(call, "R-7731")}})
	check(t, lines(r.Input), []string{"message user 退", `function_call c1 orders__refund {"id":"A1042"}`, "function_call_output c1 R-7731"})
	if r.Input[1].ID != call.ID {
		t.Error("the call has lost its id")
	}
	var tools []string
	for _, tool := range r.Tools {
		tools = append(tools, tool.Type+" "+tool.Name+": "+tool.Description)
	}
	check(t, tools, []string{"function orders__refund: orders: 订单和退款\n\n退款", "function orders__find: 查订单", "function shell: "})
	if tally[Namespaces] != 1 || tally.Kinds() != Namespaces {
		t.Errorf("tally %v", tally)
	}
	reply := modeltest.Call("c2", "orders__find", "{}")
	if got := back.Back(reply); got.Namespace != "orders" || got.Name != "find" || got.ID != reply.ID {
		t.Errorf("the reply's call is %+v", got)
	}
	for _, as := range []codexapi.Item{modeltest.Call("c2", "shell", "{}"), modeltest.Call("c2", "nobody__knows", "{}"), modeltest.Message("", "好")} {
		if got := back.Back(as); !reflect.DeepEqual(got, as) {
			t.Errorf("%+v became %+v", as, got)
		}
	}
}

// TestNames: two tools never have the same name, whatever they are called and in whatever
// order they come; and a server takes each.
func TestNames(t *testing.T) {
	long := strings.Repeat("x", 100)
	tools := []codexapi.Tool{
		codexapi.FunctionTool("a__b", "", nil),
		codexapi.NamespaceTool("a", "", codexapi.FunctionTool("b", "", nil), codexapi.FunctionTool("b__c", "", nil), codexapi.FunctionTool(long+"1", "", nil), codexapi.FunctionTool(long+"2", "", nil)),
		codexapi.NamespaceTool("a__b", "", codexapi.FunctionTool("c", "", nil)),
		codexapi.NamespaceTool("mcp__box", "", codexapi.FunctionTool("open", "", nil)),
	}
	call := func(space, name string) codexapi.Item { return in(space, modeltest.Call("c", name, "{}")) }
	calls := []codexapi.Item{call("", "没有这个.工具"), call("a", "b"), call("", "a__b")}
	taken := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	var first map[string]string
	for range 20 {
		rand.Shuffle(len(tools), func(i, j int) { tools[i], tools[j] = tools[j], tools[i] })
		r, back, _ := Namespaces.Write(Request{Tools: tools, Input: calls})
		got := map[string]string{}
		for _, tool := range r.Tools {
			is := back.Back(modeltest.Call("", tool.Name, "{}"))
			got[is.QualifiedName()] = tool.Name
			if !taken.MatchString(tool.Name) {
				t.Errorf("name %q", tool.Name)
			}
		}
		if len(got) != 7 {
			t.Fatalf("7 tools have the names %q", got)
		}
		if first == nil {
			first = got
		}
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("in another order, other names:\n%v\n%v", got, first)
		}
		if !taken.MatchString(r.Input[0].Name) || r.Input[1].Name != got["a.b"] || r.Input[2].Name != "a__b" {
			t.Errorf("the calls are to %q, %q, %q", r.Input[0].Name, r.Input[1].Name, r.Input[2].Name)
		}
	}
	if first["a__b"] != "a__b" || first["mcp__box.open"] != "mcp__box__open" || !strings.HasPrefix(first["a.b"], "a__b_") {
		t.Errorf("names %q", first)
	}
	// One that had to be changed has the letters that are its own from the start: another that would
	// be called the same comes later, and what was sent stays as it is.
	odd := []codexapi.Item{call("", "a.b"), call("", "a b")}
	alone, _, _ := Namespaces.Write(Request{Input: odd[:1]})
	both, _, _ := Namespaces.Write(Request{Input: odd})
	if a, b := alone.Input[0].Name, both.Input; !strings.HasPrefix(a, "a_b_") || b[0].Name != a || b[1].Name == a {
		t.Errorf("a.b is %s, and with a second one %s and %s", a, b[0].Name, b[1].Name)
	}
}

// TestCustomTools: a call whose input is text is a function's, with the text as its one
// argument, and the reply's call is the custom tool's again.
func TestCustomTools(t *testing.T) {
	text := "*** Begin Patch\n*** Delete File: \"a\" & <b>\n*** End Patch\n"
	call := modeltest.CustomCall("c1", "apply_patch", text)
	r, back, tally := write(t, CustomTools, Request{Tools: []codexapi.Tool{patch}, Input: []codexapi.Item{call, codexapi.ToolOutput(call, "Success.")}})
	want := `{"input":"*** Begin Patch\n*** Delete File: \"a\" & <b>\n*** End Patch\n"}`
	check(t, lines(r.Input), []string{"function_call c1 apply_patch " + want, "function_call_output c1 Success."})
	if r.Input[0].ID != "" || r.Tools[0].Type != "function" || !strings.Contains(string(r.Tools[0].Parameters), `"required":["input"]`) || tally[CustomTools] != 1 {
		t.Errorf("id %q, tool %+v, tally %v", r.Input[0].ID, r.Tools[0], tally)
	}
	if r, _, _ := write(t, CustomTools, Request{Input: []codexapi.Item{in("repo", call)}}); r.Input[0].Namespace != "repo" {
		t.Errorf("a server that knows namespaces is sent %+v", r.Input[0])
	}
	for arguments, is := range map[string]string{want: text, "没有括号": "没有括号", `{"patch":"x"}`: `{"patch":"x"}`} {
		reply := modeltest.Call("c2", "apply_patch", arguments)
		got := back.Back(reply)
		if got.Type != "custom_tool_call" || got.Input != is || got.Arguments != "" || got.ID != "" || !back.Rewrites(reply) {
			t.Errorf("%s: the reply's call is %+v", arguments, got)
		}
	}
	// A model that has apply_patch as a function (Lesson 56) and calls it is left alone, though
	// the history has it as a custom tool.
	_, back, _ = CustomTools.Write(Request{Tools: []codexapi.Tool{codexapi.FunctionTool("apply_patch", "", nil)}, Input: []codexapi.Item{call, codexapi.ToolOutput(call, "")}})
	if reply := modeltest.Call("c2", "apply_patch", want); back.Rewrites(reply) {
		t.Errorf("the reply's call is %+v", back.Back(reply))
	}
}

// TestWebSearches: a search the server ran is a call with a result. So it is for any server
// if the request has no web_search tool.
func TestWebSearches(t *testing.T) {
	search := codexapi.Item{Type: "web_search_call", ID: "ws_1", Action: json.RawMessage(`{"type":"search","query":"杭州 拉萨"}`)}
	bare := codexapi.Item{Type: "web_search_call"}
	items := []codexapi.Item{codexapi.UserMessage("几天到"), search, bare, modeltest.Message("", "五天")}
	const kept = "The model service ran this search itself. What it found is not kept here: the answer that follows was written with it."
	want := []string{"message user 几天到", `function_call web_search_1 web_search {"type":"search","query":"杭州 拉萨"}`, `function_call_output web_search_1 The web was searched for "杭州 拉萨". ` + kept,
		"function_call web_search_2 web_search {}", "function_call_output web_search_2 " + kept, "message assistant 五天"}
	hosted := codexapi.HostedWebSearch(codexapi.WebSearch{})
	for _, r := range []Request{{Input: items}, {Input: items, Tools: []codexapi.Tool{refund}}} {
		got, _, tally := write(t, 0, r)
		check(t, lines(got.Input), want)
		if tally[WebSearches] != 2 {
			t.Errorf("tally %v", tally)
		}
	}
	got, _, tally := write(t, 0, Request{Input: items, Tools: []codexapi.Tool{hosted}})
	if !reflect.DeepEqual(got.Input, items) || len(tally) != 0 {
		t.Errorf("a server that searches is sent %q, tally %v", lines(got.Input), tally)
	}
	got, _, _ = write(t, WebSearches, Request{Input: items, Tools: []codexapi.Tool{hosted}})
	check(t, lines(got.Input), want)
	for action, words := range map[string]string{
		`{"type":"search","query":"a","queries":["a","b"]}`:                          `The web was searched for "a", "b". `,
		`{"type":"search","query":"c","queries":["a"]}`:                              `The web was searched for "c", "a". `,
		`{"type":"open_page","url":"https://post.example/lhasa"}`:                    "The page https://post.example/lhasa was opened. ",
		`{"type":"find_in_page","url":"https://post.example/lhasa","pattern":"5 天"}`: `The page https://post.example/lhasa was searched for "5 天". `,
		`{"type":"open_page"}`: "", `[1]`: "",
	} {
		it := codexapi.Item{Type: "web_search_call", Action: json.RawMessage(action)}
		got, _, _ := write(t, WebSearches, Request{Input: []codexapi.Item{it}})
		if len(got.Input) != 2 {
			t.Errorf("%s: sent %q", action, lines(got.Input))
			continue
		}
		if out := got.Input[1].Output; out != words+kept {
			t.Errorf("%s: %q", action, out)
		}
	}
}

// TestToolSearches: to a server without tool_search the tool is a function, a search is a call
// of it, and what it found is among the request's tools.
func TestToolSearches(t *testing.T) {
	call := modeltest.ToolSearchCall("c1", `{"query":"包裹"}`)
	track := codexapi.NamespaceTool("shipping", "快递", codexapi.FunctionTool("track", "查包裹", nil))
	found := codexapi.ToolResult(call, codexapi.Result{Tools: []codexapi.Tool{track, codexapi.NamespaceTool("orders", "", codexapi.FunctionTool("cancel", "", nil))}})
	r := Request{Tools: []codexapi.Tool{refund, codexapi.ToolSearch("找工具", json.RawMessage(`{"type":"object"}`))}, Input: []codexapi.Item{call, found}}
	names := func(r Request) (out []string) {
		for _, tool := range r.Tools {
			out = append(out, tool.Type+" "+strings.Join(tool.QualifiedNames(), " "))
			if tool.MayWait() {
				t.Errorf("%s: defer_loading", tool.Name)
			}
		}
		return out
	}
	got, back, tally := write(t, ToolSearches, r)
	check(t, lines(got.Input), []string{`function_call c1 tool_search {"query":"包裹"}`, "function_call_output c1 These are among your tools now: shipping.track, orders.cancel"})
	check(t, names(got), []string{"namespace orders.refund orders.find orders.cancel", "function tool_search", "namespace shipping.track"})
	if tally[ToolSearches] != 1 {
		t.Errorf("tally %v", tally)
	}
	if is := back.Back(modeltest.Call("c2", "tool_search", `{"query":"x"}`)); is.Type != "tool_search_call" || is.Name != "" || is.Execution != "client" || is.CallID != "c2" || is.Arguments != `{"query":"x"}` {
		t.Errorf("the reply's call is %+v", is)
	}
	got, _, _ = write(t, ToolSearches|Namespaces, r)
	check(t, lines(got.Input)[1:], []string{"function_call_output c1 These are among your tools now: shipping__track, orders__cancel"})
	check(t, names(got), []string{"function orders__refund", "function orders__find", "function tool_search", "function shipping__track", "function orders__cancel"})

	none := codexapi.ToolResult(call, codexapi.Result{Text: "aborted"})
	got, _, _ = write(t, ToolSearches, Request{Tools: r.Tools, Input: []codexapi.Item{call, none}})
	check(t, lines(got.Input)[1:], []string{"function_call_output c1 No tool was found."})

	// One that has tool_search, and no namespaces, finds them by their one name.
	got, _, _ = write(t, Namespaces, r)
	var loaded []string
	for _, tool := range got.Input[1].LoadedTools() {
		loaded = append(loaded, tool.Name)
	}
	check(t, loaded, []string{"shipping__track", "orders__cancel"})
}

// TestAsNow: what says how things are is not a thing that was done: the request says it.
func TestAsNow(t *testing.T) {
	gone := fragment.New(fragment.RemovedTools, "\n没有 track 了\n")
	list, err := codexapi.AdditionalTools([]codexapi.Tool{refund})
	if err != nil {
		t.Fatal(err)
	}
	items := []codexapi.Item{list, codexapi.UserMessage("一"), codexapi.ConfigurationUpdate("low"), codexapi.UserMessage("二"), codexapi.ConfigurationUpdate("high"), gone, codexapi.UserMessage("三")}
	r := Request{Input: items, Tools: []codexapi.Tool{refund}, Lite: true, Declared: true, Effort: "medium"}
	got, _, tally := write(t, Efforts|ToolLists, r)
	check(t, lines(got.Input), []string{"message user 一", "message user 二", "message user 三"})
	if got.Effort != "high" || got.Lite || got.Declared || tally[Efforts] != 2 || tally[ToolLists] != 2 {
		t.Errorf("effort %q, Lite %v, declared %v, tally %v", got.Effort, got.Lite, got.Declared, tally)
	}
	if got, _, _ = write(t, 0, r); !reflect.DeepEqual(got, r) {
		t.Errorf("a server that reads all is sent %+v", got)
	}
}

// TestTheirWords: the output nobody called for, what a script says by itself, and thoughts
// that anybody can read.
func TestTheirWords(t *testing.T) {
	call := modeltest.CustomCall("c1", "exec", "盘点()")
	notice := codexapi.ScriptNotice(call, 4, "盘了一半")
	lone := codexapi.ContextOutput("open_file", "a.go")
	thought := codexapi.Item{Type: "reasoning", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "先退款"}}}
	both := thought
	both.EncryptedContent = "gAAA"
	said := []codexapi.ContentPart{{Type: "summary_text", Text: "先想想。"}}
	ollamas, sealed := codexapi.Item{Type: "reasoning", ID: "rs_1", Summary: said, EncryptedContent: "先想想。"}, codexapi.Item{Type: "reasoning", ID: "rs_2", Summary: said, EncryptedContent: "gAAAAB"}
	twice := thought
	twice.EncryptedContent = "先退款"
	got, _, tally := write(t, PlainThoughts, Request{Input: []codexapi.Item{ollamas, sealed, twice}})
	if len(got.Input) != 1 || !reflect.DeepEqual(got.Input[0], sealed) || tally[PlainThoughts] != 2 {
		t.Errorf("of three thoughts, one of them sealed, went %+v, tally %v", got.Input, tally)
	}
	items := []codexapi.Item{codexapi.DeveloperMessage("简短"), lone, thought, call, codexapi.ToolOutput(call, "Script running"), notice, both, codexapi.ScriptNotice(call, 4, "盘完了")}
	got, _, tally = write(t, LoneOutputs|SecondOutputs|PlainThoughts|DeveloperRole, Request{Input: items})
	check(t, lines(got.Input), []string{"message system 简短", "message user <external_open_file>a.go</external_open_file>",
		"custom_tool_call c1 exec 盘点()", "custom_tool_call_output c1 Script running",
		`function_call notice_1 wait {"cell_id":"4"}`, "function_call_output notice_1 " + notice.Output, "reasoning",
		`function_call notice_2 wait {"cell_id":"4"}`, "function_call_output notice_2 " + codexapi.ScriptNotice(call, 4, "盘完了").Output})
	if tally[LoneOutputs] != 1 || tally[SecondOutputs] != 2 || tally[PlainThoughts] != 2 || len(tally) != 3 {
		t.Errorf("tally %v", tally)
	}
	if got.Input[6].EncryptedContent != "gAAA" || got.Input[6].Content != nil {
		t.Errorf("the sealed thought went as %+v", got.Input[6])
	}
	// A server may take the output, and no namespace: that of this one is not a tool's.
	if got, _, _ := write(t, Namespaces, Request{Input: []codexapi.Item{lone}}); got.Input[0].Namespace != "" || got.Input[0].Name != "open_file" || got.Input[0].Output != "a.go" {
		t.Errorf("without namespaces: %+v", got.Input[0])
	}
	pic := codexapi.ContextOutput("shot", "")
	pic.OutputParts = []codexapi.ContentPart{codexapi.TextPart("看"), codexapi.ImagePart("data:x")}
	got, _, _ = write(t, LoneOutputs, Request{Input: []codexapi.Item{pic}})
	if n := len(got.Input[0].Content); n != 2 || got.Input[0].Content[1].ImageURL != "data:x" {
		t.Errorf("the picture went as %+v", got.Input[0])
	}
}

// TestCallIDs: a call_id that the server does not take is another, for the call and its result.
func TestCallIDs(t *testing.T) {
	long, odd, under := strings.Repeat("a", 65), strings.Repeat("functions.orders__refund:", 3)+"0", "abc_12345"
	for not, want := range map[Set]string{LongCallIDs: `^call_[0-9a-f]{24}$`, CallIDsOver9: `^[0-9A-Za-z]{9}$`} {
		seen := map[string]bool{}
		for _, id := range []string{long, long + "b", odd} {
			call := modeltest.Call(id, "refund", "{}")
			got, _, tally := write(t, not, Request{Input: []codexapi.Item{call, codexapi.ToolOutput(call, "")}})
			a, b := got.Input[0].CallID, got.Input[1].CallID
			if a != b || !regexp.MustCompile(want).MatchString(a) || seen[a] || tally[not] != 1 {
				t.Errorf("%v: %s became %s and %s, tally %v", not, id, a, b, tally)
			}
			seen[a] = true
		}
	}
	_, _, tally := write(t, LongCallIDs|CallIDsOver9, Request{Input: []codexapi.Item{modeltest.Call(long, "f", "{}")}})
	if s := tally.String(); s != "1 call_id" {
		t.Errorf("to a server with both rules: %q", s)
	}
	got, _, _ := write(t, CallIDsOver9, Request{Input: []codexapi.Item{modeltest.Call(under, "f", "{}")}})
	if id := got.Input[0].CallID; !regexp.MustCompile(`^[0-9A-Za-z]{9}$`).MatchString(id) {
		t.Errorf("%s became %s", under, id)
	}
	for id, not := range map[string]Set{long: 0, "call_1": LongCallIDs, "functions.orders__refund:0": LongCallIDs, "abcDEF123": CallIDsOver9} {
		got, _, tally := write(t, not, Request{Input: []codexapi.Item{modeltest.Call(id, "f", "{}")}})
		if got.Input[0].CallID != id || len(tally) != 0 {
			t.Errorf("%v: %s became %s", not, id, got.Input[0].CallID)
		}
	}
}

// TestTogether: the results stand right behind the calls of their reply.
func TestTogether(t *testing.T) {
	a, b := modeltest.Call("a", "f", ""), modeltest.Call("b", "f", "")
	out := func(it codexapi.Item) codexapi.Item { return codexapi.ToolOutput(it, "") }
	search := codexapi.Item{Type: "web_search_call"}
	for name, tt := range map[string]struct {
		in   []codexapi.Item
		want string
	}{
		"as it is":               {[]codexapi.Item{a, b, out(a), out(b), codexapi.UserMessage("好")}, "call:a call:b out:a out:b user"},
		"one after the other":    {[]codexapi.Item{a, out(a), b, out(b)}, "call:a out:a call:b out:b"},
		"words between calls":    {[]codexapi.Item{a, modeltest.Message("", "再"), b, out(b), out(a)}, "assistant call:a call:b out:b out:a"},
		"the user between":       {[]codexapi.Item{a, codexapi.UserMessage("等等"), out(a), codexapi.UserMessage("好")}, "call:a out:a user user"},
		"a search between calls": {[]codexapi.Item{a, search, b, out(a), out(b)}, "call:a call:web_search_1 call:b out:web_search_1 out:a out:b"},
		"a call without result":  {[]codexapi.Item{a, codexapi.UserMessage("好")}, "call:a user"},
	} {
		got, _, _ := write(t, Apart, Request{Input: tt.in})
		var s []string
		for _, it := range got.Input {
			switch {
			case it.IsToolCall():
				s = append(s, "call:"+it.CallID)
			case it.IsToolOutput():
				s = append(s, "out:"+it.CallID)
			default:
				s = append(s, it.Role)
			}
		}
		if got := strings.Join(s, " "); got != tt.want {
			t.Errorf("%s: %s, want %s", name, got, tt.want)
		}
	}
}

// TestNamed: the names a config has the kinds by.
func TestNamed(t *testing.T) {
	all := Set(0)
	for k := Set(1); k.String() != ""; k <<= 1 {
		all |= k
		if s, ok := Named([]string{k.String()}); !ok || s != k {
			t.Errorf("%s is %v", k, s)
		}
	}
	if len(all.Kinds()) != 13 || !all.Has(ChatCompletions) || ChatCompletions.Has(PlainThoughts) {
		t.Errorf("the kinds are %v", all)
	}
	if s, ok := Named(nil); s != 0 || !ok {
		t.Error("no names are a server that reads all")
	}
	if got := (Tally{CustomTools: 2, WebSearches: 1, Efforts: 0}).String(); got != "2 calls of custom tools, 1 web search" {
		t.Error(got)
	}
	for _, k := range all.Kinds() {
		if s := (Tally{k: 1}).String(); s == "" {
			t.Errorf("no words for %s", k)
		}
	}
	if _, ok := Named([]string{"namespaces", "emails"}); ok {
		t.Error("emails are no kind")
	}
	if got := fmt.Sprint(Namespaces | Efforts); got != "namespaces, effort_updates" {
		t.Error(got)
	}
}
