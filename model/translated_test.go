package model_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// picky is a server that knows no items of the types in refuses, and says so as OpenAI's does.
func picky(refuses ...string) func(int, model.Prompt) modeltest.Reply {
	return func(_ int, p model.Prompt) modeltest.Reply {
		for i, it := range p.Input {
			if slices.Contains(refuses, it.Type) {
				return modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "invalid_value", Param: fmt.Sprintf("input[%d]", i),
					Message: "Invalid value: '" + it.Type + "'. Supported values are: 'message'."})
			}
		}
		return modeltest.Answer("好")
	}
}

// overChat is Chat as a session has it: what the API has no place for is written another way
// before Chat gets it. Lesson 108.
func overChat(c *codexapi.Client) *model.Translated {
	return &model.Translated{Model: model.Chat{Client: c}, Server: dialect.Knowing(0)}
}

func types(items []codexapi.Item) (out []string) {
	for _, it := range items {
		out = append(out, it.Type)
	}
	return out
}

func far() model.Prompt {
	call := modeltest.CustomCall("c1", "exec", "x")
	return model.Prompt{Model: "m", Reasoning: &codexapi.Reasoning{Effort: "low", Summary: "auto"},
		Input: []codexapi.Item{codexapi.UserMessage("一"), codexapi.ConfigurationUpdate("high"), call, codexapi.ToolOutput(call, "好了")}}
}

// TestTranslatedLearns: the server names one kind after another, and each request goes again
// without that kind; the next one goes right the first time.
func TestTranslatedLearns(t *testing.T) {
	m := modeltest.NewFunc(t, picky("configuration_update", "custom_tool_call"))
	var learned []string
	server := dialect.Knowing(0)
	server.Learned = func(k dialect.Set, n int, _ error) { learned = append(learned, fmt.Sprint(n, " ", k)) }
	tr := &model.Translated{Model: m, Server: server}
	p := far()
	before, _ := json.Marshal(p.Input)
	for range 2 {
		s, err := tr.Stream(t.Context(), p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := model.Collect(s); err != nil {
			t.Fatal(err)
		}
	}
	sent := m.Prompts()
	want := [][]string{
		{"message", "configuration_update", "custom_tool_call", "custom_tool_call_output"},
		{"message", "custom_tool_call", "custom_tool_call_output"},
		{"message", "function_call", "function_call_output"},
		{"message", "function_call", "function_call_output"},
	}
	var got [][]string
	for _, p := range sent {
		got = append(got, types(p.Input))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
	if e := sent[3].Reasoning; e.Effort != "high" || e.Summary != "auto" || p.Reasoning.Effort != "low" {
		t.Errorf("the request asks for %+v; the session's own is %+v", e, p.Reasoning)
	}
	if after, _ := json.Marshal(p.Input); string(after) != string(before) {
		t.Errorf("the history was changed: %s", after)
	}
	if !slices.Equal(learned, []string{"1 effort_updates", "1 custom_tools"}) {
		t.Errorf("learned %q", learned)
	}
}

// TestTranslatedStops: a server that goes on complaining of what is not there any more, or of
// what nothing can be done about, is not asked again.
func TestTranslatedStops(t *testing.T) {
	bad := &codexapi.APIError{StatusCode: 400, Message: `input[1]: unknown input item type: "configuration_update"`}
	short := &codexapi.APIError{StatusCode: 400, Code: "string_above_max_length", Param: "input[1].call_id", Message: "too long"} // of any, of ours too
	other := &codexapi.APIError{StatusCode: 400, Code: "invalid_value", Param: "model", Message: "no"}
	for _, tt := range []struct {
		says error
		n    int
	}{{bad, 2}, {short, 2}, {other, 1}} {
		m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
			if n > 5 { // it would go on for ever
				return modeltest.Answer("好")
			}
			return modeltest.Fail(tt.says)
		})
		_, err := (&model.Translated{Model: m, Server: dialect.Knowing(0)}).Stream(t.Context(), far())
		if !errors.Is(err, tt.says) || len(m.Prompts()) != tt.n {
			t.Errorf("%v after %d requests, want %v after %d", err, len(m.Prompts()), tt.says, tt.n)
		}
	}
}

