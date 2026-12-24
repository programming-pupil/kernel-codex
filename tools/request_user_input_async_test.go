package tools

import (
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

func asyncCall(arguments string) codexapi.Item {
	return codexapi.Item{Type: "function_call", CallID: "call_1", Name: "request_user_input_async", Arguments: arguments}
}

// TestRequestUserInputAsync: the call is over once the question is out,
// and the same questions, ids and all, can be read back from it.
func TestRequestUserInputAsync(t *testing.T) {
	r := MustRegistry(RequestUserInputAsync())
	var got []ask.Posted
	ctx := WithTurn(t.Context(), Turn{Post: func(callID string, qs []ask.Posted) {
		if callID != "call_1" {
			t.Errorf("posted for call %q", callID)
		}
		got = append(got, qs...)
	}})
	call := asyncCall(`{"questions":[{"title":"删哪几条？","options":["1 和 3","只删 1"]},{"title":"以后留几天？"}]}`)
	out, ok := r.RunCall(ctx, call)
	if !ok || out != `{"accepted":true}` {
		t.Fatalf("%v, %s", ok, out)
	}
	want := []ask.Posted{
		{ID: `["request_user_input_async","call_1",0]`, Title: "删哪几条？", Options: []string{"1 和 3", "只删 1"}},
		{ID: `["request_user_input_async","call_1",1]`, Title: "以后留几天？"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("posted %+v\nwant %+v", got, want)
	}
	if back := PostedBy(call, out); !reflect.DeepEqual(back, want) {
		t.Errorf("read back %+v\nwant %+v", back, want)
	}
	if !r.Parallel(call.Name) || !r.FinishesOnCancel(call.Name) {
		t.Errorf("Parallel %v, FinishesOnCancel %v; want both", r.Parallel(call.Name), r.FinishesOnCancel(call.Name))
	}
}

// TestRequestUserInputAsyncRefused: what cannot be shown is not, and the
// model reads what is wrong with it. The first arguments are what
// gpt-6-luna wrote when it had both question tools.
func TestRequestUserInputAsyncRefused(t *testing.T) {
	r := MustRegistry(RequestUserInputAsync())
	posted := 0
	for _, tt := range []struct{ arguments, want string }{
		{`{"questions":[{"title":"过期判定","options":["按 date"],"question":"按什么规则删？"}]}`, "error: the arguments do not fit the schema of request_user_input_async:\n"},
		{`{"questions":[]}`, "error: questions must not be empty"},
		{`{"questions":[{"title":" "}]}`, "error: question titles must not be empty"},
	} {
		ctx := WithTurn(t.Context(), Turn{Post: func(string, []ask.Posted) { posted++ }})
		out, ok := r.RunCall(ctx, asyncCall(tt.arguments))
		if ok || !strings.HasPrefix(out, tt.want) {
			t.Errorf("%s: %v, %s\nwant %s", tt.arguments, ok, out, tt.want)
		}
		if qs := PostedBy(asyncCall(tt.arguments), out); qs != nil {
			t.Errorf("%s: read back %+v; it was refused", tt.arguments, qs)
		}
	}
	good := asyncCall(`{"questions":[{"title":"删吗？"}]}`)
	if out, ok := r.RunCall(t.Context(), good); ok || !strings.HasPrefix(out, "error: nobody can be asked here. ") {
		t.Errorf("nobody to ask: %v, %s", ok, out)
	}
	if posted != 0 {
		t.Errorf("%d calls posted something", posted)
	}
	other := good
	other.Name = "ask_team"
	if qs := PostedBy(other, `{"accepted":true}`); qs != nil {
		t.Errorf("another tool's call: read back %+v", qs)
	}
}

// TestWithMessage: the entry's words in place of the tool's, "" among
// them; bad parameters leave the tool its own.
func TestWithMessage(t *testing.T) {
	own := requestUserInputAsyncSpec
	text := func(s string) *string { return &s }
	for _, tt := range []struct {
		name              string
		m                 *models.ToolMessage
		description, args string
		err               string
	}{
		{"nothing", nil, own.Description, string(own.Parameters), ""},
		{"a message with nothing in it", &models.ToolMessage{}, own.Description, string(own.Parameters), ""},
		{"a description", &models.ToolMessage{Description: text("Ask.")}, "Ask.", string(own.Parameters), ""},
		{"none wanted", &models.ToolMessage{Description: text("")}, "", string(own.Parameters), ""},
		{"parameters", &models.ToolMessage{Parameters: text(`{"type":"object"}`)}, own.Description, `{"type":"object"}`, ""},
		{"not JSON", &models.ToolMessage{Description: text("Ask."), Parameters: text(`{`)}, "Ask.", string(own.Parameters), "the parameters for request_user_input_async: unexpected end of JSON input"},
		{"not an object's", &models.ToolMessage{Description: text("Ask."), Parameters: text(`{"type":"array"}`)}, "Ask.", string(own.Parameters), `the parameters for request_user_input_async: "type" is not "object"`},
		{"properties of nothing", &models.ToolMessage{Parameters: text(`{"type":"object","properties":{"a":1}}`)}, own.Description, string(own.Parameters), "the parameters for request_user_input_async: json: cannot unmarshal number"},
		{"not an object", &models.ToolMessage{Parameters: text(`"x"`)}, own.Description, string(own.Parameters), "the parameters for request_user_input_async: json: cannot unmarshal string"},
	} {
		got, err := WithMessage(own, tt.m)
		if got.Description != tt.description || string(got.Parameters) != tt.args {
			t.Errorf("%s: %q, %s", tt.name, got.Description, got.Parameters)
		}
		if (err == nil) != (tt.err == "") || err != nil && !strings.HasPrefix(err.Error(), tt.err) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.err)
		}
	}
}
