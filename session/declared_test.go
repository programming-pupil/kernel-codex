package session

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 85: the tools are told of in the conversation.

// declaring is tillConfig for a session that tells of its tools in the
// conversation, on the models that take it: those of GPT-6.
func declaring(m *modeltest.Model, ts HostTools) Config {
	cfg := tillConfig(m, ts)
	cfg.IncrementalTools = true
	cfg.Lookup = func(slug string) models.Info {
		return models.Info{Slug: slug, UseResponsesLite: strings.HasPrefix(slug, "gpt-6")}
	}
	return cfg
}

// ownTool is a tool of the session's own.
func ownTool(name, about string) tools.Tool {
	return tools.New(codexapi.Tool{Type: "function", Name: name, Description: about, Parameters: []byte(`{"type":"object","properties":{}}`)},
		func(context.Context, struct{}) (string, error) { return "read", nil })
}

// story is what p's input says, item by item: "give till.refund:Pays" for one
// that gives the model tools.
func story(p model.Prompt) []string {
	var out []string
	for _, it := range p.Input {
		switch {
		case it.Type == "additional_tools":
			var ts []codexapi.Tool
			if err := json.Unmarshal(it.Tools, &ts); err != nil {
				out = append(out, err.Error())
				continue
			}
			out = append(out, strings.TrimSpace("give "+strings.ReplaceAll(told(ts), "functions.", "")))
		case len(it.Content) > 0:
			out = append(out, it.Role+" "+strings.ReplaceAll(it.Content[0].Text, "\n", " "))
		case it.IsToolOutput():
			out = append(out, "result "+it.Output)
		default:
			out = append(out, it.Type+" "+it.QualifiedName())
		}
	}
	return out
}

// lastStory is that of the last request, and fails the test if one of the
// requests does not begin with all that the one before it was.
func lastStory(t *testing.T, m *modeltest.Model) []string {
	t.Helper()
	ps := m.Prompts()
	for i := 1; i < len(ps); i++ {
		if a, b := ps[i-1].Input, ps[i].Input; len(a) > len(b) || !reflect.DeepEqual(a, b[:len(a)]) {
			t.Errorf("request %d does not begin with request %d:\n%q\n%q", i+1, i, story(ps[i-1]), story(ps[i]))
		}
	}
	return story(ps[len(ps)-1])
}

func wantStory(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("the request says\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestDeclared: all the tools there are, once, before the user's first words;
// then what is new, where it came. No request says anything else than the one
// before it, up to its end.
func TestDeclared(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"))
	s := Start(t.Context(), declaring(m, hostTools(t, atTill("order:Shows"), ownTool("read", "Reads"))))
	turn(t, s, "早")
	turn(t, s, "在吗")
	replace(t, s, hostTools(t, atTill("order:Shows", "refund:Pays"), ownTool("read", "Reads")))
	turn(t, s, "退 35 元")
	replace(t, s, hostTools(t, atTill("refund:Pays in fen", "order:Shows"), ownTool("read", "Reads")))
	turn(t, s, "再退 10 元")
	wantStory(t, lastStory(t, m), []string{
		"developer 回答只用一句话。", "give read:Reads till.order:Shows", "user 早", "assistant 一。",
		"user 在吗", "assistant 二。",
		"give till.refund:Pays", "user 退 35 元", "assistant 三。",
		"give till.refund:Pays in fen", "user 再退 10 元",
	})
	for i, p := range m.Prompts() {
		if !p.Declared || len(p.Tools) != 2 {
			t.Errorf("request %d: Declared %v, %d tools: want all there are, and that the input tells of them", i+1, p.Declared, len(p.Tools))
		}
	}
}

// TestDeclaredMidTurn: the tools are replaced while one of them runs. The next
// request of the turn says so, after what it returned.
func TestDeclaredMidTurn(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(tillCall("c1", "order")), modeltest.Answer("好了。"))
	s := Start(t.Context(), declaring(m, hostTools(t, atTill("order:Shows"))))
	begin(t, s, "退 35 元")
	id, _ := hostCall(t, s)
	replace(t, s, hostTools(t, atTill("order:Shows", "refund:Pays")))
	respond(t, s, hostSays(id, "c1", "128 元"))
	complete(t, s, id)
	wantStory(t, lastStory(t, m), []string{"developer 回答只用一句话。", "give till.order:Shows", "user 退 35 元",
		"function_call till.order", "result 128 元", "give till.refund:Pays"})
}

// TestDeclaredGone: a tool is taken away, and another comes in its place; then
// the whole till goes. The model is told, and reads the same again if it calls
// one of them all the same.
func TestDeclaredGone(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Calls(tillCall("c1", "refund")), modeltest.Answer("二。"), modeltest.Answer("三。"))
	s := Start(t.Context(), declaring(m, hostTools(t, atTill("order:Shows", "refund:Pays"))))
	turn(t, s, "早")
	replace(t, s, hostTools(t, atTill("order:Shows", "ask:Asks")))
	turn(t, s, "退 35 元")
	replace(t, s, hostTools(t, nil))
	turn(t, s, "算了")
	const gone = "developer <removed_tools> The following tools are no longer available. Do not call them: - till.refund </removed_tools>"
	const closed = "developer <removed_namespaces> The following namespaces are no longer available. Do not call tools in them unless those tools are declared in a later update: - till </removed_namespaces>"
	wantStory(t, lastStory(t, m), []string{"developer 回答只用一句话。", "give till.order:Shows till.refund:Pays", "user 早", "assistant 一。",
		"give till.ask:Asks", gone, "user 退 35 元", "function_call till.refund", "result " + refundGone, "assistant 二。",
		closed, "user 算了"})
}

