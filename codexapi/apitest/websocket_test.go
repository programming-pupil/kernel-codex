package apitest_test

import (
	"context"
	"errors"
	"io"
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

// Lesson 32: the client's WebSocket against the fake's.

func wsClient(s *apitest.Server) *codexapi.Client {
	return &codexapi.Client{BaseURL: s.URL(), APIKey: "test", IdleTimeout: 2 * time.Second}
}

func connect(t *testing.T, c *codexapi.Client) *codexapi.Socket {
	t.Helper()
	sock, err := c.Connect(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sock.Close() })
	return sock
}

// readAll reads a reply to the end: its events, and the error it ended
// with, nil for one read to io.EOF.
func readAll(s *codexapi.EventStream) ([]codexapi.Event, error) {
	defer s.Close()
	var out []codexapi.Event
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, ev)
	}
}

func ask(t *testing.T, sock *codexapi.Socket, req codexapi.ResponsesRequest) ([]codexapi.Event, error) {
	t.Helper()
	s, err := sock.Stream(context.Background(), req)
	if err != nil {
		return nil, err
	}
	return readAll(s)
}

func lastID(evs []codexapi.Event) string {
	for _, ev := range evs {
		if c, ok := ev.(codexapi.Completed); ok {
			return c.ResponseID
		}
	}
	return ""
}

// One connection, two requests. The second carries on from the first
// reply: only the new message goes, and the server puts the whole input
// back together, the first reply's answer in its place.
func TestWebsocketCarriesOn(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("one"), modeltest.Answer("two"))
	sock := connect(t, wsClient(s))
	first := []codexapi.Item{codexapi.UserMessage("hi")}
	evs, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", Input: first})
	if err != nil {
		t.Fatal(err)
	}
	if !sock.Usable() {
		t.Fatal("not usable after a whole reply")
	}
	next := codexapi.UserMessage("and?")
	if _, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", PreviousResponseID: lastID(evs),
		Input: []codexapi.Item{next}}); err != nil {
		t.Fatal(err)
	}

	if n := s.Websockets(); n != 1 {
		t.Fatalf("%d connections, want 1", n)
	}
	reqs := s.Requests()
	if len(reqs) != 3 || !reqs[0].Handshake {
		t.Fatalf("requests: %+v", reqs)
	}
	h := reqs[0].Header
	if h.Get("Authorization") != "Bearer test" || h.Get(codexapi.OpenAIBetaHeader) != codexapi.ResponsesWebsocketsBeta {
		t.Fatalf("handshake headers: %v", h)
	}
	if reqs[2].PreviousResponseID != lastID(evs) || len(reqs[2].Input) != 1 {
		t.Fatalf("second request: previous %q, %d items", reqs[2].PreviousResponseID, len(reqs[2].Input))
	}
	prompts := s.Prompts()
	whole := prompts[1].Input
	if len(whole) != 3 || whole[0].Role != "user" || whole[1].Role != "assistant" || !reflect.DeepEqual(whole[2], next) {
		t.Fatalf("the server's whole input: %+v", whole)
	}
}

// A reply the connection does not remember: previous_response_not_found,
// an error with the status a POST would get. The connection is closed:
// whatever comes next goes on a new one, whole.
func TestWebsocketPreviousNotFound(t *testing.T) {
	s := apitest.New(t)
	sock := connect(t, wsClient(s))
	_, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", PreviousResponseID: "resp_gone",
		Input: []codexapi.Item{codexapi.UserMessage("and?")}})
	var ae *codexapi.APIError
	if !errors.As(err, &ae) || ae.StatusCode != 400 || ae.Code != "previous_response_not_found" || ae.Param != "previous_response_id" {
		t.Fatalf("err = %v", err)
	}
	if sock.Usable() {
		t.Fatal("usable after an error")
	}
}

// A handshake the server refuses: an *UpgradeError, the *APIError in it.
func TestWebsocketRefused(t *testing.T) {
	s := apitest.New(t)
	s.RefuseWebsocket(&codexapi.APIError{StatusCode: http.StatusUpgradeRequired, Message: "no websocket here"})
	_, err := wsClient(s).Connect(context.Background(), nil)
	var ue *codexapi.UpgradeError
	var ae *codexapi.APIError
	if !errors.As(err, &ue) || !errors.As(err, &ae) || ae.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("err = %v", err)
	}
	if s.Websockets() != 0 {
		t.Fatal("a connection was opened")
	}
}

// A 401 to the handshake: one more try with a new token, as for a POST.
func TestWebsocketRefreshAfter401(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("ok"))
	s.Accept(only("new"))
	c := wsClient(s)
	c.APIKey, c.Auth = "", &creds{tokens: []string{"old", "new"}}
	sock := connect(t, c)
	if _, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}}); err != nil {
		t.Fatal(err)
	}
	if got := tokens(s); !reflect.DeepEqual(got, []string{"old", "new", "new"}) {
		t.Fatalf("tokens %v", got)
	}
}

