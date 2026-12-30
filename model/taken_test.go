package model_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
)

func TestNotTaken(t *testing.T) {
	status := func(code int) error { return fmt.Errorf("request 1: %w", &codexapi.APIError{StatusCode: code}) }
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"400", status(400), true},
		{"429", status(429), true},
		{"500", status(500), true},
		{"503", status(503), true},
		{"408", status(408), false},
		{"502", status(502), false},
		{"504", status(504), false},
		{"no connection", &url.Error{Op: "Post", Err: &net.OpError{Op: "dial", Err: errors.New("refused")}}, true},
		{"the connection broke", &url.Error{Op: "Post", Err: errors.New("EOF")}, false},
		{"too large for a message", &codexapi.MessageTooLargeError{}, true},
		{"stopped", context.Canceled, false},
		{"a stream cut short", model.ErrStreamClosed, false},
	} {
		if got := model.NotTaken(tt.err); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

// noToken is an Auth that has none.
type noToken struct{ countingAuth }

func (*noToken) Token(context.Context) (string, error) { return "", errors.New("log in first") }

// TestNotTakenYet: what goes wrong before the request does, whatever it is: a
// 504 to the handshake is of a server that has not been asked anything.
func TestNotTakenYet(t *testing.T) {
	s := apitest.New(t)
	s.RefuseWebsocket(&codexapi.APIError{StatusCode: 504})
	c := &codexapi.Client{BaseURL: s.URL(), APIKey: "test"}
	if _, err := (&model.WebSocket{Client: c}).Stream(t.Context(), model.Prompt{Model: "m"}); !model.NotTaken(err) {
		t.Errorf("the handshake: %v is taken for a request sent", err)
	}
	c = &codexapi.Client{BaseURL: s.URL(), Auth: &noToken{}}
	for _, m := range []model.Model{model.Streaming{Client: c}, &model.WebSocket{Client: c}} {
		if _, err := m.Stream(t.Context(), model.Prompt{Model: "m"}); !model.NotTaken(err) {
			t.Errorf("%T with no token: %v is taken for a request sent", m, err)
		}
	}
}
