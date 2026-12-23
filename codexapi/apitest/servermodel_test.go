package apitest_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 36: the fakes say which model wrote the reply the ways the server
// does, and the client reads it the same from each: a Reply's header, a
// ServerModel among its events, the WebSocket handshake.
func TestServerModelReplies(t *testing.T) {
	models := func(st model.Stream) []string {
		t.Helper()
		var got []string
		for {
			ev, err := st.Recv()
			if err != nil {
				return got
			}
			if m, ok := ev.(codexapi.ServerModel); ok {
				got = append(got, m.Model)
			}
		}
	}
	reply := modeltest.Answer("hi")
	reply.Header = http.Header{codexapi.ServerModelHeader: {"gpt-5.6-luna"}}
	inEvents := modeltest.Reply{Events: append([]codexapi.Event{codexapi.ServerModel{Model: "gpt-5.6-sol"}},
		modeltest.Answer("hi").Events...)}
	s := apitest.New(t, reply, inEvents, reply)
	s.ModelInHandshake("gpt-6-luna")
	c := wsClient(s)
	req := codexapi.ResponsesRequest{Model: "gpt-6-luna"}

	st, err := c.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := models(st); !slices.Equal(got, []string{"gpt-5.6-luna"}) {
		t.Errorf("header over HTTP: %q", got)
	}
	st, err = c.Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := models(st); !slices.Equal(got, []string{"gpt-5.6-sol"}) {
		t.Errorf("event over HTTP: %q", got)
	}
	st, err = connect(t, c).Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := models(st); !slices.Equal(got, []string{"gpt-6-luna", "gpt-5.6-luna"}) {
		t.Errorf("over a WebSocket: %q, want the handshake's, then the reply's", got)
	}

	ms, err := modeltest.New(t, reply).Stream(context.Background(),
		model.Prompt{Model: "gpt-6-luna", Input: []codexapi.Item{codexapi.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := models(ms); !slices.Equal(got, []string{"gpt-5.6-luna"}) {
		t.Errorf("modeltest: %q", got)
	}
}
