package model_test

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/websocket"
)

// Lesson 33: model.WebSocket's Prewarm against the fake.

var (
	rules = codexapi.DeveloperMessage("rules")
	hello = codexapi.UserMessage("hello")
)

func prewarm(t *testing.T, m model.Model, p model.Prompt) *model.Warmed {
	t.Helper()
	sent, err := m.(model.Prewarmer).Prewarm(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return sent
}

// warmups is how many warmups the server took.
func warmups(s *apitest.Server) int {
	n := 0
	for _, r := range s.Requests() {
		if r.Warmup {
			n++
		}
	}
	return n
}

// The warmup opens the connection and sends what the user's request will
// start with; the user's request goes over the same connection, carries
// on from the warmup and carries the user's message alone. The model sees
// the whole input.
func TestWebSocketPrewarmCarriesOn(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("hi"))
	m := wsModel(t, s)
	prewarm(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{rules}})
	send(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{rules, hello}})

	want := []onWire{{1, false, 1}, {1, true, 1}}
	if got := wire(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("on the wire %+v, want %+v", got, want)
	}
	if n := warmups(s); n != 1 {
		t.Fatalf("%d warmups", n)
	}
	if got := s.Prompts()[0].Input; !reflect.DeepEqual(got, []codexapi.Item{rules, hello}) {
		t.Fatalf("the model saw %#v", got)
	}
}

// A connection kept after a whole reply is warm: Prewarm sends nothing.
// Closed by the server since, it is not: Prewarm opens another and sends
// the whole history as the warmup; the next request carries on from it.
func TestWebSocketPrewarmIdle(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("one"), modeltest.Answer("two"))
	m := wsModel(t, s)
	first := []codexapi.Item{rules, hello}
	out := send(t, m, model.Prompt{Model: "m", Input: first})
	history := append(append([]codexapi.Item{}, first...), out...)

	prewarm(t, m, model.Prompt{Model: "m", Input: history})
	if n := warmups(s); n != 0 {
		t.Fatalf("a warm connection got %d warmups", n)
	}

	s.CloseWebsockets() // the server ends it: its time limit, a restart
	waitClosed(t, m)
	prewarm(t, m, model.Prompt{Model: "m", Input: history})
	next := append(append([]codexapi.Item{}, history...), codexapi.UserMessage("again"))
	send(t, m, model.Prompt{Model: "m", Input: next})

	want := []onWire{{1, false, 2}, {2, false, 3}, {2, true, 1}}
	if got := wire(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("on the wire %+v, want %+v", got, want)
	}
	if got := s.Prompts()[1].Input; !reflect.DeepEqual(got, next) {
		t.Fatalf("the model saw %#v", got)
	}
}

// Settings changed between the warmup and the request: the request goes
// whole, on the warm connection all the same, the handshake saved.
func TestWebSocketPrewarmOtherSettings(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("hi"))
	m := wsModel(t, s)
	prewarm(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{rules}, Reasoning: &codexapi.Reasoning{Effort: "low"}})
	send(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{rules, hello}, Reasoning: &codexapi.Reasoning{Effort: "high"}})
	want := []onWire{{1, false, 1}, {1, false, 2}}
	if got := wire(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("on the wire %+v, want %+v", got, want)
	}
	if n := s.Websockets(); n != 1 {
		t.Fatalf("%d handshakes", n)
	}
}

// A warmup for a request with other tools than the last one's: the
// connection is there, and nothing on it is of use. It is warmed again,
// and the next request goes on from that. With the same, nothing is sent.
// Lesson 67.
func TestWebSocketPrewarmOtherTools(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("hi"))
	m := wsModel(t, s)
	p := model.Prompt{Model: "m", Input: []codexapi.Item{rules}}
	for _, name := range []string{"refund", "refund", "request_refund", "request_refund"} {
		p.Tools = []codexapi.Tool{{Type: "function", Name: name, Parameters: []byte(`{}`)}}
		prewarm(t, m, p)
	}
	if n := warmups(s); n != 2 {
		t.Errorf("%d warmups for two sets of tools, want 2", n)
	}
	p.Input = append(p.Input, hello)
	send(t, m, p)
	if got, want := wire(s), []onWire{{1, false, 1}, {1, false, 1}, {1, true, 1}}; !reflect.DeepEqual(got, want) {
		t.Errorf("on the wire %+v, want %+v", got, want)
	}
}

// A server with no WebSocket: the warmup gives it up at once, as a request
// would, and gets the token ready for HTTP; the request goes as a POST.
func TestWebSocketPrewarmRefused(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("hi"))
	s.RefuseWebsocket(&codexapi.APIError{StatusCode: 426, Message: "Upgrade Required"})
	auth := &countingAuth{}
	c := &codexapi.Client{BaseURL: s.URL(), Auth: auth}
	m := &model.WebSocket{Client: c, HTTP: model.Streaming{Client: c}}
	prewarm(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{rules}})
	send(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{rules, hello}})
	if n := warmups(s); n != 0 {
		t.Fatalf("%d warmups", n)
	}
	if got := wire(s); !reflect.DeepEqual(got, []onWire{{0, false, 2}}) {
		t.Fatalf("on the wire %+v, want one POST", got)
	}
}

