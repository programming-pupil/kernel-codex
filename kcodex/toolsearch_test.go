package kcodex_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 65: tools the model has to look for, in a session.

// shop is tools for these tests, those of two services that may wait, and
// one, note, that is always there. Each answers with its name.
type shop struct {
	mu  sync.Mutex
	ran []string // the tools called, by name
}

func (s *shop) tool(name, description string) kcodex.Tool {
	spec := kcodex.ToolSpec{Type: "function", Name: name, Description: description,
		Parameters: json.RawMessage(`{"type":"object","properties":{"order_id":{"type":"string"}}}`)}
	return kcodex.NewTool(spec, func(context.Context, struct{}) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.ran = append(s.ran, name)
		return name + ": ok", nil
	})
}

func (s *shop) tools() []kcodex.Tool {
	ts := []kcodex.Tool{s.tool("note", "Write something down.")}
	ts = append(ts, kcodex.Deferred(kcodex.Namespaced("billing", "Invoices and refunds.",
		s.tool("create_refund", "Give money back."), s.tool("get_invoice", "Get one invoice."))...)...)
	return append(ts, kcodex.Deferred(kcodex.Namespaced("parcels", "Parcels.",
		s.tool("track", "Follow a parcel."), s.tool("lost", "Report a parcel lost."))...)...)
}

// refundCall is the model calling billing.create_refund.
func refundCall(callID string) codexapi.Item {
	c := modeltest.Call(callID, "create_refund", `{"order_id":"O-1"}`)
	c.Namespace = "billing"
	return c
}

func lookForRefund(callID string) codexapi.Item {
	return modeltest.ToolSearchCall(callID, `{"query":"refund"}`)
}

// given are the names of the tools a request describes: in its tools field,
// or in Responses Lite's item; a prompt has them all in Tools, also if its input
// tells of them (Lesson 85).
func given(t *testing.T, p model.Prompt) []string {
	t.Helper()
	var names []string
	for _, tool := range p.Tools {
		names = append(names, tool.QualifiedNames()...)
	}
	for _, it := range p.Input {
		if it.Type != "additional_tools" || p.Declared {
			continue
		}
		ns, err := it.Namespaces()
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range ns {
			names = append(names, kcodex.NamespaceTool(n.Name, "", n.Tools...).QualifiedNames()...)
			if n.Type == codexapi.ToolSearchTool {
				names = append(names, n.Name)
			}
		}
	}
	return names
}

// found are the names of the tools the searches in a request's input gave.
func found(p model.Prompt) []string {
	var names []string
	for _, it := range p.Input {
		for _, tool := range it.LoadedTools() {
			names = append(names, tool.QualifiedNames()...)
		}
	}
	return names
}

var (
	allOfShop = []string{"note", "billing.create_refund", "billing.get_invoice", "parcels.track", "parcels.lost"}
	fewOfShop = []string{"note", "tool_search"}
)

// TestToolSearch: the model is told of the tools it does not have, looks
// for one, and calls it. Its requests have the same tools all along, and
// each begins with all of the one before: what was found is at the end.
func TestToolSearch(t *testing.T) {
	for _, l := range kcodextest.Layers {
		for _, name := range []string{"gpt-5.5", "gpt-6-luna"} { // the second is asked through Responses Lite
			t.Run(l.String()+" "+name, func(t *testing.T) {
				s := &shop{}
				h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{ModelName: name, Tools: s.tools(), ToolSearchFrom: 1}},
					modeltest.Calls(lookForRefund("call_1")), modeltest.Calls(refundCall("call_2")), modeltest.Answer("退好了。"),
					modeltest.Calls(refundCall("call_3")), modeltest.Answer("又退了一单。"))
				if res, err := h.Run("给 O-1 退款"); err != nil || res.LastMessage != "退好了。" {
					t.Fatalf("%+v, %v", res, err)
				}
				if _, err := h.Run("O-2 也退"); err != nil { // found once, it is there in the next turn
					t.Fatal(err)
				}
				if want := []string{"create_refund", "create_refund"}; !slices.Equal(s.ran, want) {
					t.Errorf("ran %q, want %q", s.ran, want)
				}
				ps := h.Prompts()
				if len(ps) != 5 {
					t.Fatalf("%d requests, want 5", len(ps))
				}
				for i, p := range ps {
					if got := given(t, p); !slices.Equal(got, fewOfShop) {
						t.Errorf("request %d has the tools %q, want %q", i+1, got, fewOfShop)
					}
					if i > 0 && !prefix(t, p.Input, ps[i-1].Input) {
						t.Errorf("request %d does not begin with request %d", i+1, i)
					}
				}
				if got := found(ps[1]); !slices.Equal(got, []string{"billing.create_refund", "billing.get_invoice"}) {
					t.Errorf("request 2 has found %q", got)
				}
				for _, want := range []string{`tool_search_call {"query":"refund"} (call_1)`, "2 tools: billing.create_refund, billing.get_invoice"} {
					if !strings.Contains(h.Timeline(), want) {
						t.Errorf("the events do not say %q:\n%s", want, h.Timeline())
					}
				}
			})
		}
	}
}

