package model_test

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 32: model.WebSocket against the fake's WebSocket.

func wsModel(t *testing.T, s *apitest.Server) *model.WebSocket {
	m := &model.WebSocket{Client: &codexapi.Client{BaseURL: s.URL(), APIKey: "test", IdleTimeout: 2 * time.Second}}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// send sends p and reads the reply whole; it returns the reply's items.
func send(t *testing.T, m model.Model, p model.Prompt) []codexapi.Item {
	t.Helper()
	s, err := m.Stream(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	r, err := model.Collect(s)
	if err != nil {
		t.Fatal(err)
	}
	return r.Output
}

// onWire is what went over the wire for each request: the reply it carried
// on from, and how many items it carried.
type onWire struct {
	conn     int
	previous bool
	items    int
}

func wire(s *apitest.Server) []onWire {
	var out []onWire
	for _, r := range s.Requests() {
		if !r.Handshake {
			out = append(out, onWire{r.Websocket, r.PreviousResponseID != "", len(r.Input)})
		}
	}
	return out
}

// A turn as the engine sends it: the second request is the first, the
// reply's call, and the call's result. Over the WebSocket it carries the
// result alone, on the same connection; the server sees the whole input,
// as over HTTP.
func TestWebSocketCarriesOn(t *testing.T) {
	call := modeltest.Call("call_1", "read_file", `{"path":"a"}`)
	s := apitest.New(t, modeltest.Calls(call), modeltest.Answer("42"))
	m := wsModel(t, s)
	in := []codexapi.Item{codexapi.DeveloperMessage("rules"), codexapi.UserMessage("read a")}
	p := model.Prompt{Model: "m", Input: in}
	out := send(t, m, p)
	p.Input = append(append(in, out...), codexapi.FunctionCallOutput("call_1", "42"))
	send(t, m, p)

	if got, want := wire(s), []onWire{{1, false, 2}, {1, true, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("over the wire %+v, want %+v", got, want)
	}
	if got := s.Prompts()[1].Input; !reflect.DeepEqual(got, p.Input) {
		t.Fatalf("the server's whole input:\n%+v\nwant\n%+v", got, p.Input)
	}
}

// A picture in a result goes over the WebSocket once: the request after
// it carries on, and the server still has it. Lesson 59.
func TestWebSocketCarriesOnPastAnImage(t *testing.T) {
	look := modeltest.Call("call_1", "view_image", `{"path":"a.png"}`)
	s := apitest.New(t, modeltest.Calls(look), modeltest.Answer("a cat"), modeltest.Answer("bye"))
	m := wsModel(t, s)
	p := model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("look")}}
	out := send(t, m, p)
	picture := codexapi.Result{Parts: []codexapi.ContentPart{codexapi.ImagePart("data:image/png;base64,AAAA")}}
	p.Input = append(append(p.Input, out...), codexapi.ToolResult(look, picture))
	out = send(t, m, p)
	p.Input = append(append(p.Input, out...), codexapi.UserMessage("thanks"))
	send(t, m, p)

	if got, want := wire(s), []onWire{{1, false, 1}, {1, true, 1}, {1, true, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("over the wire %+v, want %+v", got, want)
	}
	if got := s.Prompts()[2].Input; !reflect.DeepEqual(got, p.Input) {
		t.Fatalf("the server's whole input:\n%+v\nwant\n%+v", got, p.Input)
	}
}

// What the server searched for itself goes over the WebSocket like any
// item of a reply: the request after it carries on, and does not say it
// again. A reply that searches and calls a tool is one reply. Lesson 63.
func TestWebSocketCarriesOnPastASearch(t *testing.T) {
	call := modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)
	s := apitest.New(t, modeltest.Items(modeltest.Search("go 1.27 release", "go 1.27 notes"), call),
		modeltest.Answer("1.27"))
	m := wsModel(t, s)
	p := model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("is go.mod up to date?")},
		Tools: []codexapi.Tool{codexapi.HostedWebSearch(codexapi.WebSearch{})}}
	out := send(t, m, p)
	p.Input = append(append(p.Input, out...), codexapi.FunctionCallOutput("call_1", "go 1.26"))
	send(t, m, p)

	if got, want := wire(s), []onWire{{1, false, 1}, {1, true, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("over the wire %+v, want %+v", got, want)
	}
	if got := s.Prompts()[1].Input; !reflect.DeepEqual(got, p.Input) {
		t.Fatalf("the server's whole input:\n%+v\nwant\n%+v", got, p.Input)
	}
}

