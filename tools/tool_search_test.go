package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// sayer is a tool called name that answers with its own name.
func sayer(name, description string) tools.Tool {
	spec := codexapi.Tool{Type: "function", Name: name, Description: description, Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
	return tools.New(spec, func(context.Context, struct{}) (string, error) { return name, nil })
}

// TestDeferred: a deferred tool says so in its description, each function
// of a namespace for itself, whichever is put around which, and is
// otherwise the tool it was.
func TestDeferred(t *testing.T) {
	ping := tools.Parallel(tools.FinishOnCancel(sayer("ping", "p")))
	inside := tools.Namespaced("a", "A.", tools.Deferred(ping)...)
	outside := tools.Deferred(tools.Namespaced("b", "B.", ping)...)
	r := tools.MustRegistry(append(append(inside, outside...),
		sayer("read", "r"), tools.Deferred(ping)[0], tools.Namespaced("a", "", sayer("stay", "s"))[0])...)
	var got []string
	for _, spec := range r.Specs() {
		if spec.Type != "namespace" {
			got = append(got, fmt.Sprintf("%s %v", spec.Name, spec.DeferLoading))
			continue
		}
		if spec.DeferLoading {
			t.Errorf("namespace %s is marked: the API has no such field there", spec.Name)
		}
		for _, fn := range spec.Tools {
			got = append(got, fmt.Sprintf("%s.%s %v", spec.Name, fn.Name, fn.DeferLoading))
		}
	}
	if want := "a.ping true, a.stay false, b.ping true, read false, ping true"; strings.Join(got, ", ") != want {
		t.Errorf("specs: %s\nwant   %s", strings.Join(got, ", "), want)
	}
	for _, name := range []string{"a.ping", "b.ping", "ping"} {
		if !r.Parallel(name) || !r.FinishesOnCancel(name) {
			t.Errorf("%s: Parallel %v, FinishesOnCancel %v, want both", name, r.Parallel(name), r.FinishesOnCancel(name))
		}
	}
	if ping.Spec().DeferLoading {
		t.Error("the tool itself was marked")
	}
}

// deferredTools are what the searches below look in.
func deferredTools() []codexapi.Tool {
	ts := tools.Namespaced("billing", "Money.", sayer("refund", "Give money back."), sayer("invoice", "Send a bill."))
	for i := range 30 {
		ts = append(ts, tools.Namespaced("parcels", "Parcels.", sayer(fmt.Sprintf("parcel_%d", i), "A parcel."))...)
	}
	return tools.MustRegistry(ts...).Specs()
}

// TestToolSearch: what a call gives the model, and what it gives whoever
// watches.
func TestToolSearch(t *testing.T) {
	r := tools.MustRegistry(tools.ToolSearch())
	ctx := tools.WithTurn(t.Context(), tools.Turn{Deferred: deferredTools()})
	for _, tc := range []struct {
		name, arguments string
		found           int // tools for the model
		ok              bool
		says            string // the beginning of what a person reads
	}{
		{"found", `{"query":"refund"}`, 1, true, "1 tool: billing.refund"},
		{"by default", `{"query":"parcel"}`, 8, true, "8 tools: parcels.parcel_0, "},
		{"a limit", `{"query":"parcel","limit":3}`, 3, true, "3 tools: parcels.parcel_0, parcels.parcel_1, parcels.parcel_2"},
		{"a limit like 2.0", `{"query":"parcel","limit":2.0}`, 2, true, "2 tools: "},
		{"limit 0", `{"query":"parcel","limit":0}`, 8, true, "8 tools: "},
		{"limit -1", `{"query":"parcel","limit":-1}`, 8, true, "8 tools: "},
		{"too many", `{"query":"parcel","limit":1e300}`, 20, true, "20 tools: "},
		{"nothing fits", `{"query":"weather"}`, 0, true, "none of 32 tools fits"},
		{"no query", `{"query":"  "}`, 0, false, "error: the query is empty"},
		{"no query at all", `{}`, 0, false, "error: the arguments do not fit the schema of tool_search:"},
		{"not a query", `{"query":["parcel"]}`, 0, false, "error: the arguments do not fit the schema of tool_search:"},
		{"no JSON", `{"query":`, 0, false, "error: arguments are not valid JSON"},
	} {
		call := modeltest.ToolSearchCall("call_1", tc.arguments)
		out, ok := r.RunOutput(ctx, call)
		if ok != tc.ok || !strings.HasPrefix(out.String(), tc.says) {
			t.Errorf("%s: %v, %q, want %v, %q…", tc.name, ok, out, tc.ok, tc.says)
		}
		n := 0
		for _, spec := range codexapi.ToolResult(call, out).LoadedTools() {
			for _, fn := range spec.Tools {
				n++
				if !fn.DeferLoading {
					t.Errorf("%s: %s.%s is not marked defer_loading", tc.name, spec.Name, fn.Name)
				}
			}
		}
		if n != tc.found {
			t.Errorf("%s: the model gets %d tools, want %d", tc.name, n, tc.found)
		}
	}
	if !r.Parallel("tool_search") {
		t.Error("two searches do not run at once")
	}
	if out, ok := r.RunOutput(t.Context(), modeltest.ToolSearchCall("call_1", `{"query":"refund"}`)); ok || !strings.HasPrefix(out.Text, "error: there are no tools to look for") {
		t.Errorf("with nothing deferred: %v, %q", ok, out)
	}
}

// TestToolSearchKind: tool_search called as a function, by a server that
// does not know it, and another tool's name in a search's place, are
// answered with words, not run.
func TestToolSearchKind(t *testing.T) {
	r := tools.MustRegistry(tools.ToolSearch())
	ctx := tools.WithTurn(t.Context(), tools.Turn{Deferred: deferredTools()})
	call := modeltest.Call("call_1", "tool_search", `{"query":"refund"}`)
	if out, ok := r.RunOutput(ctx, call); ok || out.Text != "error: tool_search was called as a function_call, which it is not" {
		t.Errorf("as a function: %v, %q", ok, out)
	}
	mine := tools.MustRegistry(sayer("tool_search", "The program's own."))
	if out, ok := mine.RunOutput(ctx, modeltest.ToolSearchCall("call_1", `{}`)); ok || out.Text != "error: tool_search was called as a tool_search_call, which it is not" {
		t.Errorf("a function of the name: %v, %q", ok, out)
	}
	if _, err := tools.NewRegistry(tools.ToolSearch(), sayer("tool_search", "")); err == nil {
		t.Error("two tools called tool_search")
	}
}

// TestDeferredRuns: a deferred tool runs whether or not the model looked
// for it first.
func TestDeferredRuns(t *testing.T) {
	r := tools.MustRegistry(tools.Deferred(tools.Namespaced("billing", "", sayer("refund", ""))...)...)
	call := modeltest.Call("call_1", "refund", `{}`)
	call.Namespace = "billing"
	if out, ok := r.RunOutput(t.Context(), call); !ok || out.Text != "refund" {
		t.Errorf("%v, %q", ok, out)
	}
}
