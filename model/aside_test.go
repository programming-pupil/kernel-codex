package model_test

import (
	"reflect"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAside: a request sent beside the conversation's, over a WebSocket or over HTTP if there is
// that, and the conversation's next one carries on from its own last, on its own connection.
// Sent as the others are, it would have taken that away. Lesson 104.
func TestAside(t *testing.T) {
	for name, tt := range map[string]struct {
		open  func(*testing.T, *apitest.Server) *model.WebSocket
		aside bool
		want  []onWire
	}{
		"HTTP":               {wsWithHTTP, true, []onWire{{1, false, 1}, {0, false, 2}, {1, true, 1}}},
		"a WebSocket":        {wsModel, true, []onWire{{1, false, 1}, {2, false, 2}, {1, true, 1}}},
		"the conversation's": {wsModel, false, []onWire{{1, false, 1}, {1, false, 2}, {1, false, 3}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := apitest.New(t, modeltest.Answer("42"), modeltest.Answer("a summary"), modeltest.Answer("43"))
			m := &model.Watched{Model: tt.open(t, s), Sent: func(codexapi.ResponsesRequest) {}, Replied: func(codexapi.ResponsesRequest, *codexapi.Response) {}}
			p := model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("read a")}}
			out := send(t, m, p)
			q := p
			q.Input = append(q.Input[:1:1], codexapi.DeveloperMessage("sum it up"))
			side, done := model.Model(m), func() {}
			if tt.aside {
				side, done = model.Aside(m)
			}
			send(t, side, q)
			done()
			p.Input = append(append(p.Input[:1:1], out...), codexapi.UserMessage("and b"))
			send(t, m, p)
			if got := wire(s); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("over the wire %+v, want %+v", got, tt.want)
			}
		})
	}
}