// declaringSome is declaring for tools the model has to look for, from more than
// from bytes on.
func declaringSome(m *modeltest.Model, ts HostTools, from int) Config {
	cfg := declaring(m, ts)
	cfg.ToolSearchFrom, cfg.TellSources = from, true
	look := cfg.Lookup
	cfg.Lookup = func(slug string) models.Info {
		info := look(slug)
		info.SupportsSearchTool = true
		return info
	}
	return cfg
}

// shortened is a story without where the tools to look for come from, and with no
// more than the head of a list of what is gone.
func shortened(story []string) []string {
	story = slices.DeleteFunc(story, func(s string) bool { return strings.HasPrefix(s, "developer <tools>") })
	for i, s := range story {
		story[i] = strings.Replace(s, "The following tools are no longer available. Do not call them: ", "", 1)
	}
	return story
}

// TestDeclaredSearched: a search found two tools. The host takes one away,
// changes the other, and brings a third. What the search found stays as it was
// sent; the model is told of the two, and may look for the third.
func TestDeclaredSearched(t *testing.T) {
	search := tools.ToolSearch()
	m := modeltest.New(t, searchCall("s1", "refund list"), modeltest.Answer("一。"), modeltest.Answer("二。"))
	s := Start(t.Context(), declaringSome(m, hostTools(t, atTill("+refund:refund pays", "+list:list lists"), search), 1))
	turn(t, s, "能退款吗")
	replace(t, s, hostTools(t, atTill("+list:list lists in fen", "+ask:ask asks"), search))
	turn(t, s, "退 35 元")
	got := shortened(lastStory(t, m))
	if len(got) < 5 || !strings.HasPrefix(got[4], "result ") {
		t.Fatalf("the request says %q", got)
	}
	got[4] = "result"
	wantStory(t, got, []string{"developer 回答只用一句话。", "give tool_search", "user 能退款吗", "tool_search_call tool_search", "result", "assistant 一。",
		"give till.list:list lists in fen", "developer <removed_tools> - till.refund </removed_tools>", "user 退 35 元"})
}