// Over HTTP, Prewarm gets the token from Auth: the request after it finds
// it there. With no Auth there is nothing to do.
func TestStreamingPrewarmToken(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("hi"))
	auth := &countingAuth{}
	m := model.Streaming{Client: &codexapi.Client{BaseURL: s.URL(), Auth: auth}}
	prewarm(t, m, model.Prompt{Model: "m"})
	if n, r := auth.fetched.Load(), len(s.Requests()); n != 1 || r != 0 {
		t.Fatalf("%d tokens asked, %d requests; want 1 and none", n, r)
	}
	prewarm(t, model.Streaming{Client: &codexapi.Client{BaseURL: s.URL(), APIKey: "test"}}, model.Prompt{Model: "m"})
	send(t, m, model.Prompt{Model: "m", Input: []codexapi.Item{hello}})
	if n := len(s.Requests()); n != 1 {
		t.Fatalf("%d requests, want the one", n)
	}
}

// waitClosed waits for m to see that the server closed its connection:
// the goroutine that reads it gets the close frame a moment later.
func waitClosed(t *testing.T, m *model.WebSocket) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for m.Prewarmed() {
		if time.Now().After(deadline) {
			t.Fatal("still warm after the server closed the connection")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// countingAuth counts the tokens asked of it.
type countingAuth struct {
	fetched atomic.Int32
}

func (a *countingAuth) Token(context.Context) (string, error) {
	a.fetched.Add(1)
	return "tok", nil
}

func (a *countingAuth) Refresh(context.Context, string) (string, error) {
	return "", codexapi.ErrNoRefresh
}

// What a warmup was billed, and that there is one to bill at all: only if it
// went, and was taken up. Lesson 89.
func TestPrewarmWarmed(t *testing.T) {
	s := apitest.New(t)
	s.BillWarmups(&codexapi.Usage{InputTokens: 3000, TotalTokens: 3000})
	m := wsModel(t, s)
	p := model.Prompt{Model: "m", Input: []codexapi.Item{rules}}
	if sent := prewarm(t, m, p); sent == nil || sent.Usage == nil || sent.Usage.InputTokens != 3000 {
		t.Errorf("a warmup: %+v", sent)
	}
	if sent := prewarm(t, m, p); sent != nil {
		t.Errorf("warm already: %+v, want none", sent)
	}
	// A call without its output: the server takes no such request.
	bad := model.Prompt{Model: "m", Input: []codexapi.Item{modeltest.Call("call_1", "look", "{}")}}
	if sent, err := m.Prewarm(t.Context(), bad); err == nil || sent != nil {
		t.Errorf("refused: %+v, %v; want none, and an error", sent, err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if sent, err := wsModel(t, s).Prewarm(stopped, p); err == nil || sent != nil && sent.Usage != nil {
		t.Errorf("stopped: %+v, %v", sent, err)
	}
	plain := model.Streaming{Client: &codexapi.Client{BaseURL: s.URL(), APIKey: "test"}}
	if sent := prewarm(t, plain, p); sent != nil {
		t.Errorf("over HTTP: %+v, want none", sent)
	}
}

// hijacked keeps the connection under a WebSocket, to break it with no
// close frame.
type hijacked struct {
	http.ResponseWriter
	conn net.Conn
}

func (h *hijacked) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := h.ResponseWriter.(http.Hijacker).Hijack()
	h.conn = conn
	return conn, rw, err
}

// TestPrewarmCut: the server takes a warmup, and the line breaks before it
// is done. It went out, and nobody says how big it was: one, with no usage.
func TestPrewarmCut(t *testing.T) {
	for _, bye := range []bool{true, false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := &hijacked{ResponseWriter: w}
			c, err := websocket.Accept(h, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			_, _, _ = c.ReadMessage()
			_ = c.WriteText([]byte(`{"type":"response.created","response":{"id":"resp_warm_1"}}`))
			if bye {
				_ = c.Close(websocket.CloseGoingAway, "")
			}
			_ = h.conn.Close()
		}))
		m := &model.WebSocket{Client: &codexapi.Client{BaseURL: srv.URL, APIKey: "test"}}
		sent, err := m.Prewarm(t.Context(), model.Prompt{Model: "m", Input: []codexapi.Item{rules}})
		if err == nil || sent == nil || sent.Usage != nil {
			t.Errorf("cut off, a close frame %v: %+v, %v; want one with no usage, and an error", bye, sent, err)
		}
		_ = m.Close()
		srv.Close()
	}
}
