package model_test

import (
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 37: a Prompt's AccessProgram goes to the server as
// access_programs.cyber; none goes as none.
func TestAccessProgramSent(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("1"), modeltest.Answer("2"))
	m := &model.Streaming{Client: &codexapi.Client{BaseURL: s.URL(), APIKey: "test"}}
	in := []codexapi.Item{codexapi.UserMessage("hi")}
	send(t, m, model.Prompt{Model: "m", Input: in, AccessProgram: codexapi.ProgramDaybreakBlue})
	send(t, m, model.Prompt{Model: "m", Input: in})
	var got []string
	for _, r := range s.Requests() {
		got = append(got, r.AccessProgram)
	}
	if want := []string{"daybreak_blue", ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("access programs %q, want %q", got, want)
	}
}

// TestWebSocketCarriesOnAcrossPrograms: over a WebSocket, a request that
// asks for another access program, or none, still carries on from the
// last reply: the program is checked for each reply, and has nothing to do
// with the input, as in Codex. Each request says its own.
func TestWebSocketCarriesOnAcrossPrograms(t *testing.T) {
	call := func(id string) codexapi.Item { return modeltest.Call(id, "read_file", `{"path":"a"}`) }
	s := apitest.New(t, modeltest.Calls(call("call_1")), modeltest.Calls(call("call_2")), modeltest.Answer("42"))
	m := wsModel(t, s)
	in := []codexapi.Item{codexapi.UserMessage("read a")}
	var input []codexapi.Item
	input = append(input, in...)
	for i, program := range []string{codexapi.ProgramDaybreakBlue, codexapi.ProgramStandard, ""} {
		out := send(t, m, model.Prompt{Model: "m", Input: input, AccessProgram: program})
		input = append(input, out...)
		if i < 2 {
			input = append(input, codexapi.FunctionCallOutput(out[0].CallID, "42"))
		}
	}
	if got, want := wire(s), []onWire{{1, false, 1}, {1, true, 1}, {1, true, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("over the wire %+v, want %+v", got, want)
	}
	var got []string
	for _, r := range s.Requests() {
		if !r.Handshake {
			got = append(got, r.AccessProgram)
		}
	}
	if want := []string{"daybreak_blue", "standard", ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("access programs %q, want %q", got, want)
	}
}
