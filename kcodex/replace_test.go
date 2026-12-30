package kcodex_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 67: the program replaces its tools while the session runs.

// closed is the till once the shift is over: refunds are asked for, no
// longer paid.
func closed() kcodex.DynamicTool {
	return kcodex.DynamicNamespace("till", "The till, closed.",
		kcodex.DynamicFunction("request_refund", "Asks the manager.", orderSchema), kcodex.DynamicFunction("list_refunds", "Refunds paid.", orderSchema))
}

// has are the tools of closed, after the Agent's, as given says them.
var has = []string{"update_plan", "till.request_refund", "till.list_refunds"}

func replaceTools(t *testing.T, s *kcodex.Session, ts ...kcodex.DynamicTool) {
	t.Helper()
	if err := s.ReplaceDynamicTools(t.Context(), ts); err != nil {
		t.Fatal(err)
	}
}

// TestReplaceDynamicTools, at both layers: from the tool that is running.
// Its result goes to the model as ever, and the same turn goes on with the
// new tools.
func TestReplaceDynamicTools(t *testing.T) {
	for _, l := range kcodextest.Layers {
		var h *kcodextest.Harness
		h = kcodextest.NewWith(t, atTill(func(_ context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			if c.Name == "refund" {
				replaceTools(t, h.Session, closed())
			}
			return kcodex.ToolResult{Text: "ran " + c.String()}, nil
		}, func(o *kcodextest.Options) { o.Layer = l }), tillCall("c1", "refund"), tillCall("c2", "request_refund"), modeltest.Answer("交上去了。"))
		if _, err := h.Run("O-1、O-2 退款"); err != nil {
			t.Fatal(err)
		}
		ps := h.Prompts()
		for i := 1; i < 3; i++ {
			if got := given(t, ps[i]); !slices.Equal(got, has) {
				t.Errorf("%s: request %d has %q, want %q", l, i+1, got, has)
			}
		}
		if input := ps[1].Input; input[len(input)-1].Output != "ran till.refund" {
			t.Errorf("%s: the call that ran is answered %q", l, input[len(input)-1].Output)
		}
		if out := lastOutput(h); out != "ran till.request_refund" {
			t.Errorf("%s: the new tool answers %q", l, out)
		}
		if got := h.Session.DynamicTools(); !reflect.DeepEqual(got, []kcodex.DynamicTool{closed()}) {
			t.Errorf("%s: DynamicTools: %+v", l, got)
		}
	}
}

// TestReplaceDynamicToolsFromEvent: from what hears the turn's events,
// which the turn's calls wait for, too, while a request is out. The request
// has the old ones, the next the new.
func TestReplaceDynamicToolsFromEvent(t *testing.T) {
	g := modeltest.NewGate()
	h := kcodextest.NewWith(t, atTill(ranIt, nil), tillCall("c1", "list_refunds").Hold(0, g), modeltest.Answer("没退过。"))
	on := func(ev kcodex.Event) {
		if _, ok := ev.(kcodex.RequestSent); ok && len(h.Prompts()) < 2 {
			replaceTools(t, h.Session, closed())
			g.Open()
		}
	}
	if _, err := h.Session.Run(t.Context(), "O-1 退过吗", on); err != nil {
		t.Fatal(err)
	}
	ps := h.Prompts()
	if got := given(t, ps[1]); !slices.Equal(got, has) {
		t.Errorf("the next request has %q, want %q", got, has)
	}
	if out := lastOutput(h); out != "ran till.list_refunds" { // it stays, as it was
		t.Errorf("the model reads %q", out)
	}
}