// TestDeclaredThreshold: with a tool more there are enough to be looked for.
// Those the model has it keeps, and is told nothing of. With fewer it is given
// them all again, and has no tool_search: what it found only that way too.
func TestDeclaredThreshold(t *testing.T) {
	search := tools.ToolSearch()
	few := hostTools(t, atTill("+refund:refund pays"), search)
	many := hostTools(t, atTill("+refund:refund pays", "+list:list lists"), search)
	m := modeltest.New(t, modeltest.Answer("一。"), searchCall("s1", "list"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	s := Start(t.Context(), declaringSome(m, few, 300))
	turn(t, s, "早")
	replace(t, s, many)
	turn(t, s, "有哪些退款")
	replace(t, s, hostTools(t, atTill("+list:list lists"), search))
	turn(t, s, "再看看")
	got := shortened(lastStory(t, m))
	i := slices.IndexFunc(got, func(s string) bool { return strings.HasPrefix(s, "result ") })
	if i < 0 {
		t.Fatalf("the request says %q", got)
	}
	got[i] = "result"
	wantStory(t, got, []string{"developer 回答只用一句话。", "give till.refund:refund pays", "user 早", "assistant 一。",
		"give tool_search", "user 有哪些退款", "tool_search_call tool_search", "result", "assistant 二。",
		"give till.list:list lists", "developer <removed_tools> - till.refund - tool_search </removed_tools>", "user 再看看"})
}

// TestDeclaredSwitched: a model that has its tools at the head of the request
// reads the conversation without a word of them. What changes while it is on is
// told to the other once that is back, at the end.
func TestDeclaredSwitched(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"), modeltest.Answer("四。"))
	s := Start(t.Context(), declaring(m, hostTools(t, atTill("order:Shows", "refund:Pays"))))
	turn(t, s, "早")
	replace(t, s, hostTools(t, atTill("order:Shows", "refund:Pays in fen")))
	turn(t, s, "在吗")
	switchTo(t, s, "gpt-5.5")
	replace(t, s, hostTools(t, atTill("order:Shows", "ask:Asks")))
	turn(t, s, "换一个")
	switchTo(t, s, "gpt-6-luna")
	turn(t, s, "换回来")
	const gone = "developer <removed_tools> The following tools are no longer available. Do not call them: - till.refund </removed_tools>"
	ps := m.Prompts()
	wantStory(t, story(ps[2]), []string{"developer 回答只用一句话。", "user 早", "assistant 一。", "user 在吗", "assistant 二。", "user 换一个"})
	wantStory(t, story(ps[3]), []string{"developer 回答只用一句话。", "give till.order:Shows till.refund:Pays", "user 早", "assistant 一。",
		"give till.refund:Pays in fen", "user 在吗", "assistant 二。", "user 换一个", "assistant 三。", "give till.ask:Asks", gone, "user 换回来"})
	if ps[2].Declared || told(ps[2].Tools) != "till.order:Shows till.ask:Asks" || !reflect.DeepEqual(ps[1].Input, ps[3].Input[:len(ps[1].Input)]) {
		t.Errorf("on gpt-5.5: Declared %v, tools %s; back: %q", ps[2].Declared, told(ps[2].Tools), story(ps[3]))
	}
}

// TestDeclaredByAnother: the program that resumes a session has not the tools of
// the one that began it. The model is told, and reads the same if it calls one.
func TestDeclaredByAnother(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Calls(modeltest.Call("c1", "read", `{}`)), modeltest.Answer("二。"))
	s := Start(t.Context(), declaring(m, hostTools(t, nil, ownTool("read", "Reads"))))
	turn(t, s, "早")
	shutdownNow(t, s)
	cfg := declaring(m, hostTools(t, nil, ownTool("list", "Lists")))
	cfg.Restored = &Restored{id: s.ID(), items: s.history.ForPrompt()}
	s = Start(t.Context(), cfg)
	turn(t, s, "读一下")
	wantStory(t, lastStory(t, m), []string{"developer 回答只用一句话。", "give read:Reads", "user 早", "assistant 一。", "give list:Lists",
		"developer <removed_tools> The following tools are no longer available. Do not call them: - functions.read </removed_tools>", "user 读一下",
		"function_call read", "result error: read is no longer one of your tools, and was not run. Use the tools you have now"})
}

// TestDeclaredNone: a session without a tool says that it has none, and so that
// this is where it tells of them.
func TestDeclaredNone(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	s := Start(t.Context(), declaring(m, hostTools(t, nil)))
	turn(t, s, "早")
	replace(t, s, hostTools(t, atTill("order:Shows")))
	turn(t, s, "查一下")
	wantStory(t, lastStory(t, m), []string{"developer 回答只用一句话。", "give", "user 早", "assistant 一。", "give till.order:Shows", "user 查一下"})
}

// TestDeclaredKept: where the tools of a session are is settled once the model
// has answered, and the setting is not asked again: the start of its requests
// stays what it was.
func TestDeclaredKept(t *testing.T) {
	for _, first := range []bool{true, false} {
		m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
		cfg := declaring(m, hostTools(t, atTill("order:Shows")))
		cfg.IncrementalTools = first
		s := Start(t.Context(), cfg)
		turn(t, s, "早")
		shutdownNow(t, s)
		cfg = declaring(m, hostTools(t, atTill("order:Shows", "refund:Pays")))
		cfg.IncrementalTools = !first
		cfg.Restored = &Restored{id: s.ID(), items: s.history.ForPrompt()}
		s = Start(t.Context(), cfg)
		turn(t, s, "退 35 元")
		want := []string{"developer 回答只用一句话。", "user 早", "assistant 一。", "user 退 35 元"}
		if first {
			want = []string{"developer 回答只用一句话。", "give till.order:Shows", "user 早", "assistant 一。", "give till.refund:Pays", "user 退 35 元"}
		}
		wantStory(t, lastStory(t, m), want)
		for i, p := range m.Prompts() {
			if p.Declared != first {
				t.Errorf("IncrementalTools %v at first: request %d says Declared %v", first, i+1, p.Declared)
			}
		}
	}
}

// TestDeclaredUnanswered: the user said something, and the model never did. The
// next turn may still put the tools in the history.
func TestDeclaredUnanswered(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("在。"))
	cfg := declaring(m, hostTools(t, atTill("order:Shows")))
	cfg.Restored = &Restored{id: "s1", items: []codexapi.Item{codexapi.DeveloperMessage("你是店员。"), codexapi.UserMessage("在吗")}}
	s := Start(t.Context(), cfg)
	turn(t, s, "在不在")
	wantStory(t, lastStory(t, m), []string{"developer 你是店员。", "user 在吗", "give till.order:Shows", "user 在不在"})
}

