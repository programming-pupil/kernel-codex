package apitest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestSearchWithoutTheTool: over HTTP and over a WebSocket, a request with
// a search of the server's in its input, and not the tool, starts well and
// ends with an error in the stream; with the tool, it gets the reply. The
// first uses no reply of the script. Lesson 63.
func TestSearchWithoutTheTool(t *testing.T) {
	for name, over := range map[string]func(*codexapi.Client) model.Model{
		"HTTP": func(c *codexapi.Client) model.Model { return model.Streaming{Client: c} },
		"WebSocket": func(c *codexapi.Client) model.Model {
			m := &model.WebSocket{Client: c}
			t.Cleanup(func() { _ = m.Close() })
			return m
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := apitest.New(t, modeltest.Answer("ok"))
			m := over(&codexapi.Client{BaseURL: s.URL(), APIKey: "test", IdleTimeout: 2 * time.Second})
			p := model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi"), modeltest.Search("q")}}
			for _, tools := range [][]codexapi.Tool{nil, {codexapi.HostedWebSearch(codexapi.WebSearch{})}} {
				p.Tools = tools
				st, err := m.Stream(context.Background(), p)
				if err != nil {
					t.Fatal(err)
				}
				_, err = model.Collect(st)
				var se *codexapi.StreamError
				if tools == nil && (!errors.As(err, &se) || se.Event != "error" || se.Message != "response protection is unavailable") {
					t.Errorf("without the tool: %v", err)
				}
				if tools != nil && err != nil {
					t.Errorf("with it: %v", err)
				}
			}
		})
	}
}