// TestReplaceDynamicToolsKept: opened again, forked, or rolled back to
// before the last turn, the session has the tools it was given last: not
// those it started with, which a call in its history is to. The model that
// calls that one all the same reads that it had it, and has it no more.
func TestReplaceDynamicToolsKept(t *testing.T) {
	for how, open := range map[string]func(*kcodex.Agent, string) (*kcodex.Session, error){
		"resumed": func(a *kcodex.Agent, id string) (*kcodex.Session, error) { return a.ResumeID(t.Context(), id) },
		"forked": func(a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Fork(t.Context(), id, kcodex.ForkParams{})
		},
		"copied": func(a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Fork(t.Context(), id, kcodex.ForkParams{Copy: true})
		},
		"rolled back": func(a *kcodex.Agent, id string) (*kcodex.Session, error) {
			return a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 1})
		},
	} {
		for _, now := range [][]kcodex.DynamicTool{{closed()}, nil} {
			t.Run(how, func(t *testing.T) {
				eachStore(t, func(t *testing.T, st threadstore.Store) {
					id := kept(t, st)
					a := tillAgent(t, modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。")), st, ranIt)
					s, err := a.ResumeID(t.Context(), id)
					if err != nil {
						t.Fatal(err)
					}
					run(t, s, "在吗")
					replaceTools(t, s, now...) // after the turn before last: a rollback drops the last, not this
					run(t, s, "还在吗")
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}

					m := modeltest.New(t, tillCall("c2", "refund"), modeltest.Answer("退不了了。"))
					if s, err = open(tillAgent(t, m, st, ranIt), id); err != nil {
						t.Fatal(err)
					}
					defer s.Close()
					run(t, s, "O-2 也退")
					want := has
					if now == nil {
						want = has[:1]
					}
					ps := m.Prompts()
					if got := given(t, ps[0]); !slices.Equal(got, want) {
						t.Errorf("the model has %q, want %q", got, want)
					}
					input := ps[1].Input
					if out := input[len(input)-1].Output; !strings.HasPrefix(out, "error: till.refund is no longer one of your tools, and was not run.") {
						t.Errorf("it calls refund, and reads %q", out)
					}
				})
			})
		}
	}
}

// TestReplaceDynamicToolsRolledBack: replaced in a turn that is rolled
// back. The model forgets the turn; what the host has to offer is not the
// model's to forget.
func TestReplaceDynamicToolsRolledBack(t *testing.T) {
	eachStore(t, func(t *testing.T, st threadstore.Store) {
		id := kept(t, st)
		var s *kcodex.Session
		m := modeltest.New(t, tillCall("c2", "refund"), modeltest.Answer("退了。"), modeltest.Answer("在。"))
		a := tillAgent(t, m, st, func(ctx context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			replaceTools(t, s, closed())
			return ranIt(ctx, c)
		})
		var err error
		if s, err = a.ResumeID(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		run(t, s, "O-2 也退")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		back, err := a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: 1})
		if err != nil {
			t.Fatal(err)
		}
		defer back.Close()
		run(t, back, "在吗")
		ps := m.Prompts()
		if got := given(t, ps[2]); !slices.Equal(got, has) {
			t.Errorf("rolled back, the model has %q, want %q", got, has)
		}
	})
}

// TestReplaceDynamicToolsForkApart: a fork has the tools of the session it
// was forked from as they were at that moment. After that, each is its own.
func TestReplaceDynamicToolsForkApart(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("1"), modeltest.Answer("2"), modeltest.Answer("3"))
	a := tillAgent(t, m, threadstore.NewMemory(nil), ranIt)
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run(t, s, "在吗")
	replaceTools(t, s, closed())
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{}) // no turn has had them yet
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	replaceTools(t, s)
	run(t, f, "在吗")
	run(t, s, "在吗")
	ps := m.Prompts()
	if got := given(t, ps[1]); !slices.Equal(got, has) {
		t.Errorf("the fork has %q, want %q", got, has)
	}
	if got := given(t, ps[2]); len(got) != 1 {
		t.Errorf("the session forked has %q, want the Agent's own alone", got)
	}
}

