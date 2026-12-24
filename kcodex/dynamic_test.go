package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 66: tools of the program's own, for one session.

const mayBeDone = " It may have been done, in whole or in part: find out before you call it again."

const orderSchema = `{"type":"object","properties":{"order_id":{"type":"string"}},"required":["order_id"]}`

// till is a host's tools: a namespace of two.
func till() kcodex.DynamicTool {
	return kcodex.DynamicNamespace("till", "The till.",
		kcodex.DynamicFunction("refund", "Pays money back.", orderSchema), kcodex.DynamicFunction("list_refunds", "Refunds paid.", orderSchema))
}

func tillCall(id, name string) modeltest.Reply {
	c := modeltest.Call(id, name, `{"order_id":"O-1"}`)
	c.Namespace = "till"
	return modeltest.Calls(c)
}

type runDynamic = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error)

// atTill is a session with till's tools, which run runs.
func atTill(run runDynamic, more func(*kcodextest.Options)) kcodextest.Options {
	o := kcodextest.Options{Config: kcodex.Config{Tools: []kcodex.Tool{kcodex.UpdatePlan()}, RunDynamicTool: run},
		Start: kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}}}
	if more != nil {
		more(&o)
	}
	return o
}

// TestDynamicTools, at both layers: the model has the program's tools
// after the Agent's; its call gets to the program, with where it comes
// from, and what the program returns to the model.
func TestDynamicTools(t *testing.T) {
	for _, l := range kcodextest.Layers {
		var got kcodex.DynamicToolCall
		h := kcodextest.NewWith(t, atTill(func(_ context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			got = c
			return kcodex.ToolResult{Text: "R-7001"}, nil
		}, func(o *kcodextest.Options) { o.Layer = l }), tillCall("c1", "refund"), modeltest.Answer("退了。"))
		if _, err := h.Run("O-1 退款"); err != nil {
			t.Fatal(err)
		}
		if names, want := given(t, h.Prompts()[0]), []string{"update_plan", "till.refund", "till.list_refunds"}; !slices.Equal(names, want) {
			t.Errorf("%s: the model has %q, want %q", l, names, want)
		}
		if got.SessionID != h.Session.ID() || got.TurnID != "1" || got.CallID != "c1" || got.Namespace != "till" || got.Name != "refund" ||
			got.String() != "till.refund" || string(got.Arguments) != `{"order_id":"O-1"}` {
			t.Errorf("%s: the program gets %+v", l, got)
		}
		if out := lastOutput(h); out != "R-7001" {
			t.Errorf("%s: the model reads %q", l, out)
		}
	}
}

// TestDynamicToolsOneSession: the tools are those of the session they were
// given to. The others of the Agent do not have them, and what the caller
// does with its list afterwards is its own affair.
func TestDynamicToolsOneSession(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("1"), modeltest.Answer("2"), modeltest.Answer("3"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Tools: []kcodex.Tool{kcodex.UpdatePlan()},
		RunDynamicTool: func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			return kcodex.ToolResult{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		ts   []kcodex.DynamicTool
		want []string
	}{
		{[]kcodex.DynamicTool{till()}, []string{"update_plan", "till.refund", "till.list_refunds"}},
		{nil, []string{"update_plan"}},
		{[]kcodex.DynamicTool{kcodex.DynamicFunction("count", "", orderSchema)}, []string{"update_plan", "count"}},
	} {
		s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: c.ts})
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range c.ts {
			if tool.Tools = append(tool.Tools[:0], kcodex.DynamicTool{}); len(tool.InputSchema) > 0 {
				tool.InputSchema[0] = '!'
			}
		}
		if _, err := s.Run(t.Context(), "在吗", nil); err != nil {
			t.Fatal(err)
		}
		if got := given(t, m.Prompts()[i]); !slices.Equal(got, c.want) {
			t.Errorf("session %d has %q, want %q", i+1, got, c.want)
		}
		if _, err := tools.Dynamic(s.DynamicTools(), nil); err != nil || len(s.DynamicTools()) != len(c.ts) {
			t.Errorf("session %d: DynamicTools has %d, want %d: %v", i+1, len(s.DynamicTools()), len(c.ts), err)
		}
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}
	if n := len(a.ToolSpecs()); n != 1 {
		t.Errorf("the Agent has %d tools, want 1", n)
	}
}

