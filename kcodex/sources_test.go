package kcodex_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 84: where the tools come from that the model has to look for.

// looked is a namespace of the program's own, of one tool the model has to
// look for.
func looked(name string) kcodex.DynamicTool {
	f := kcodex.DynamicFunction("list_"+name, "Lists.", orderSchema)
	f.DeferLoading = true
	return kcodex.DynamicNamespace(name, "The "+name+".", f)
}

// toldSources are the sources each <tools> message of p names, in the order
// they came.
func toldSources(p model.Prompt) []string {
	var all []string
	for _, it := range p.Input {
		if it.Type != "message" || !strings.HasPrefix(it.Content[0].Text, "<tools>") {
			continue
		}
		var names []string
		for line := range strings.Lines(it.Content[0].Text) {
			if line == "None.\n" {
				names = append(names, "none")
			}
			if name, ok := strings.CutPrefix(line, "- "); ok {
				name, _, _ = strings.Cut(name, ":")
				names = append(names, name)
			}
		}
		all = append(all, strings.Join(names, " "))
	}
	return all
}

// TestSourcesTold: the program changes its tools between two turns, and while
// one runs; the session is resumed and forked. The model is told once each
// time the sources are others, before the next request, and the head of the
// requests is as it was.
func TestSourcesTold(t *testing.T) {
	call := modeltest.Call("c1", "list_kitchen", `{"order_id":"O-1"}`)
	call.Namespace = "kitchen"
	ok := modeltest.Answer("好。")
	m := modeltest.New(t, ok, ok, modeltest.Calls(modeltest.ToolSearchCall("s1", `{"query":"list kitchen"}`)), modeltest.Calls(call), ok, ok, ok)
	var s *kcodex.Session
	cfg := kcodex.Config{Model: m, ModelName: "gpt-5.5", ToolSearchFrom: 1, Store: threadstore.NewMemory(nil),
		RunDynamicTool: func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			replaceTools(t, s, looked("cellar"))
			return kcodex.ToolResult{Text: "鱼"}, nil
		}}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if s, err = a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{looked("kitchen")}}); err != nil {
		t.Fatal(err)
	}
	turn := func(what string, sources ...string) {
		t.Helper()
		say(t, s, "接着来")
		ps := m.Prompts()
		last := ps[len(ps)-1]
		if got := toldSources(last); !slices.Equal(got, sources) {
			t.Errorf("%s: told of %q, want %q", what, got, sources)
		}
		if a, b := ps[0].Tools, last.Tools; !reflect.DeepEqual(a, b) {
			t.Errorf("%s: the tools at the head were\n%+v\nand are\n%+v", what, a, b)
		}
	}
	turn("the first turn", "kitchen")
	replaceTools(t, s, looked("kitchen"), looked("bar"))
	turn("one more", "kitchen", "bar kitchen")
	turn("others, while the turn ran", "kitchen", "bar kitchen", "cellar")
	if got := toldSources(m.Prompts()[3]); !slices.Equal(got, []string{"kitchen", "bar kitchen"}) {
		t.Errorf("before the call that changed them: told of %q", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = a.ResumeID(t.Context(), s.ID()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	turn("resumed", "kitchen", "bar kitchen", "cellar")
	replaceTools(t, s, looked("cellar"), looked("bar"))
	turn("and changed", "kitchen", "bar kitchen", "cellar", "bar cellar")
}

// TestSourcesInTheDescription: with the feature off, the description of
// tool_search says where the tools come from, and nothing else does.
func TestSourcesInTheDescription(t *testing.T) {
	m := always(t)
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-5.5", ToolSearchFrom: 1, Features: map[string]bool{"deferred_tool_world_state": false},
		RunDynamicTool: func(context.Context, kcodex.DynamicToolCall) (kcodex.ToolResult, error) {
			return kcodex.ToolResult{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.StartWith(t.Context(), kcodex.StartOptions{DynamicTools: []kcodex.DynamicTool{looked("kitchen")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "在吗？")
	p := m.Prompts()[0]
	if got := toldSources(p); len(got) > 0 {
		t.Errorf("told of %q", got)
	}
	if !slices.ContainsFunc(p.Tools, func(ts codexapi.Tool) bool {
		return ts.Type == codexapi.ToolSearchTool && strings.Contains(ts.Description, "- kitchen: The kitchen.")
	}) {
		t.Errorf("no tool_search that says where the tools come from: %+v", p.Tools)
	}
}