// TestReplaceDynamicToolsRefused: ts that cannot be leave the session as it
// is, and are said to be wrong all at once, as StartWith does.
func TestReplaceDynamicToolsRefused(t *testing.T) {
	st := threadstore.NewMemory(nil)
	m := modeltest.New(t, modeltest.Answer("在。"))
	a := tillAgent(t, m, st, ranIt)
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
	if err != nil {
		t.Fatal(err)
	}
	ts := []kcodex.DynamicTool{closed(), kcodex.DynamicFunction("update_plan", "", orderSchema), kcodex.DynamicFunction("no spaces", "", orderSchema)}
	err = s.ReplaceDynamicTools(t.Context(), ts)
	if err == nil || strings.Count(err.Error(), "\n") != 2 || !strings.HasPrefix(err.Error(), "kcodex: ReplaceDynamicTools:\n") ||
		!strings.Contains(err.Error(), "update_plan") || !strings.Contains(err.Error(), "no spaces") {
		t.Errorf("ReplaceDynamicTools: %v; want both that are wrong", err)
	}
	if got := s.DynamicTools(); !reflect.DeepEqual(got, []kcodex.DynamicTool{till()}) {
		t.Errorf("DynamicTools: %+v, want those it had", got)
	}
	run(t, s, "在吗")
	if got := given(t, m.Prompts()[0]); !slices.Equal(got, []string{"update_plan", "till.refund", "till.list_refunds"}) {
		t.Errorf("the model has %q", got)
	}

	// The caller's list is its own again.
	mine := closed()
	replaceTools(t, s, mine)
	mine.Tools[0].Name = "robbery"
	if got := s.DynamicTools(); !reflect.DeepEqual(got, []kcodex.DynamicTool{closed()}) {
		t.Errorf("DynamicTools follow the caller's list: %+v", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceDynamicTools(t.Context(), nil); err == nil {
		t.Error("replaced the tools of a session that is closed")
	}
}

// TestReplaceDynamicToolsNobody: with nobody to run them there can be
// none. What a session has from its file, and nobody runs here, can be
// taken away for good.
func TestReplaceDynamicToolsNobody(t *testing.T) {
	st := threadstore.NewMemory(nil)
	id := kept(t, st)
	m := modeltest.New(t, modeltest.Answer("在。"))
	a := tillAgent(t, m, st, nil)
	s, err := a.ResumeID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	err = s.ReplaceDynamicTools(t.Context(), []kcodex.DynamicTool{closed()})
	if want := "kcodex: ReplaceDynamicTools: DynamicTools, and no Config.RunDynamicTool to run them"; err == nil || err.Error() != want {
		t.Errorf("%v, want %s", err, want)
	}
	if n := len(s.DynamicTools()); n != 1 {
		t.Errorf("the session's file has %d of its host's tools, want them kept", n)
	}
	replaceTools(t, s)
	var w warnings
	if _, err := s.Run(t.Context(), "在吗", w.on); err != nil {
		t.Fatal(err)
	}
	if len(w.all) != 0 {
		t.Errorf("warnings %q, of tools the session does not have any more", w.all)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := st.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Release()
	if got := saved.HostTools(); len(got) != 0 {
		t.Errorf("the file has %+v", got)
	}
}

// TestReplaceDynamicToolsInFile: one line, with the session's id and the
// whole list, and the first line as it was: a kcodex that does not know the
// line has the tools the session started with.
func TestReplaceDynamicToolsInFile(t *testing.T) {
	a := tillAgent(t, modeltest.New(t, modeltest.Answer("在。")), localStore(t), ranIt)
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{kcodex.DynamicFunction("count", "Counts.", `{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	run(t, s, "在吗")
	replaceTools(t, s)
	replaceTools(t, s, kcodex.DynamicFunction("ask", "Asks.", `{}`))
	path := s.RolloutPath()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if i == 0 && !strings.Contains(l, `"name":"count"`) {
			t.Errorf("the first line: %s", l)
		}
		if _, l, ok := strings.Cut(l, `"type":"dynamic_tools_updated",`); ok {
			got = append(got, l)
		}
	}
	want := []string{
		`"payload":{"thread_id":"` + s.ID() + `","tools":[]}}`,
		`"payload":{"thread_id":"` + s.ID() + `","tools":[{"type":"function","name":"ask","description":"Asks.","inputSchema":{}}]}}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the file says\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestReplaceDynamicToolsWebSocket: over a WebSocket a request goes on from
// the last one, and says only what is new (Lesson 32). With other tools it
// is another request, sent whole; the one after it goes on again. A warmup
// made with the old tools is no start for one with others: there is another
// (Lesson 33).
func TestReplaceDynamicToolsWebSocket(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("在。"), tillCall("c1", "request_refund"), modeltest.Answer("交上去了。"))
	client := &codexapi.Client{BaseURL: srv.URL(), APIKey: "test", IdleTimeout: 5 * time.Second}
	sock := &model.WebSocket{Client: client}
	defer sock.Close()
	a, err := kcodex.New(kcodex.Config{Model: sock, ModelName: "fake", Prewarm: true, Tools: []kcodex.Tool{kcodex.UpdatePlan()}, RunDynamicTool: ranIt})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	defer s.Close()
	replaceTools(t, s, till())
	run(t, s, "在吗")
	replaceTools(t, s, closed())
	run(t, s, "O-1 退款")
	var sent []string
	stopped := 0
	for _, r := range srv.Requests() {
		if r.Handshake {
			continue
		}
		// The first warmup, without till, is stopped, before it is sent or after;
		// if after, the server may get to it at any time.
		if r.Warmup && !strings.Contains(string(r.Body), "list_refunds") {
			stopped++
			continue
		}
		var ks []string
		for _, it := range r.Input {
			ks = append(ks, it.Type)
		}
		what := "request"
		if r.Warmup {
			what = "warmup"
		}
		if r.PreviousResponseID != "" {
			what += " goes on"
		}
		sent = append(sent, strings.TrimSpace(what+": "+strings.Join(ks, " ")))
	}
	want := []string{
		"warmup:", // with till
		"request goes on: message",
		"request: message message message", // with closed
		"request goes on: function_call_output",
	}
	if !slices.Equal(sent, want) || stopped > 1 {
		t.Errorf("sent\n%s\nand %d warmups without till; want\n%s\nand one at most", strings.Join(sent, "\n"), stopped, strings.Join(want, "\n"))
	}
	for i, want := range [][]string{{"update_plan", "till.refund", "till.list_refunds"}, has, has} {
		if got := given(t, srv.Prompts()[i]); !slices.Equal(got, want) {
			t.Errorf("request %d has %q, want %q", i+1, got, want)
		}
	}
}

// TestReplaceDynamicToolsDeferred: tools the model has to look for. The
// head of the requests is the same, byte for byte, though one tool was
// replaced by another; what the model found of them before, it has as it is
// now, or no more.
func TestReplaceDynamicToolsDeferred(t *testing.T) {
	wait := func(ns kcodex.DynamicTool) kcodex.DynamicTool {
		for i := range ns.Tools {
			ns.Tools[i].DeferLoading = true
		}
		return ns
	}
	after := closed() // the source says something else of itself: told in the conversation (Lesson 84)
	h := kcodextest.NewWith(t, atTill(ranIt, func(o *kcodextest.Options) {
		o.Config.ModelName, o.Config.ToolSearchFrom, o.Start.DynamicTools = "gpt-6-luna", 1, []kcodex.DynamicTool{wait(till())}
		o.Config.Features = toolsAtHead // else what it found stays as it was found, and it is told (Lesson 85)
	}), modeltest.Calls(lookForRefund("c1")), modeltest.Answer("找到了。"),
		tillCall("c2", "refund"), modeltest.Calls(lookForRefund("c3")), tillCall("c4", "request_refund"), modeltest.Answer("交上去了。"))
	if _, err := h.Run("怎么退款"); err != nil {
		t.Fatal(err)
	}
	replaceTools(t, h.Session, wait(after))
	if _, err := h.Run("O-1 退款"); err != nil {
		t.Fatal(err)
	}
	ps := h.Prompts()
	if a, b := ps[0].Tools, ps[5].Tools; !reflect.DeepEqual(a, b) {
		t.Errorf("the head of the request was\n%+v\nand is\n%+v", a, b)
	}
	if got := found(ps[1]); !slices.Contains(got, "till.refund") {
		t.Errorf("it found %q", got)
	}
	if got := found(ps[2]); slices.Contains(got, "till.refund") || !slices.Contains(got, "till.list_refunds") {
		t.Errorf("after they were replaced, what it had found is %q", got)
	}
	outs := map[string]string{}
	for _, it := range ps[5].Input {
		outs[it.CallID] = it.Output // the result comes after the call
	}
	if !strings.Contains(outs["c2"], "till.refund is no longer one of your tools") || outs["c4"] != "ran till.request_refund" {
		t.Errorf("the model reads %q", outs)
	}
}

func localStore(t *testing.T) threadstore.Store {
	t.Helper()
	st, err := threadstore.NewLocal(filepath.Join(t.TempDir(), "sessions"), threadstore.LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return st
}