// inStream is a Model that refuses the first request in its stream, as one over a WebSocket is
// refused.
type inStream struct {
	model.Model
	n     int
	err   error
	after *int
}

func (m *inStream) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	s, err := m.Model.Stream(ctx, p)
	if m.n++; m.n == 1 {
		return refused{s, m.err, m.after}, err
	}
	return s, err
}

// refused is a reply that ends with err, after the first after events of Stream.
type refused struct {
	model.Stream
	err   error
	after *int
}

func (r refused) Recv() (codexapi.Event, error) {
	if r.after == nil || *r.after == 0 {
		return nil, r.err
	}
	*r.after--
	return r.Stream.Recv()
}

// TestTranslatedInStream: refused in the stream, the request goes again all the same, and
// whoever reads the reply does not notice. Once the reply has begun it does not.
func TestTranslatedInStream(t *testing.T) {
	says := &codexapi.StreamError{Event: "error", Code: "invalid_value", Param: "input[1]", Message: "Invalid value: 'configuration_update'."}
	m := modeltest.New(t, modeltest.Answer("没人读到"), modeltest.Answer("好"))
	s, err := (&model.Translated{Model: &inStream{Model: m, err: says}, Server: dialect.Knowing(0)}).Stream(t.Context(), far())
	if err != nil {
		t.Fatal(err)
	}
	if r, err := model.Collect(s); err != nil || r.OutputText() != "好" {
		t.Errorf("the reply is %+v, %v", r, err)
	}
	if n := len(m.Prompts()); n != 2 {
		t.Fatalf("%d requests", n)
	}
	if got := types(m.Prompts()[1].Input); slices.Contains(got, "configuration_update") {
		t.Errorf("sent again: %v", got)
	}

	late, one := modeltest.New(t, modeltest.Items(modeltest.Message("", "半"), modeltest.Message("", "句"))), 2 // created, and the first of them
	s, err = (&model.Translated{Model: &inStream{Model: late, err: says, after: &one}, Server: dialect.Knowing(0)}).Stream(t.Context(), far())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := model.Collect(s); !errors.Is(err, says) || len(late.Prompts()) != 1 {
		t.Errorf("%v after %d requests", err, len(late.Prompts()))
	}
}