// TestDeclaredPrewarmed: a warmup has the tools too, as the turn after it puts
// them in the history: the first ones, and what changed since. The turn goes on
// from it.
func TestDeclaredPrewarmed(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))}
	cfg := declaring(m.Model, hostTools(t, atTill("order:Shows")))
	cfg.Engine.Model = m
	s := Start(t.Context(), cfg)
	submit(t, s, Prewarm{})
	turn(t, s, "早")
	replace(t, s, hostTools(t, atTill("order:Shows", "refund:Pays")))
	submit(t, s, Prewarm{})
	turn(t, s, "退 35 元")
	lastStory(t, m.Model)
	warm, asked := m.warmed(), m.Prompts()
	// Replacing the tools had it get ready again, and then it was asked to.
	if len(warm) < 2 {
		t.Fatalf("%d warmups", len(warm))
	}
	for i, w := range []model.Prompt{warm[0], warm[len(warm)-1]} {
		if a := asked[i]; !w.Declared || len(w.Input) != len(a.Input)-1 || !reflect.DeepEqual(w.Input, a.Input[:len(w.Input)]) {
			t.Errorf("warmup %d says\n%q\nand the request after it\n%q", i+1, story(w), story(a))
		}
	}
	wantStory(t, story(warm[len(warm)-1]), []string{"developer 回答只用一句话。", "give till.order:Shows", "user 早", "assistant 一。", "give till.refund:Pays"})
}

// TestDeclaredStopped: a turn that is stopped before it comes to a request has
// put the tools in the history with what the user said; the next does not again.
func TestDeclaredStopped(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("在。")), gate: modeltest.NewGate()}
	cfg := declaring(m.Model, hostTools(t, atTill("order:Shows")))
	cfg.Engine.Model = m
	s := Start(t.Context(), cfg)
	submit(t, s, Prewarm{})
	m.gate.Wait(t)
	r, err := s.StartTurn(t.Context(), "你好")
	if err != nil {
		t.Fatal(err)
	}
	submit(t, s, Interrupt{})
	aborted(t, s, r.TurnID)
	turn(t, s, "在吗")
	got := story(m.Prompts()[0])
	if len(got) != 5 || got[1] != "give till.order:Shows" || got[2] != "user 你好" || got[4] != "user 在吗" {
		t.Errorf("the next turn says %q", got)
	}
}
