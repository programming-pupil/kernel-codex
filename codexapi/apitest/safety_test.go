package apitest_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 36: the fake server says what the safety checks say, as
// response.metadata events, over HTTP and over a WebSocket, and the
// client reads back what it was given.
func TestSafetyNotesReplies(t *testing.T) {
	notes := []codexapi.Event{
		codexapi.VerificationRecommended{Programs: []string{codexapi.TrustedAccessForCyber}},
		codexapi.SafetyBuffering{UseCases: []string{"cyber"}, Reasons: []string{"user_risk"}, FasterModel: "gpt-fast"},
		codexapi.SafetyBuffering{UseCases: []string{"cyber"}, Reasons: []string{"user_risk"}},
	}
	reply := modeltest.Answer("hi")
	reply.Events = append(append([]codexapi.Event(nil), notes...), reply.Events...)
	s := apitest.New(t, reply, reply)
	c := wsClient(s)
	req := codexapi.ResponsesRequest{Model: "gpt-6-luna"}
	said := func(st model.Stream) []codexapi.Event {
		t.Helper()
		var got []codexapi.Event
		for {
			ev, err := st.Recv()
			if err != nil {
				return got
			}
			switch ev.(type) {
			case codexapi.VerificationRecommended, codexapi.SafetyBuffering:
				got = append(got, ev)
			}
		}
	}

	st, err := c.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := said(st); !reflect.DeepEqual(got, notes) {
		t.Errorf("over HTTP: %+v", got)
	}
	st, err = connect(t, c).Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := said(st); !reflect.DeepEqual(got, notes) {
		t.Errorf("over a WebSocket: %+v", got)
	}
}
