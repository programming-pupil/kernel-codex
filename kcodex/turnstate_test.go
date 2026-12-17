package kcodex_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// routed is r with a sticky routing token in its headers.
func routed(r modeltest.Reply, token string) modeltest.Reply {
	r.Header = http.Header{}
	r.Header.Set(codexapi.TurnStateHeader, token)
	return r
}

// TestTurnState: the first request of a turn carries no token; the token
// its reply gave goes with every request after it in the turn, the one
// sent again after a 500 included, and a later reply's replaces nothing;
// the next turn starts with none. As Codex's test of the same
// (core/tests/suite/turn_state.rs). Lesson 30.
func TestTurnState(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Files: map[string]string{"a.txt": "甲"}},
				routed(modeltest.Calls(modeltest.Call("call_1", "read_file", `{"path":"a.txt"}`)), "ts-1"),
				modeltest.Fail(&codexapi.APIError{StatusCode: 500, Type: "server_error", Message: "busy"}),
				routed(modeltest.Answer("读到了：甲。"), "ts-2"),
				modeltest.Answer("好。"))
			if _, err := h.Run("读 a.txt"); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Run("再说一句"); err != nil {
				t.Fatal(err)
			}
			if got, want := h.TurnStates(), []string{"", "ts-1", "ts-1", ""}; !slices.Equal(got, want) {
				t.Errorf("tokens sent %q, want %q", got, want)
			}
		})
	}
}
