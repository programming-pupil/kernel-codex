package engine

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestNeedsFollowUp: a call always means another request; with no call,
// only end_turn false does. Most replies from the API send no end_turn.
func TestNeedsFollowUp(t *testing.T) {
	yes, no := true, false
	answer := modeltest.Message("final_answer", "好了。")
	partial := modeltest.Message("partial_answer", "第一个好了。")
	call := modeltest.Call("call_1", "open_box", `{"name":"A"}`)
	tests := []struct {
		name    string
		output  []codexapi.Item
		endTurn *bool
		want    bool
	}{
		{"an answer", []codexapi.Item{answer}, nil, false},
		{"an answer, end_turn true", []codexapi.Item{answer}, &yes, false},
		{"part of an answer, end_turn false", []codexapi.Item{partial}, &no, true},
		{"a call", []codexapi.Item{call}, nil, true},
		{"a call, end_turn true", []codexapi.Item{call}, &yes, true},
		{"an answer and a call", []codexapi.Item{answer, call}, nil, true},
		{"nothing at all", nil, nil, false},
	}
	for _, tt := range tests {
		reply := &codexapi.Response{Output: tt.output, EndTurn: tt.endTurn}
		if got := needsFollowUp(reply); got != tt.want {
			t.Errorf("%s: needsFollowUp = %v, want %v", tt.name, got, tt.want)
		}
	}
}