// TestToolSearchTells: the description of tool_search says that there are more
// tools, whichever they are (Lesson 84); ToolsFor and DeferredFor are the two halves of what a model
// gets, and ToolSpecs the program's own tools.
func TestToolSearchTells(t *testing.T) {
	a, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", Tools: (&shop{}).tools(), ToolSearchFrom: 1})
	if err != nil {
		t.Fatal(err)
	}
	ts, err := a.ToolsFor("gpt-6-luna")
	if err != nil || len(ts) != 2 || !strings.Contains(ts[1].Description, "The last <tools> message of the conversation") {
		t.Errorf("ToolsFor: %+v, %v", ts, err)
	}
	names := func(ts []kcodex.ToolSpec) (names []string) {
		for _, tool := range ts {
			names = append(names, tool.QualifiedNames()...)
		}
		return names
	}
	if got := names(a.DeferredFor("gpt-6-luna")); !slices.Equal(got, allOfShop[1:]) {
		t.Errorf("DeferredFor: %q", got)
	}
	if got := names(a.ToolSpecs()); !slices.Equal(got, allOfShop) {
		t.Errorf("ToolSpecs: %q", got)
	}
	if got := a.DeferredFor("no-such-model"); got != nil {
		t.Errorf("a model no catalog knows has to look for %q", names(got))
	}
}

// TestToolSearchNot: when every tool is in the requests after all, marked
// nowhere: the server refuses defer_loading there without tool_search.
func TestToolSearchNot(t *testing.T) {
	s := &shop{}
	plain := []kcodex.Tool{s.tool("note", "Write something down."), kcodex.Deferred(s.tool("ping", "Answer."))[0]}
	size := func(from int) kcodex.Config {
		return kcodex.Config{ModelName: "gpt-5.5", Tools: s.tools(), ToolSearchFrom: from}
	}
	for _, tc := range []struct {
		name  string
		layer kcodextest.Layer
		cfg   kcodex.Config
		want  []string
	}{
		{"too few", kcodextest.HTTP, size(0), allOfShop},
		{"never", kcodextest.HTTP, size(-1), allOfShop},
		{"a model no catalog knows", kcodextest.HTTP, kcodex.Config{Tools: s.tools(), ToolSearchFrom: 1}, allOfShop},
		{"Chat Completions", kcodextest.Chat, kcodex.Config{ModelName: "gpt-5.5", Tools: plain, ToolSearchFrom: 1}, []string{"note", "ping"}},
		{"none may wait", kcodextest.HTTP, kcodex.Config{ModelName: "gpt-5.5", Tools: plain[:1], ToolSearchFrom: 1}, []string{"note"}},
		{"named by tool_choice", kcodextest.HTTP, kcodex.Config{ModelName: "gpt-5.5", Tools: append(s.tools(), plain[1]), ToolSearchFrom: 1,
			ToolChoice: &kcodex.ToolChoice{Function: "ping"}}, []string{"note", "ping", "tool_search"}},
		{"allowed by tool_choice", kcodextest.HTTP, kcodex.Config{ModelName: "gpt-5.5", Tools: append(s.tools(), plain[1]), ToolSearchFrom: 1,
			ToolChoice: &kcodex.ToolChoice{Allowed: []string{"ping"}}}, []string{"note", "ping", "tool_search"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: tc.layer, Config: tc.cfg}, modeltest.Answer("好。"))
			if _, err := h.Run("你好"); err != nil {
				t.Fatal(err)
			}
			p := h.Prompts()[0]
			if got := given(t, p); !slices.Equal(got, tc.want) {
				t.Errorf("the request has %q, want %q", got, tc.want)
			}
			if slices.ContainsFunc(p.Tools, codexapi.Tool.MayWait) {
				t.Errorf("a tool of the request says defer_loading: %+v", p.Tools)
			}
		})
	}
}

