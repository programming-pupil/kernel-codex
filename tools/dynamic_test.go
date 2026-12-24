package tools_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/tools"
)

const refundSchema = `{"type":"object","properties":{"order_id":{"type":"string"},"amount":{"type":"number"}},"required":["order_id","amount"]}`

func till() dynamic.Tool {
	return dynamic.Namespace("till", "The till", dynamic.Function("refund", "Pays money back", refundSchema))
}

func refund(arguments string) codexapi.Item {
	return codexapi.Item{Type: "function_call", CallID: "call_1", Namespace: "till", Name: "refund", Arguments: arguments}
}

func hostRegistry(t *testing.T, ts ...dynamic.Tool) *tools.Registry {
	t.Helper()
	out, err := tools.Dynamic(ts, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tools.MustRegistry(out...)
}

// TestDynamic: the model gets the host's tool as the host describes it,
// its call goes to the host whole, and what the host says is its result.
func TestDynamic(t *testing.T) {
	r := hostRegistry(t, till())
	want := codexapi.NamespaceTool("till", "The till", codexapi.Tool{Type: "function", Name: "refund", Description: "Pays money back", Parameters: []byte(refundSchema)})
	if got := r.Specs(); len(got) != 1 || got[0].Name != "till" || got[0].Description != "The till" ||
		len(got[0].Tools) != 1 || got[0].Tools[0].Name != "refund" || got[0].Tools[0].Strict {
		t.Errorf("the model gets %+v\nwant %+v", got, want)
	}
	if !r.Parallel("till.refund") || !r.FinishesOnCancel("till.refund") {
		t.Error("till.refund: want it to run alongside others, and to finish its calls itself")
	}
	var id string
	var got dynamic.Call
	ctx := tools.WithTurn(t.Context(), tools.Turn{Dynamic: func(_ context.Context, callID string, c dynamic.Call) (dynamic.Result, error) {
		id, got = callID, c
		return dynamic.Result{Result: codexapi.Result{Text: "R-7001"}}, nil
	}})
	out, ok := r.RunOutput(ctx, refund(`{"order_id":"O-1","amount":35}`))
	if out.Text != "R-7001" || !ok {
		t.Errorf("the model reads %+v, %v", out, ok)
	}
	if id != "call_1" || got.String() != "till.refund" || got.Namespace != "till" || string(got.Arguments) != `{"order_id":"O-1","amount":35}` {
		t.Errorf("the host gets %s %+v", id, got)
	}
}

// TestDynamicPictures: a result may hold pictures, and gets through whole.
func TestDynamicPictures(t *testing.T) {
	parts := []codexapi.ContentPart{codexapi.TextPart("收据"), codexapi.ImagePart("data:image/png;base64,AA==")}
	ctx := tools.WithTurn(t.Context(), tools.Turn{Dynamic: func(context.Context, string, dynamic.Call) (dynamic.Result, error) {
		return dynamic.Result{Result: codexapi.Result{Parts: parts}}, nil
	}})
	if out, ok := hostRegistry(t, till()).RunOutput(ctx, refund(`{"order_id":"O-1","amount":35}`)); !ok || !reflect.DeepEqual(out.Parts, parts) {
		t.Errorf("the model reads %+v, %v", out, ok)
	}
}

// TestDynamicWrongArguments: a call that does not fit the tool's schema
// comes back to the model, and the host never hears of it.
func TestDynamicWrongArguments(t *testing.T) {
	ctx := tools.WithTurn(t.Context(), tools.Turn{Dynamic: func(_ context.Context, _ string, c dynamic.Call) (dynamic.Result, error) {
		t.Errorf("the host got %s", c.Arguments)
		return dynamic.Result{}, nil
	}})
	r := hostRegistry(t, till())
	for _, args := range []string{`{"order_id":"O-1"}`, `{"order_id":"O-1","amount":"35"}`, `{"order_id"`, ``, `[]`} {
		if out, ok := r.RunCall(ctx, refund(args)); ok || !strings.HasPrefix(out, "error: ") {
			t.Errorf("%q: the model reads %q, %v", args, out, ok)
		}
	}
}

// TestDynamicNoResult: what the model reads when the host says nothing, or
// that it failed. Only where the host never had the call does it read that
// nothing was done.
func TestDynamicNoResult(t *testing.T) {
	const look = " It may have been done, in whole or in part: find out before you call it again."
	r := hostRegistry(t, till())
	for _, c := range []struct {
		name string
		r    dynamic.Result
		err  error
		want string
	}{
		{"failed", dynamic.Result{Failed: true, Result: codexapi.Result{Text: "no order O-1"}}, nil, "error: no order O-1"},
		{"failed, no reason", dynamic.Result{Failed: true}, nil, "error: till.refund failed, and did not say why"},
		{"no time left", dynamic.Result{}, &dynamic.TimeoutError{After: 2 * time.Minute}, "error: till.refund was called, and gave no result within 2m0s." + look},
		{"stopped", dynamic.Result{}, context.Canceled, "error: till.refund was called, and the turn was stopped before it gave a result." + look},
		{"stopped before it was sent", dynamic.Result{}, fmt.Errorf("%w: %w", dynamic.ErrNotSent, context.Canceled), "error: the turn was stopped before till.refund was called: nothing was done"},
		{"not sent", dynamic.Result{}, fmt.Errorf("%w: twice", dynamic.ErrNotSent), "error: till.refund was not called: the call was not sent: twice"},
		{"nobody", dynamic.Result{}, dynamic.ErrNobody, "error: till.refund was not called: nobody here runs the tools of a host"},
		{"something else", dynamic.Result{}, errors.New("the line is dead"), "error: till.refund was called, and gave no result: the line is dead." + look},
	} {
		ctx := tools.WithTurn(t.Context(), tools.Turn{Dynamic: func(context.Context, string, dynamic.Call) (dynamic.Result, error) { return c.r, c.err }})
		if out, ok := r.RunCall(ctx, refund(`{"order_id":"O-1","amount":35}`)); ok || out != c.want {
			t.Errorf("%s: the model reads %q, %v\nwant %q", c.name, out, ok, c.want)
		}
	}
	if out, ok := r.RunCall(t.Context(), refund(`{"order_id":"O-1","amount":35}`)); ok || !strings.Contains(out, "nobody here runs") {
		t.Errorf("no host: the model reads %q, %v", out, ok)
	}
}

// TestDynamicRefused: all that is wrong with a list is said at once, a
// line for each tool, and the ones nothing is wrong with are there.
func TestDynamicRefused(t *testing.T) {
	ok := func(name string) dynamic.Tool { return dynamic.Function(name, "", refundSchema) }
	got, err := tools.Dynamic([]dynamic.Tool{
		ok("open_drawer"),
		ok("exec_command"),
		dynamic.Function("sum", "", `{"type":"array"}`),
		dynamic.Function("either", "", `{"anyOf":[{"type":"object"},{"type":"object"}]}`),
		dynamic.Function("none", "", ``),
		ok("open_drawer"),
		dynamic.Namespace("web", "", ok("get")),
		dynamic.Namespace("till", "", ok("refund"), ok("exec_command"), ok("refund")),
		dynamic.Namespace("stock", "", ok("count")),
		dynamic.Namespace("stock", "", ok("move")),
	}, func(namespace, name string) bool { return namespace == "" && name == "exec_command" })
	want := []string{
		"dynamic tool web: the name is reserved",
		"dynamic tool stock: two namespaces of this name",
		"dynamic tool exec_command: the name is taken by a tool that is here already",
		`dynamic tool sum: its schema: at the root, type is "array", not "object"`,
		`dynamic tool either: its schema: at the root, type is missing, not "object"`,
		"dynamic tool none: its schema: ",
		"dynamic tool open_drawer: two tools of this name",
		"dynamic tool till.refund: two tools of this name",
	}
	var lines []string
	if err != nil {
		lines = strings.Split(err.Error(), "\n")
	}
	if len(lines) != len(want) {
		t.Fatalf("%d lines, want %d:\n%v", len(lines), len(want), err)
	}
	for i := range want {
		if !strings.HasPrefix(lines[i], want[i]) {
			t.Errorf("line %d: %q\nwant    %q", i, lines[i], want[i])
		}
	}
	var names []string
	for _, tool := range got {
		names = append(names, tool.Spec().QualifiedNames()...)
	}
	if want := []string{"open_drawer", "till.refund", "till.exec_command"}; !reflect.DeepEqual(names, want) {
		t.Errorf("usable: %v, want %v", names, want)
	}
}

// TestDynamicDeferred: the host says which of its tools may wait; and a
// schema too long to send is checked whole all the same.
func TestDynamicDeferred(t *testing.T) {
	late := dynamic.Function("history", "", refundSchema)
	late.DeferLoading = true
	r := hostRegistry(t, dynamic.Namespace("till", "", dynamic.Function("refund", "", refundSchema), late))
	fns := r.Specs()[0].Tools
	if len(fns) != 2 || fns[0].DeferLoading || !fns[1].DeferLoading {
		t.Errorf("%+v: want history alone deferred", fns)
	}
	long := `{"type":"object","properties":{"note":{"type":"string","description":"` + strings.Repeat("long ", 1200) + `","enum":["a","b"]}}}`
	r = hostRegistry(t, dynamic.Function("note", "", long))
	if spec := r.Specs()[0]; len(spec.Parameters) >= len(long) || len(spec.FullParameters) == 0 {
		t.Errorf("sent %d bytes of %d, the whole kept: %v", len(spec.Parameters), len(long), len(spec.FullParameters) > 0)
	}
	out, ok := r.RunCall(t.Context(), codexapi.Item{Type: "function_call", CallID: "call_1", Name: "note", Arguments: `{"note":"c"}`})
	if ok || !strings.Contains(out, "do not fit the schema of note") {
		t.Errorf("the model reads %q, %v", out, ok)
	}
}
