package kcodex_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 71: a model that has exec alone, and all its tools in it.

// scriptCall is the model running script, the way each kind of model does.
func scriptCall(model, callID, script string) codexapi.Item {
	if model == "fake" {
		return modeltest.Call(callID, "exec", `{"code":`+quoted(script)+`}`)
	}
	return modeltest.CustomCall(callID, "exec", script)
}

// TestCodeModeOnly: each request has exec and nothing else. A script looks
// for a tool exec did not tell of; the next one calls it, and one exec did
// tell of. A model without tool_search can do that too: it is not asked to
// know anything but scripts. The model may also call a tool by itself, as
// one that goes on with another's history does: that runs as ever.
func TestCodeModeOnly(t *testing.T) {
	for _, l := range kcodextest.Layers {
		for _, model := range []string{"gpt-5.5", "gpt-6-luna", "fake"} {
			t.Run(l.String()+" "+model, func(t *testing.T) {
				s := &shop{}
				h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{ModelName: model,
					Tools: append(s.tools(), kcodex.CodeMode()), ToolSearchFrom: 1, ToolMode: kcodex.ToolModeCodeModeOnly}},
					modeltest.Calls(scriptCall(model, "call_1", `text(await tools.tool_search({query: "give money back"}))`)),
					modeltest.Calls(scriptCall(model, "call_2", `text(await tools.billing__create_refund({order_id: "O-1"})); text(await tools.note({}))`)),
					modeltest.Calls(modeltest.Call("call_3", "note", `{}`)),
					modeltest.Answer("退了。"))
				if _, err := h.Run("O-1 退款"); err != nil {
					t.Fatal(err)
				}
				if want := []string{"create_refund", "note", "note"}; !slices.Equal(s.ran, want) {
					t.Errorf("ran %q, want %q", s.ran, want)
				}
				var outs []string
				for _, p := range h.Prompts() {
					if got := given(t, p); !slices.Equal(got, []string{"exec"}) {
						t.Errorf("a request has the tools %q", got)
					}
					outs = append(outs, p.Input[len(p.Input)-1].Output)
				}
				if want := `{"tools":[{"name":"billing__create_refund","description":"// Give money back.\ntools.billing__create_refund(args?: { order_id?: string }): string"}]}`; !strings.HasSuffix(outs[1], "\nOutput:\n"+want) {
					t.Errorf("of the search, the model reads\n%s", outs[1])
				}
				if !strings.HasSuffix(outs[2], "\nOutput:\ncreate_refund: ok\nnote: ok") || outs[3] != "note: ok" {
					t.Errorf("the model reads %q, %q", outs[2], outs[3])
				}
				exec := execOf(t, h.Prompts()[0].Tools, h.Prompts()[0].Input)
				for _, want := range []string{"\n// Write something down.\ntools.note(args?: { order_id?: string }): string\n",
					"There are 4 more tools, from the sources below. ", "\n// - billing: Invoices and refunds.\n", "\ntools.tool_search(args: { limit?: "} {
					if !strings.Contains(exec.Description, want) {
						t.Errorf("exec does not say %q:\n%s", want, exec.Description)
					}
				}
				if !strings.Contains(h.Timeline(), "tool call_1 > tool_search done (call_1-1): 1 tool: billing.create_refund") {
					t.Errorf("the events do not tell of the search:\n%s", h.Timeline())
				}
			})
		}
	}
}

// TestToolModes: what a request has in each mode, of the same tools.
func TestToolModes(t *testing.T) {
	s := &shop{}
	ts := append(s.tools(), kcodex.CodeMode())
	ts = append(ts, kcodex.DirectOnly(kcodex.Deferred(s.tool("pay", "Pay a bill."))...)...)
	for _, tc := range []struct {
		mode   string
		choice *kcodex.ToolChoice
		want   string
		later  int
	}{
		{"", nil, "note exec tool_search", 5},
		{kcodex.ToolModeCodeMode, nil, "note exec tool_search", 5},
		{kcodex.ToolModeDirect, nil, "note tool_search", 5},
		{kcodex.ToolModeCodeModeOnly, nil, "exec pay", 4}, // no script may call pay, so none would have to find it
		{kcodex.ToolModeCodeModeOnly, &kcodex.ToolChoice{Function: "note"}, "note exec pay", 4},
	} {
		a, err := kcodex.New(kcodex.Config{ModelName: "gpt-5.5", APIKey: "test", Tools: ts, ToolSearchFrom: 1, ToolMode: tc.mode, ToolChoice: tc.choice})
		if err != nil {
			t.Fatal(err)
		}
		specs, err := a.ToolsFor("gpt-5.5")
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, spec := range specs {
			names = append(names, spec.QualifiedNames()...)
		}
		if got := strings.Join(names, " "); got != tc.want {
			t.Errorf("mode %q: %s, want %s", tc.mode, got, tc.want)
		}
		if got := toolCount(a.DeferredFor("gpt-5.5")); got != tc.later {
			t.Errorf("mode %q: %d to look for, want %d", tc.mode, got, tc.later)
		}
	}
	for _, cfg := range []kcodex.Config{
		{ToolMode: kcodex.ToolModeCodeMode, Tools: ts[:1]}, {ToolMode: kcodex.ToolModeCodeModeOnly}, {ToolMode: "scripts", Tools: ts},
	} {
		cfg.ModelName, cfg.APIKey = "gpt-5.5", "test"
		if _, err := kcodex.New(cfg); err == nil || !strings.Contains(err.Error(), "Config.ToolMode is ") {
			t.Errorf("%s: %v", cfg.ToolMode, err)
		}
	}
}