// What makes a request go whole on the same connection: another setting,
// an input that does not start with the last one and its reply.
func TestWebSocketWholeWhenNotCarryingOn(t *testing.T) {
	in := []codexapi.Item{codexapi.UserMessage("hi")}
	for _, tc := range []struct {
		name   string
		change func(p *model.Prompt, out []codexapi.Item)
	}{
		{"another effort", func(p *model.Prompt, out []codexapi.Item) {
			p.Input = append(append(in, out...), codexapi.UserMessage("and?"))
			p.Reasoning = &codexapi.Reasoning{Effort: "high"}
		}},
		{"input shortened", func(p *model.Prompt, _ []codexapi.Item) {
			p.Input = []codexapi.Item{codexapi.UserMessage("summary"), codexapi.UserMessage("and?")}
		}},
		{"an item changed", func(p *model.Prompt, out []codexapi.Item) {
			p.Input = append(append([]codexapi.Item{codexapi.UserMessage("HI")}, out...), codexapi.UserMessage("and?"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := apitest.New(t, modeltest.Answer("one"), modeltest.Answer("two"))
			m := wsModel(t, s)
			p := model.Prompt{Model: "m", Input: in}
			out := send(t, m, p)
			tc.change(&p, out)
			send(t, m, p)
			w := wire(s)
			if len(w) != 2 || w[1].conn != 1 || w[1].previous || w[1].items != len(p.Input) {
				t.Fatalf("over the wire %+v: want the second whole, on connection 1", w)
			}
		})
	}
}

// The meta of the turn, the sticky routing: they may change, and the
// request still carries on.
func TestWebSocketCarriesOnAcrossTurns(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("one"), modeltest.Answer("two"))
	m := wsModel(t, s)
	in := []codexapi.Item{codexapi.UserMessage("hi")}
	p := model.Prompt{Model: "m", Input: in, Meta: &model.Metadata{SessionID: "s", ThreadID: "s", TurnID: "1"},
		TurnState: &codexapi.TurnState{}}
	out := send(t, m, p)
	p.Input = append(append(in, out...), codexapi.UserMessage("and?"))
	p.Meta = &model.Metadata{SessionID: "s", ThreadID: "s", TurnID: "2"}
	p.TurnState = &codexapi.TurnState{}
	send(t, m, p)
	if w := wire(s); len(w) != 2 || !w[1].previous || w[1].items != 1 {
		t.Fatalf("over the wire %+v", w)
	}
	if got := s.Requests()[2].ClientMetadata["turn_id"]; got != "2" {
		t.Fatalf("turn_id %q", got)
	}
}

// A reply cut short closes the connection: the rest of it would come
// first on it. The next request opens a new one, and goes whole, for the
// new connection remembers nothing. (A connection the server closes
// between two requests is seen closed the same way, when the client
// reads the server's close: codexapi's TestWebsocketClosedByServer.)
func TestWebSocketReconnects(t *testing.T) {
	cut := modeltest.Answer("cut")
	cut.Events = cut.Events[:len(cut.Events)-1] // no Completed
	s := apitest.New(t, modeltest.Answer("one"), cut, modeltest.Answer("three"))
	m := wsModel(t, s)
	in := []codexapi.Item{codexapi.UserMessage("hi")}
	p := model.Prompt{Model: "m", Input: in}
	out := send(t, m, p)
	p.Input = append(append(in, out...), codexapi.UserMessage("and?"))
	st, err := m.Stream(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := model.Collect(st); err == nil {
		t.Fatal("a reply cut short read whole")
	}
	send(t, m, p)
	if got, want := wire(s), []onWire{{1, false, 1}, {1, true, 1}, {2, false, 3}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("over the wire %+v, want %+v", got, want)
	}
}

// Two requests at once: each its own connection.
func TestWebSocketTwoAtOnce(t *testing.T) {
	g := modeltest.NewGate()
	s := apitest.New(t, modeltest.Answer("one").Hold(1, g), modeltest.Answer("two"))
	m := wsModel(t, s)
	p := model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}}
	first, err := m.Stream(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	send(t, m, p)
	g.Open()
	if _, err := model.Collect(first); err != nil {
		t.Fatal(err)
	}
	if n := s.Websockets(); n != 2 {
		t.Fatalf("%d connections, want 2", n)
	}
}

// What Classify makes of the errors of a WebSocket.
func TestClassifyWebsocket(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want model.Retry
	}{
		{"connection's time is up", &codexapi.APIError{StatusCode: 400, Code: "websocket_connection_limit_reached"}, model.Again},
		{"reply not remembered", &codexapi.APIError{StatusCode: 400, Code: "previous_response_not_found"}, model.Again},
		{"closed by the server", codexapi.ErrClosedByServer, model.Again},
		{"gone quiet", codexapi.ErrWebsocketIdleTimeout, model.Again},
		{"handshake too slow", codexapi.ErrConnectTimeout, model.Again},
		{"handshake: bad key", &codexapi.UpgradeError{API: &codexapi.APIError{StatusCode: 401}}, model.Fatal},
		{"handshake: server error", &codexapi.UpgradeError{API: &codexapi.APIError{StatusCode: 503}}, model.Again},
	} {
		if got := model.Classify(tc.err).Retry; got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// wsWithHTTP is a WebSocket that falls back on Streaming, to the same
// fake.
func wsWithHTTP(t *testing.T, s *apitest.Server) *model.WebSocket {
	m := wsModel(t, s)
	m.HTTP = model.Streaming{Client: m.Client}
	return m
}

// posts counts the POSTs the fake got.
func posts(s *apitest.Server) int {
	n := 0
	for _, r := range s.Requests() {
		if !r.Handshake && r.Websocket == 0 {
			n++
		}
	}
	return n
}

// A server that has no WebSocket: the request goes over HTTP at once, and
// all after it too, with no handshake more. One that refuses the key
// over both: the error, as over HTTP.
func TestWebSocketFallsBackWhenRefused(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("one"), modeltest.Answer("two"))
	s.RefuseWebsocket(&codexapi.APIError{StatusCode: http.StatusNotFound, Message: "Not Found"})
	m := wsWithHTTP(t, s)
	p := model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}}
	send(t, m, p)
	send(t, m, p)
	if handshakes := len(s.Requests()) - posts(s); posts(s) != 2 || handshakes != 1 {
		t.Fatalf("%d POSTs, %d handshakes: want 2 and 1", posts(s), handshakes)
	}
	if m.FallBack() {
		t.Fatal("FallBack says it fell back now: it had already")
	}

	s2 := apitest.New(t)
	s2.RefuseWebsocket(&codexapi.APIError{StatusCode: http.StatusUnauthorized, Code: "invalid_api_key", Message: "no"})
	if _, err := wsWithHTTP(t, s2).Stream(context.Background(), p); err == nil || posts(s2) != 0 {
		t.Fatalf("err %v, %d POSTs", err, posts(s2))
	}
}

// A request longer than the server takes in a message goes over HTTP,
// which has no such limit.
func TestWebSocketFallsBackWhenTooLarge(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("one"))
	s.MaxMessageBytes(100)
	m := wsWithHTTP(t, s)
	send(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{codexapi.UserMessage(strings.Repeat("长", 100))}})
	if posts(s) != 1 {
		t.Fatalf("%d POSTs, want 1", posts(s))
	}
}