// TestToolSearchFrom: the line is at the size the tools have in a request.
func TestToolSearchFrom(t *testing.T) {
	size := func(from int) int {
		a, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-5.5", Tools: (&shop{}).tools(), ToolSearchFrom: from})
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(a.DeferredFor("gpt-5.5"))
		if err != nil {
			t.Fatal(err)
		}
		return len(b)
	}
	n := size(1)
	if at, over := size(n), size(n+1); at != n || over != len("null") {
		t.Errorf("tools of %d bytes: from %d on %d wait, from %d on %d; want all, then none", n, n, at, n+1, over)
	}
}

// TestToolSearchForm: a tool is found in the form the turn's model takes,
// a custom tool for one that writes text, as it would be in the request.
func TestToolSearchForm(t *testing.T) {
	spec := kcodex.FunctionTool("draw", "Draw a sketch.", []byte(`{"type":"object","properties":{"input":{"type":"string"}},"required":["input"],"additionalProperties":false}`))
	custom := kcodex.CustomTool("draw", "Draw a sketch.", nil)
	spec.Freeform = &custom
	draw := kcodex.NewTool(spec, func(context.Context, struct{}) (string, error) { return "", nil })
	h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{ModelName: "gpt-6-luna", Tools: kcodex.Deferred(draw), ToolSearchFrom: 1}},
		modeltest.Calls(modeltest.ToolSearchCall("call_1", `{"query":"sketch"}`)), modeltest.Answer("好。"))
	if _, err := h.Run("画一只猫"); err != nil {
		t.Fatal(err)
	}
	in := h.Prompts()[1].Input
	if ts := in[len(in)-1].LoadedTools(); len(ts) != 1 || ts[0].Type != "custom" || !ts[0].DeferLoading {
		t.Errorf("found %+v, want the custom tool", ts)
	}
}

