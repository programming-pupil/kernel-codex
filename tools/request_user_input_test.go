package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

const whichNotes = `{"questions":[{"id":"which","header":"范围","question":"删哪几条？","options":[` +
	`{"label":"1 和 3（推荐）","description":"都过了日子"},{"label":"只删 1","description":"季度总结还留着"}]}]}`

func askCall(arguments string) codexapi.Item {
	return codexapi.Item{Type: "function_call", CallID: "call_1", Name: "request_user_input", Arguments: arguments}
}

// TestRequestUserInput: the turn gets the questions, under the call's id,
// and the model the answers.
func TestRequestUserInput(t *testing.T) {
	r := tools.MustRegistry(tools.RequestUserInput())
	var id string
	var asked []ask.Question
	ctx := tools.WithTurn(t.Context(), tools.Turn{Ask: func(_ context.Context, callID string, qs []ask.Question) (ask.Answers, error) {
		id, asked = callID, qs
		return ask.Answers{"which": {"只删 1"}}, nil
	}})
	out, ok := r.RunCall(ctx, askCall(whichNotes))
	if want := `{"answers":{"which":{"answers":["只删 1"]}}}`; out != want || !ok {
		t.Errorf("the model reads %q, %v; want %q", out, ok, want)
	}
	want := []ask.Question{{ID: "which", Header: "范围", Question: "删哪几条？", Options: []ask.Option{
		{Label: "1 和 3（推荐）", Description: "都过了日子"}, {Label: "只删 1", Description: "季度总结还留着"}}}}
	if id != "call_1" || !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %s %+v\nwant call_1 %+v", id, asked, want)
	}
}

// TestRequestUserInputNoAnswer: each way a question can end without an
// answer has words of its own for the model, and none reads as a yes. Only
// a call that had nobody to ask is an error.
func TestRequestUserInputNoAnswer(t *testing.T) {
	r := tools.MustRegistry(tools.RequestUserInput())
	for _, c := range []struct {
		name string
		a    ask.Answers
		err  error
		want string
		ok   bool
	}{
		{"skipped", ask.Answers{"which": {}}, nil, "The question was closed without an answer. Go on with what does not depend on the answer; do nothing that cannot be undone on a guess.", true},
		{"no time left", nil, fmt.Errorf("turn 1: %w", &ask.TimeoutError{After: 2 * time.Minute}), "The user did not answer within 2m0s; nobody may be there. Do not ask again.", true},
		{"a message instead", nil, ask.ErrNewInput, "The user did not answer the question, but sent a message instead, which comes next.", true},
		{"stopped", nil, context.Canceled, "No answer came: the turn was stopped while the question was open.", true},
		{"nobody", nil, ask.ErrNobody, "error: nobody can be asked here.", false},
		{"something else", nil, errors.New("the client is gone"), "error: the client is gone", false},
	} {
		ctx := tools.WithTurn(t.Context(), tools.Turn{Ask: func(context.Context, string, []ask.Question) (ask.Answers, error) { return c.a, c.err }})
		if out, ok := r.RunCall(ctx, askCall(whichNotes)); !strings.HasPrefix(out, c.want) || ok != c.ok {
			t.Errorf("%s: the model reads %q, %v; want %q, %v", c.name, out, ok, c.want, c.ok)
		}
	}
	if out, ok := r.RunCall(t.Context(), askCall(whichNotes)); !strings.HasPrefix(out, "error: nobody can be asked here.") || ok {
		t.Errorf("without a turn: %q, %v", out, ok)
	}
}

// TestRequestUserInputRefused: a call that cannot be shown, or whose
// answers could not be told apart, goes back to the model; the user sees
// nothing of it.
func TestRequestUserInputRefused(t *testing.T) {
	r := tools.MustRegistry(tools.RequestUserInput())
	ctx := tools.WithTurn(t.Context(), tools.Turn{Ask: func(context.Context, string, []ask.Question) (ask.Answers, error) {
		t.Error("the user was asked")
		return nil, nil
	}})
	q := func(id, options string) string {
		return fmt.Sprintf(`{"id":%q,"header":"h","question":"?","options":[%s]}`, id, options)
	}
	const option = `{"label":"a","description":"b"}`
	for _, c := range []struct{ args, want string }{
		{`{"questions":[]}`, "error: questions is empty"},
		{`{"questions":[` + q("a", "") + `]}`, `error: question "a" has no options`},
		{`{"questions":[` + q("a", option) + "," + q("a", option) + `]}`, `error: two questions have the id "a"`},
		{`{"question":"删哪几条？"}`, "error: the arguments do not fit the schema of request_user_input:\n"},
	} {
		if out, ok := r.RunCall(ctx, askCall(c.args)); !strings.HasPrefix(out, c.want) || ok {
			t.Errorf("%s:\n got %q, %v\nwant %q", c.args, out, ok, c.want)
		}
	}
}

// TestRequestUserInputRunsAlone: what the model calls after the question
// waits for the answer, and a turn that is stopped waits for the call.
func TestRequestUserInputRunsAlone(t *testing.T) {
	r := tools.MustRegistry(tools.RequestUserInput())
	if r.Parallel("request_user_input") || !r.FinishesOnCancel("request_user_input") {
		t.Errorf("Parallel %v, FinishesOnCancel %v; want false, true", r.Parallel("request_user_input"), r.FinishesOnCancel("request_user_input"))
	}
	var schema any
	if err := json.Unmarshal(r.Specs()[0].Parameters, &schema); err != nil {
		t.Errorf("the schema: %v", err)
	}
}