func toolCount(ts []kcodex.ToolSpec) (n int) {
	for _, t := range ts {
		n += len(t.QualifiedNames())
	}
	return n
}

// TestCodeModeOnlyToolsReplaced: the host puts other tools in place while a
// script runs. exec's own description is another in the next request, and
// so are the tools of the next script; the one that runs has those that the
// model wrote it for.
func TestCodeModeOnlyToolsReplaced(t *testing.T) {
	var h *kcodextest.Harness
	run := func(ctx context.Context, _ kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
		return kcodex.ToolResult{Text: "ok"}, h.Session.ReplaceDynamicTools(ctx, []kcodex.DynamicTool{kcodex.DynamicFunction("count", "Count the till.", orderSchema)})
	}
	h = kcodextest.NewWith(t, atTill(run, func(o *kcodextest.Options) {
		o.Config.Tools = []kcodex.Tool{kcodex.CodeMode()}
		o.Config.ToolMode = kcodex.ToolModeCodeModeOnly
	}),
		modeltest.Calls(scriptCall("fake", "c1", `await tools.till__refund({order_id: 'O-1'}); text(Object.keys(tools)); text(ALL_TOOLS.length)`)),
		modeltest.Calls(scriptCall("fake", "c2", `text(Object.keys(tools)); await tools.till__refund({order_id: 'O-1'})`)), modeltest.Answer("一单。"))
	if _, err := h.Run("O-1 退款"); err != nil {
		t.Fatal(err)
	}
	ps := h.Prompts()
	for i, want := range []string{"tools.till__refund(", "tools.count(", "tools.count("} {
		if got := execOf(t, ps[i].Tools, ps[i].Input).Description; !strings.Contains(got, want) || strings.Contains(got, "tools.count(") == strings.Contains(got, "tools.till__") {
			t.Errorf("request %d: exec says\n%s", i+1, got)
		}
	}
	if out := ps[1].Input[len(ps[1].Input)-1].Output; !strings.HasSuffix(out, "\nOutput:\n[\"till__refund\",\"till__list_refunds\"]\n2") {
		t.Errorf("of the first script, the model reads %q", out)
	}
	if out := lastOutput(h); !strings.Contains(out, "[\"count\"]\nScript error:\nTypeError: Object has no member 'till__refund'\n    at ") || !strings.HasSuffix(out, "\nThere is no tools.till__refund. Like it: tools.count.") {
		t.Errorf("of the second, %q", out)
	}
}

// TestToolModeOfModel: with nothing said, the model's entry in the catalog
// says how it gets its tools, and a session that goes from one model to the
// other goes from one way to the other. The history stays as it is: what
// the one called by itself, and what the other called in a script. Only
// what a search found is left out for the model that has no tool_search,
// and is there again for the one that has.
func TestToolModeOfModel(t *testing.T) {
	for _, l := range kcodextest.Layers {
		s := &shop{}
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{ModelName: "gpt-5.5",
			Tools: append(s.tools(), kcodex.CodeMode()), ToolSearchFrom: 1}},
			modeltest.Calls(lookForRefund("call_1")), modeltest.Calls(refundCall("call_2")), modeltest.Answer("退了。"),
			modeltest.Calls(scriptCall("gpt-6-luna", "call_3", `text(await tools.note({}))`)), modeltest.Answer("记了。"),
			modeltest.Answer("是。"))
		for _, turn := range []struct{ model, input string }{{"gpt-5.5", "O-1 退款"}, {"gpt-6-luna", "记一笔"}, {"gpt-5.5", "都好了？"}} {
			if _, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: &turn.model}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Run(turn.input); err != nil {
				t.Fatal(err)
			}
		}
		if want := []string{"create_refund", "note"}; !slices.Equal(s.ran, want) {
			t.Errorf("%s: ran %q, want %q", l, s.ran, want)
		}
		beside := []string{"note", "exec", "tool_search"}
		for i, want := range [][]string{beside, beside, beside, {"exec"}, {"exec"}, beside} {
			p := h.Prompts()[i]
			if got := given(t, p); !slices.Equal(got, want) {
				t.Errorf("%s: request %d has the tools %q, want %q", l, i+1, got, want)
			}
			var calls []string
			for _, it := range p.Input {
				if it.IsToolCall() {
					calls = append(calls, it.CallID)
				}
			}
			if want := []string{"", "call_1", "call_1 call_2", "call_2", "call_2 call_3", "call_1 call_2 call_3"}[i]; strings.Join(calls, " ") != want {
				t.Errorf("%s: request %d has the calls %q, want %s", l, i+1, calls, want)
			}
		}
	}
}