// TestToolSearchKept: what was found is in the history, so it is where the
// history is: in a session resumed from its file and in a fork, which call
// the tool without looking for it again; not in one rolled back to before.
func TestToolSearchKept(t *testing.T) {
	s := &shop{}
	dir := filepath.Join(t.TempDir(), "sessions")
	m := modeltest.New(t, modeltest.Answer("你好。"),
		modeltest.Calls(lookForRefund("call_1")), modeltest.Calls(refundCall("call_2")), modeltest.Answer("退好了。"),
		modeltest.Calls(refundCall("call_3")), modeltest.Answer("分叉里也退了。"),
		modeltest.Calls(refundCall("call_4")), modeltest.Answer("恢复以后也退了。"),
		modeltest.Answer("回到前面。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Tools: s.tools(), ToolSearchFrom: 1, SessionsDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	first := a.Start(t.Context())
	run(t, first, "你好")
	run(t, first, "给 O-1 退款")
	fork, err := a.Fork(t.Context(), first.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	defer fork.Close()
	run(t, fork, "分叉里再退一次")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := a.ResumeID(t.Context(), first.ID())
	if err != nil {
		t.Fatal(err)
	}
	run(t, again, "再退一次")
	back, err := a.Rollback(t.Context(), again.ID(), kcodex.RollbackParams{Before: "2"})
	if err != nil {
		t.Fatal(err)
	}
	defer back.Close()
	run(t, back, "算了")
	ps := m.Prompts()
	if len(ps) != 9 {
		t.Fatalf("%d requests, want 9", len(ps))
	}
	refund := []string{"billing.create_refund", "billing.get_invoice"}
	for _, tc := range []struct {
		name string
		n    int
		want []string
	}{{"the fork", 4, refund}, {"the session resumed", 6, refund}, {"rolled back", 8, nil}} {
		if got := found(ps[tc.n]); !slices.Equal(got, tc.want) {
			t.Errorf("%s has found %q, want %q", tc.name, got, tc.want)
		}
		if got := given(t, ps[tc.n]); !slices.Equal(got, fewOfShop) {
			t.Errorf("%s has the tools %q", tc.name, got)
		}
	}
	if !prefix(t, ps[6].Input, ps[3].Input) {
		t.Error("the session resumed does not begin with what it last sent: its file has changed it")
	}
	if len(s.ran) != 3 {
		t.Errorf("ran %q, want three refunds", s.ran)
	}
}

// TestToolSearchModel: a session goes on with a model that does not search,
// and then with the first again. The other gets every tool, and a history
// without the searches; the call of what was found stays, for the tool is
// there. Back again, the history is as it was.
func TestToolSearchModel(t *testing.T) {
	s := &shop{}
	h := kcodextest.NewWith(t, kcodextest.Options{Layer: kcodextest.HTTP, Config: kcodex.Config{ModelName: "gpt-5.5", Tools: s.tools(), ToolSearchFrom: 1}},
		modeltest.Calls(lookForRefund("call_1")), modeltest.Calls(refundCall("call_2")), modeltest.Answer("退好了。"),
		modeltest.Calls(refundCall("call_3")), modeltest.Answer("又退了。"), modeltest.Answer("一共两次。"))
	turn := func(name, prompt string) {
		t.Helper()
		if _, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(name)}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Run(prompt); err != nil {
			t.Fatal(err)
		}
	}
	turn("gpt-5.5", "给 O-1 退款")
	turn("another", "O-2 也退")
	turn("gpt-5.5", "一共退了几次？")
	ps := h.Prompts()
	kinds := func(p model.Prompt) string {
		var ks []string
		for _, it := range p.Input {
			ks = append(ks, it.Type)
		}
		return strings.Join(ks, " ")
	}
	// The first message is where the tools come from, and the last but one that
	// there are none to look for (Lesson 84).
	if got, want := kinds(ps[3]), "message message function_call function_call_output message message message"; got != want {
		t.Errorf("the other model gets\n%s\nwant\n%s", got, want)
	}
	if got := given(t, ps[3]); !slices.Equal(got, allOfShop) {
		t.Errorf("the other model has the tools %q, want them all", got)
	}
	if got := given(t, ps[5]); !slices.Equal(got, fewOfShop) || !prefix(t, ps[5].Input, ps[2].Input) {
		t.Errorf("back again: the tools %q, and the input\n%s", got, kinds(ps[5]))
	}
}

// TestToolSearchWebSocket: over a WebSocket a request after a search
// carries only what is new: the reply's search and call come back from the
// history as the server sent them.
func TestToolSearchWebSocket(t *testing.T) {
	srv := apitest.New(t, modeltest.Calls(lookForRefund("call_1")), modeltest.Calls(refundCall("call_2")), modeltest.Answer("退好了。"))
	sock := &model.WebSocket{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 5 * time.Second}}
	defer sock.Close()
	a, err := kcodex.New(kcodex.Config{Model: sock, ModelName: "gpt-6-luna", Tools: (&shop{}).tools(), ToolSearchFrom: 1})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	run(t, s, "给 O-1 退款")
	var carried []string
	for _, r := range srv.Requests() {
		if r.Handshake {
			continue
		}
		var ks []string
		for _, it := range r.Input {
			ks = append(ks, it.Type)
		}
		carried = append(carried, fmt.Sprintf("%v %s", r.PreviousResponseID != "", strings.Join(ks, " ")))
	}
	if want := []string{"false additional_tools message message", "true tool_search_output", "true function_call_output"}; !slices.Equal(carried, want) {
		t.Errorf("carried on, and with what:\n%q\nwant\n%q", carried, want)
	}
}