// TestTranslatedAside: what the server says of a request beside the others holds for them.
func TestTranslatedAside(t *testing.T) {
	m := modeltest.NewFunc(t, picky("custom_tool_call"))
	tr := &model.Translated{Model: m, Server: dialect.Knowing(0)}
	side, done := model.Aside(tr)
	defer done()
	for _, m := range []model.Model{side, tr} {
		s, err := m.Stream(t.Context(), far())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := model.Collect(s); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(m.Prompts()); n != 3 {
		t.Errorf("%d requests, want one refused and two taken", n)
	}
}

// fallsBack is a Model that has another way to its server.
type fallsBack struct {
	model.Model
	n int
}

func (m *fallsBack) FallBack() bool { m.n++; return m.n == 1 }

// TestTranslatedFallsBack: whether there is another way is for the Model to say.
func TestTranslatedFallsBack(t *testing.T) {
	m := &fallsBack{Model: modeltest.New(t)}
	tr := &model.Translated{Model: m, Server: dialect.Knowing(0)}
	if !tr.FallBack() || tr.FallBack() || m.n != 2 {
		t.Errorf("asked %d times", m.n)
	}
	if (&model.Translated{Model: m.Model, Server: dialect.Knowing(0)}).FallBack() {
		t.Error("one without another way falls back")
	}
}

// TestTranslatedReply: what the model calls comes back as the session's own, each event of it,
// and the pieces of a function's arguments are no pieces of a custom tool's text.
func TestTranslatedReply(t *testing.T) {
	refund, exec := modeltest.Call("c1", "orders__refund", `{"id":"1"}`), modeltest.Call("c2", "exec", `{"input":"盘点()"}`)
	events := []codexapi.Event{codexapi.Created{ResponseID: "r"}}
	for _, it := range []codexapi.Item{refund, exec} {
		begun := it
		begun.Arguments = ""
		events = append(events, codexapi.OutputItemAdded{Item: begun}, codexapi.FunctionCallArgumentsDelta{ItemID: it.ID, Delta: it.Arguments}, codexapi.OutputItemDone{Item: it})
	}
	m := modeltest.New(t, modeltest.Reply{Events: append(events, codexapi.Completed{ResponseID: "r"})})
	tr := &model.Translated{Model: m, Server: dialect.Knowing(dialect.Namespaces | dialect.CustomTools)}
	s, err := tr.Stream(t.Context(), model.Prompt{Input: []codexapi.Item{codexapi.UserMessage("一")}, Tools: []codexapi.Tool{
		codexapi.NamespaceTool("orders", "", codexapi.FunctionTool("refund", "", nil)), codexapi.CustomTool("exec", "", nil)}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for {
		ev, err := s.Recv()
		if err != nil {
			break
		}
		switch e := ev.(type) {
		case codexapi.OutputItemAdded:
			got = append(got, "added "+e.Item.Type+" "+e.Item.QualifiedName())
		case codexapi.OutputItemDone:
			got = append(got, "done "+e.Item.Type+" "+e.Item.QualifiedName()+" "+e.Item.CallInput())
		case codexapi.FunctionCallArgumentsDelta:
			got = append(got, "piece "+e.Delta)
		}
	}
	want := []string{"added function_call orders.refund", `piece {"id":"1"}`, `done function_call orders.refund {"id":"1"}`,
		"added custom_tool_call exec", "done custom_tool_call exec 盘点()"}
	if !slices.Equal(got, want) {
		t.Errorf("heard %q\nwant  %q", got, want)
	}
}

// TestTranslatedChat: a conversation from a Responses server goes on over Chat Completions, on a
// server that holds each message to the rules there: all of it, in words it knows.
func TestTranslatedChat(t *testing.T) {
	srv := apitest.New(t, modeltest.Calls(modeltest.Call("c9", "orders__refund", `{"id":"2"}`)))
	srv.Chat()
	refund := modeltest.Call("c1", "refund", `{"id":"1"}`)
	refund.Namespace = "orders"
	patch := modeltest.CustomCall("c2", "apply_patch", "x")
	tr := overChat(&codexapi.Client{BaseURL: srv.URL(), APIKey: "test"})
	s, err := tr.Stream(t.Context(), model.Prompt{Model: "m", Tools: []codexapi.Tool{codexapi.NamespaceTool("orders", "", codexapi.FunctionTool("refund", "", nil))},
		Input: []codexapi.Item{codexapi.UserMessage("一"), codexapi.ConfigurationUpdate("high"), refund, modeltest.Search("q"), patch,
			codexapi.ToolOutput(refund, "R-1"), codexapi.ToolOutput(patch, "ok"), codexapi.UserMessage("再退一单")}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := model.Collect(s)
	if err != nil || len(r.Output) != 1 || r.Output[0].QualifiedName() != "orders.refund" {
		t.Fatalf("the reply is %+v, %v", r, err)
	}
	req := srv.ChatRequests()[0]
	var calls []string
	for _, c := range req.Messages[1].ToolCalls {
		calls = append(calls, c.Function.Name)
	}
	if !slices.Equal(calls, []string{"orders__refund", "web_search", "apply_patch"}) || len(req.Messages) != 6 || req.ReasoningEffort != "high" {
		t.Errorf("sent %d messages, calls %q, effort %q", len(req.Messages), calls, req.ReasoningEffort)
	}
}