// TestStartWithRefused: a list that cannot be is an error, all of it in
// one, and no session.
func TestStartWithRefused(t *testing.T) {
	cfg := kcodex.Config{Model: modeltest.New(t), ModelName: "fake", Tools: []kcodex.Tool{kcodex.UpdatePlan()}}
	start := func(ts ...kcodex.DynamicTool) string {
		t.Helper()
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: ts})
		if err == nil || s != nil || len(a.Sessions()) != 0 {
			t.Fatalf("StartWith = %v, %v, with %d sessions; want an error, and none", s, err, len(a.Sessions()))
		}
		return err.Error()
	}
	if got, want := start(till()), "kcodex: StartWith: DynamicTools, and no Config.RunDynamicTool to run them"; got != want {
		t.Errorf("%q\nwant %q", got, want)
	}
	cfg.RunDynamicTool = func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		return kcodex.ToolResult{}, nil
	}
	want := "kcodex: StartWith:\n" +
		"dynamic tool update_plan: the name is taken by a tool that is here already\n" +
		"dynamic tool tool_search: the name is taken by a tool that is here already\n" +
		"dynamic tool till refund: only letters, digits, _ and - in a name"
	if got := start(kcodex.DynamicFunction("update_plan", "", orderSchema), till(),
		kcodex.DynamicFunction("tool_search", "", orderSchema), kcodex.DynamicFunction("till refund", "", orderSchema)); got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
	cfg.DynamicToolTimeout = -1
	if _, err := kcodex.New(cfg); err == nil {
		t.Error("a negative DynamicToolTimeout: no error")
	}
}

// TestDynamicToolFails: what goes wrong at the program's is the model's to
// read, as with any tool, and the turn goes on.
func TestDynamicToolFails(t *testing.T) {
	for _, c := range []struct {
		name string
		run  runDynamic
		want string
	}{
		{"an error", func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			return kcodex.ToolResult{}, errors.New("no order O-1")
		}, "error: no order O-1"},
		{"a panic", func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) { panic("no drawer") }, "error: till.refund panicked: no drawer"},
	} {
		h := kcodextest.NewWith(t, atTill(c.run, nil), tillCall("c1", "refund"), modeltest.Answer("没退成。"))
		if _, err := h.Run("O-1 退款"); err != nil {
			t.Fatal(err)
		}
		if out := lastOutput(h); out != c.want {
			t.Errorf("%s: the model reads %q, want %q", c.name, out, c.want)
		}
	}
}

// warnings are the messages of the Warning events of a Run.
type warnings struct {
	mu  sync.Mutex
	all []string
}

func (w *warnings) on(ev kcodex.Event) {
	if ev, ok := ev.(kcodex.Warning); ok {
		w.mu.Lock()
		w.all = append(w.all, ev.Message)
		w.mu.Unlock()
	}
}

// TestDynamicToolTimeout: the program does not return. The turn goes on
// without it, and the model reads that the tool may have done its work,
// whatever the program makes of being told to stop. One that is done after
// all, while the turn still runs, leaves a warning.
func TestDynamicToolTimeout(t *testing.T) {
	const late = "Config.RunDynamicTool: till.refund is done, but nobody waits for it any more: the model was told that it may have been"
	for _, c := range []struct {
		name string
		end  func(ctx context.Context) (kcodex.ToolResult, error)
		want []string
	}{
		{"heeds ctx", func(ctx context.Context) (kcodex.ToolResult, error) {
			<-ctx.Done()
			return kcodex.ToolResult{}, ctx.Err()
		}, nil},
		{"does not", func(context.Context) (kcodex.ToolResult, error) {
			time.Sleep(3 * time.Minute)
			return kcodex.ToolResult{Text: "R-7001"}, nil
		}, []string{late}},
	} {
		synctest.Test(t, func(t *testing.T) {
			g := modeltest.NewGate() // the second reply takes five minutes
			go func() { time.Sleep(5 * time.Minute); g.Open() }()
			began := time.Now()
			h := kcodextest.NewWith(t, atTill(func(ctx context.Context, _ kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
				if d, ok := ctx.Deadline(); !ok || d.Sub(began) != 2*time.Minute {
					t.Errorf("the deadline: %v, %v; want 2m from now", d.Sub(began), ok)
				}
				return c.end(ctx)
			}, func(o *kcodextest.Options) { o.Config.DynamicToolTimeout = 2 * time.Minute }),
				tillCall("c1", "refund"), modeltest.Answer("没等到，先查一下。").Hold(0, g))
			var w warnings
			if _, err := h.Session.Run(t.Context(), "O-1 退款", w.on); err != nil {
				t.Fatal(err)
			}
			if out, want := lastOutput(h), "error: till.refund was called, and gave no result within 2m0s."+mayBeDone; out != want {
				t.Errorf("%s: the model reads %q\nwant %q", c.name, out, want)
			}
			if !slices.Equal(w.all, c.want) {
				t.Errorf("%s: warnings %q, want %q", c.name, w.all, c.want)
			}
		})
	}
}