// The turn's sticky routing over a WebSocket: it comes in a
// response.metadata event, and goes back in client_metadata.
func TestWebsocketTurnState(t *testing.T) {
	first := modeltest.Answer("one")
	first.Header = http.Header{codexapi.TurnStateHeader: {"ts-1"}}
	s := apitest.New(t, first, modeltest.Answer("two"))
	sock := connect(t, wsClient(s))
	ts := &codexapi.TurnState{}
	in := []codexapi.Item{codexapi.UserMessage("hi")}
	for range 2 {
		if _, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", Input: in, TurnState: ts}); err != nil {
			t.Fatal(err)
		}
	}
	reqs := s.Requests()
	if got := reqs[1].ClientMetadata[codexapi.TurnStateHeader]; got != "" {
		t.Fatalf("first request sent %q", got)
	}
	if got := reqs[2].ClientMetadata[codexapi.TurnStateHeader]; got != "ts-1" {
		t.Fatalf("second request sent %q, want ts-1", got)
	}
}

// A request longer than the server said it takes is not sent: the
// connection stays as it was.
func TestWebsocketTooLarge(t *testing.T) {
	s := apitest.New(t)
	s.MaxMessageBytes(200)
	sock := connect(t, wsClient(s))
	_, err := sock.Stream(context.Background(), codexapi.ResponsesRequest{Model: "m",
		Input: []codexapi.Item{codexapi.UserMessage(strings.Repeat("x", 300))}})
	var tl *codexapi.MessageTooLargeError
	if !errors.As(err, &tl) || tl.Limit != 200 {
		t.Fatalf("err = %v", err)
	}
	if !sock.Usable() {
		t.Fatal("not usable after a request that was never sent")
	}
}

// A reply gone quiet: the WebSocket's idle timeout, and the connection
// closed.
func TestWebsocketIdle(t *testing.T) {
	s := apitest.New(t, modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "r"}}, End: codexapi.ErrIdleTimeout})
	c := wsClient(s)
	c.IdleTimeout = 100 * time.Millisecond
	sock := connect(t, c)
	_, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}})
	if !errors.Is(err, codexapi.ErrWebsocketIdleTimeout) {
		t.Fatalf("err = %v", err)
	}
	if sock.Usable() {
		t.Fatal("usable after a timeout")
	}
}

// The server closes the connection in the middle of a reply, and while
// none is being read: the first fails the reply, the second makes the
// socket unusable before a request is sent on it.
func TestWebsocketClosedByServer(t *testing.T) {
	g := modeltest.NewGate()
	s := apitest.New(t, modeltest.Answer("one").Hold(1, g), modeltest.Answer("two"))
	c := wsClient(s)
	sock := connect(t, c)
	st, err := sock.Stream(context.Background(), codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	s.CloseWebsockets()
	if _, err := readAll(st); !errors.Is(err, codexapi.ErrClosedByServer) {
		t.Fatalf("err = %v", err)
	}
	g.Open()

	sock2 := connect(t, c)
	if _, err := ask(t, sock2, codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}}); err != nil {
		t.Fatal(err)
	}
	s.CloseWebsockets()
	deadline := time.Now().Add(2 * time.Second)
	for sock2.Usable() {
		if time.Now().After(deadline) {
			t.Fatal("still usable after the server closed it")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The turn stopped in the middle of a reply: Recv says so, and the
// connection is closed, for the rest of that reply would come first on
// it.
func TestWebsocketCanceled(t *testing.T) {
	g := modeltest.NewGate()
	s := apitest.New(t, modeltest.Answer("one").Hold(1, g))
	sock := connect(t, wsClient(s))
	ctx, cancel := context.WithCancel(context.Background())
	st, err := sock.Stream(ctx, codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Recv(); err != nil { // Created
		t.Fatal(err)
	}
	g.Wait(t)
	cancel()
	if _, err := readAll(st); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if sock.Usable() {
		t.Fatal("usable after a reply cut off")
	}
	g.Open()
}

// The handshake's context ends when Connect returns: the connection
// does not.
func TestWebsocketOutlivesConnectContext(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("ok"))
	ctx, cancel := context.WithCancel(context.Background())
	sock, err := wsClient(s).Connect(ctx, nil)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	if _, err := ask(t, sock, codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hi")}}); err != nil {
		t.Fatal(err)
	}
}

// TestStopAsItIsSent: the request is stopped before it is sent, or while it
// is: closing the connection is on its way then, though the write may still
// go through. Stream says that it was stopped, each time: with a reply
// instead, one read whole before the connection is closed, it would be kept
// for the next request, and that would fail for no fault of its own. Lesson
// 67 found it.
func TestStopAsItIsSent(t *testing.T) {
	srv := apitest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("hi") })
	for range 20 {
		sock := connect(t, wsClient(srv))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		s, err := sock.Stream(ctx, codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{codexapi.UserMessage("hello")}})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Stream: %v; want context.Canceled", err)
			_ = s.Close()
		}
		if sock.Usable() {
			t.Error("the connection is kept")
		}
	}
}
