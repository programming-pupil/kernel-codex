package kcodex_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 85: the tools are told of in the conversation.

// toldTools is what p's input says of the tools, in the order it does: the names
// of those it gives, and "no " with each that is gone.
func toldTools(t *testing.T, p model.Prompt) []string {
	t.Helper()
	var out []string
	for i, it := range p.Input {
		if it.Type == "additional_tools" {
			one := p
			one.Tools, one.Input, one.Declared = nil, []codexapi.Item{it}, false
			out = append(out, strings.Join(given(t, one), " "))
			continue
		}
		for _, k := range []fragment.Kind{fragment.RemovedTools, fragment.RemovedNamespaces} {
			for body := range fragment.Said(p.Input[i:i+1], k) {
				for l := range strings.Lines(body) {
					if name, ok := strings.CutPrefix(l, "- "); ok {
						out = append(out, "no "+strings.TrimSpace(name))
					}
				}
			}
		}
	}
	return out
}

func wantTools(t *testing.T, when string, p model.Prompt, want ...string) {
	t.Helper()
	if got := toldTools(t, p); !slices.Equal(got, want) {
		t.Errorf("%s: it reads of %q, want %q", when, got, want)
	}
}

// TestDeclaredReplaced, at both layers: with no feature set, the model reads of
// the tools in the conversation; of the ones the program puts in their place
// too, after the call that did it. With the feature off, or on a model that has
// its tools elsewhere, it reads nothing of them there.
func TestDeclaredReplaced(t *testing.T) {
	for _, l := range kcodextest.Layers {
		for _, tt := range []struct {
			name string
			set  func(*kcodex.Config)
			want []string
		}{
			{"as it comes", func(c *kcodex.Config) { c.ModelName = "gpt-6-luna" },
				[]string{"update_plan till.refund till.list_refunds", "till.request_refund", "no till.refund"}},
			{"feature off", func(c *kcodex.Config) { c.ModelName, c.Features = "gpt-6-luna", toolsAtHead }, nil},
			{"gpt-5.5", func(c *kcodex.Config) { c.ModelName = "gpt-5.5" }, nil},
		} {
			h := kcodextest.NewWith(t, atTill(ranIt, func(o *kcodextest.Options) {
				o.Layer = l
				tt.set(&o.Config)
			}), modeltest.Answer("在。"), tillCall("c1", "request_refund"), modeltest.Answer("交上去了。"))
			if _, err := h.Run("在吗"); err != nil {
				t.Fatal(err)
			}
			replaceTools(t, h.Session, stillOpen())
			if _, err := h.Run("O-1 退款"); err != nil {
				t.Fatal(err)
			}
			ps := h.Prompts()
			for i, n := range []int{1, 3, 3} {
				want := tt.want
				if want != nil {
					want = want[:n]
				}
				if l == kcodextest.HTTP && tt.name == "feature off" {
					continue // Responses Lite has them in an item all the same, the first of each request
				}
				wantTools(t, l.String()+", "+tt.name, ps[i], want...)
			}
			if out := lastOutput(h); out != "ran till.request_refund" {
				t.Errorf("%s, %s: the new tool answers %q", l, tt.name, out)
			}
		}
	}
}

// stillOpen is till with refund replaced by request_refund, and the rest as it
// was.
func stillOpen() kcodex.DynamicTool {
	ns := till()
	ns.Tools[0] = kcodex.DynamicFunction("request_refund", "Asks the manager.", orderSchema)
	return ns
}

// TestDeclaredTakenBack: a turn that is dropped takes with it what the model was
// told in it. What the program has is not what the model reads any more, and it
// is told again.
func TestDeclaredTakenBack(t *testing.T) {
	eachStore(t, func(t *testing.T, st threadstore.Store) {
		m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
		a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: st, RunDynamicTool: ranIt})
		if err != nil {
			t.Fatal(err)
		}
		s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{till()}})
		if err != nil {
			t.Fatal(err)
		}
		say(t, s, "在吗")
		replaceTools(t, s, stillOpen())
		say(t, s, "O-1 退款")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		back, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = back.Close() })
		replaceTools(t, back, closed())
		say(t, back, "O-2 退款")
		ps := m.Prompts()
		wantTools(t, "before", ps[1], "till.refund till.list_refunds", "till.request_refund", "no till.refund")
		wantTools(t, "taken back", ps[2], "till.refund till.list_refunds", "till.request_refund", "no till.refund")
		if !reflect.DeepEqual(ps[2].Input[:len(ps[0].Input)], ps[0].Input) {
			t.Error("taken back, the request does not begin as the first did")
		}
	})
}

// TestDeclaredSuspended: a turn that was suspended goes on in a process whose
// program has other tools. Its next request says so, after what the user said.
func TestDeclaredSuspended(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("读完了。").Hold(0, g), modeltest.Answer("读完了。"))
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: threadstore.NewMemory(nil), Tools: []kcodex.Tool{kcodex.UpdatePlan()}}
	suspended(t, cfg, g, func(c *kcodex.Config) { c.Tools = []kcodex.Tool{kcodex.Sleep()} }, kcodex.Input{kcodex.InputText("把图纸读一遍")})
	p := m.Prompts()[1]
	wantTools(t, "going on", p, "update_plan", "clock.sleep", "no functions.update_plan")
	if it := p.Input[1]; it.Role != "user" || it.Content[0].Text != "把图纸读一遍" {
		t.Errorf("second in the request: %+v", it)
	}
}