// TestDynamicToolInterrupted: Run's ctx ends while the program is at it:
// so does the call's, and Run returns without waiting for the program. The
// next request says that the refund may have been paid.
func TestDynamicToolInterrupted(t *testing.T) {
	for _, heeds := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			h := kcodextest.NewWith(t, atTill(func(callCtx context.Context, _ kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
				cancel()
				<-callCtx.Done()
				if heeds {
					return kcodex.ToolResult{}, callCtx.Err()
				}
				time.Sleep(time.Minute)
				return kcodex.ToolResult{Text: "R-7001"}, nil
			}, nil), tillCall("c1", "refund"), modeltest.Answer("先查一下。"))
			began := time.Now()
			if _, err := h.Session.Run(ctx, "O-1 退款", nil); !errors.Is(err, kcodex.ErrInterrupted) {
				t.Errorf("Run: %v, want ErrInterrupted", err)
			}
			if took := time.Since(began); took != 0 {
				t.Errorf("Run waited %v for the program", took)
			}
			if _, err := h.Run("接着办"); err != nil {
				t.Fatal(err)
			}
			if out, want := lastOutput(h), "error: till.refund was called, and the turn was stopped before it gave a result."+mayBeDone; out != want {
				t.Errorf("heeds ctx %v: the model reads %q\nwant %q", heeds, out, want)
			}
			time.Sleep(2 * time.Minute) // the program's goroutine is done, too
		})
	}
}

// TestDynamicToolsSideBySide: the program has the calls of one reply all
// at once: each of these waits for the other.
func TestDynamicToolsSideBySide(t *testing.T) {
	both := make(chan string, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	c1, c2 := modeltest.Call("c1", "refund", `{"order_id":"O-1"}`), modeltest.Call("c2", "refund", `{"order_id":"O-2"}`)
	c1.Namespace, c2.Namespace = "till", "till"
	h := kcodextest.NewWith(t, atTill(func(_ context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		both <- c.CallID
		wg.Done()
		wg.Wait()
		return kcodex.ToolResult{Text: "done " + c.CallID}, nil
	}, nil), modeltest.Calls(c1, c2), modeltest.Answer("都退了。"))
	if _, err := h.Run("O-1、O-2 都退"); err != nil {
		t.Fatal(err)
	}
	input := h.Prompts()[1].Input
	if a, b := input[len(input)-2], input[len(input)-1]; a.Output != "done c1" || b.Output != "done c2" {
		t.Errorf("the results: %q, %q", a.Output, b.Output)
	}
}

// TestDynamicToolsDeferred: tools the program marks so are left out of the
// requests, found, and called, as the Agent's own are (Lesson 65).
func TestDynamicToolsDeferred(t *testing.T) {
	ns := till()
	ns.Tools[0].DeferLoading, ns.Tools[1].DeferLoading = true, true
	h := kcodextest.NewWith(t, atTill(func(_ context.Context, c kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		return kcodex.ToolResult{Text: "ran " + c.String()}, nil
	}, func(o *kcodextest.Options) {
		o.Config.ModelName, o.Config.ToolSearchFrom, o.Start.DynamicTools = "gpt-6-luna", 1, []kcodex.DynamicTool{ns}
	}), modeltest.Calls(lookForRefund("c1")), tillCall("c2", "refund"), modeltest.Answer("退了。"))
	if _, err := h.Run("O-1 退款"); err != nil {
		t.Fatal(err)
	}
	ps := h.Prompts()
	if got := given(t, ps[0]); !slices.Equal(got, []string{"update_plan", "tool_search"}) {
		t.Errorf("the model has %q", got)
	}
	if got := found(ps[1]); !slices.Contains(got, "till.refund") {
		t.Errorf("it found %q", got)
	}
	if out := lastOutput(h); out != "ran till.refund" {
		t.Errorf("the model reads %q", out)
	}
}

// TestDynamicToolNobody: a tool of tools.Dynamic among Config.Tools, and
// no RunDynamicTool: the call does not hold the turn up, and the model is
// not told that something may have been done.
func TestDynamicToolNobody(t *testing.T) {
	ts, err := tools.Dynamic([]kcodex.DynamicTool{till()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := kcodextest.NewWith(t, kcodextest.Options{Config: kcodex.Config{Tools: ts}}, tillCall("c1", "refund"), modeltest.Answer("没人退。"))
	if _, err := h.Run("O-1 退款"); err != nil {
		t.Fatal(err)
	}
	if out := lastOutput(h); out != "error: nobody here runs the tools of a host" {
		t.Errorf("the model reads %q", out)
	}
}

// TestDynamicToolPictures: a result may hold pictures.
func TestDynamicToolPictures(t *testing.T) {
	h := kcodextest.NewWith(t, atTill(func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		return kcodex.ToolResult{Parts: []kcodex.ContentPart{kcodex.TextPart("收据"), kcodex.ImagePart(gray(t, 1, 1))}}, nil
	}, func(o *kcodextest.Options) { o.Config.ModelName = "gpt-6-luna" }), tillCall("c1", "refund"), modeltest.Answer("退了。"))
	if _, err := h.Run("O-1 退款"); err != nil {
		t.Fatal(err)
	}
	input := h.Prompts()[1].Input
	parts := input[len(input)-1].Result().Parts
	var kinds []string
	for _, p := range parts {
		kinds = append(kinds, p.Type)
	}
	if !reflect.DeepEqual(kinds, []string{"input_text", "input_image"}) {
		b, _ := json.Marshal(parts)
		t.Errorf("the model gets %s", strings.TrimSpace(string(b)))
	}
}
