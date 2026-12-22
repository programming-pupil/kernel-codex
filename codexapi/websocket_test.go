package codexapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/websocket"
)

// Lesson 32. The message is the POST's body with "type" first, stream
// true, previous_response_id among the routing fields, the turn's token
// and Responses Lite in client_metadata.
func TestCreateMessage(t *testing.T) {
	ts := &TurnState{}
	ts.Keep("tok")
	req := ResponsesRequest{Model: "m", PreviousResponseID: "resp_1", Input: []Item{UserMessage("hi")},
		ClientMetadata: map[string]string{"turn_id": "t1"}, TurnState: ts, ResponsesLite: true,
		Header: http.Header{"Session-Id": {"s"}}}
	got, err := req.createMessage()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"response.create","model":"m","stream":true,"previous_response_id":"resp_1",` +
		`"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"store":false,` +
		`"client_metadata":{"turn_id":"t1","` + LiteMetadataKey + `":"true","x-codex-turn-state":"tok"}}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if len(req.ClientMetadata) != 1 {
		t.Fatalf("the request's own client_metadata changed: %v", req.ClientMetadata)
	}
}

// An error with a status is an *APIError, as over HTTP; one without is
// a *StreamError, as over SSE; response.metadata keeps the turn's token.
func TestWSDecoder(t *testing.T) {
	ts := &TurnState{}
	d := &wsDecoder{turnState: ts}
	if evs, err := d.next(`{"type":"response.metadata","headers":{"X-Codex-Turn-State":"tok"}}`); evs != nil || err != nil {
		t.Fatalf("metadata: %v %v", evs, err)
	}
	if ts.Token() != "tok" {
		t.Fatalf("token %q", ts.Token())
	}

	_, err := d.next(`{"type":"error","status":429,"error":{"type":"rate_limit_error","code":"rate_limit_exceeded",` +
		`"message":"slow down"},"headers":{"retry-after":"7"}}`)
	var ae *APIError
	if !errors.As(err, &ae) || ae.StatusCode != 429 || ae.Code != "rate_limit_exceeded" || ae.Message != "slow down" {
		t.Fatalf("err = %#v", err)
	}
	if wait := time.Until(ae.RetryAt); wait < 6*time.Second || wait > 8*time.Second {
		t.Fatalf("retry in %v, want about 7s", wait)
	}

	_, err = d.next(`{"type":"error","code":"server_error","message":"oops"}`)
	var se *StreamError
	if !errors.As(err, &se) || se.Code != "server_error" {
		t.Fatalf("err = %#v", err)
	}
}

// wsServer takes one handshake and hands the connection to serve.
func wsServer(t *testing.T, serve func(c *websocket.Conn)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close(websocket.CloseNormal, "")
		if _, _, err := c.ReadMessage(); err != nil { // the request
			return
		}
		serve(c)
		_, _, _ = c.ReadMessage() // until the client closes
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, IdleTimeout: 2 * time.Second}
}

// How a connection that ends before the reply is whole reads: Codex's
// words for each.
func TestWebsocketEnds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		serve func(c *websocket.Conn)
		want  func(error) bool
	}{
		{"1009 before any text: the request was too large", func(c *websocket.Conn) {
			_ = c.Close(websocket.CloseMessageTooBig, "")
		}, func(err error) bool { var e *MessageTooLargeError; return errors.As(err, &e) }},
		{"closed after some of the reply", func(c *websocket.Conn) {
			_ = c.WriteText([]byte(`{"type":"response.created","response":{"id":"r"}}`))
			_ = c.Close(websocket.CloseMessageTooBig, "")
		}, func(err error) bool { return errors.Is(err, ErrClosedByServer) }},
		{"a binary message", func(c *websocket.Conn) {
			_ = c.WriteFrame(true, websocket.OpBinary, []byte{1})
		}, func(err error) bool { return errors.Is(err, ErrBinaryMessage) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := wsServer(t, tc.serve)
			sock, err := c.Connect(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer sock.Close()
			s, err := sock.Stream(context.Background(), ResponsesRequest{Model: "m"})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			for {
				_, err = s.Recv()
				if err != nil {
					break
				}
			}
			if !tc.want(err) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// A handshake that takes too long: ErrConnectTimeout, which is tried
// again, not the caller's context.DeadlineExceeded, which is not.
func TestConnectTimeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-block }))
	defer srv.Close()
	defer close(block)
	c := &Client{BaseURL: srv.URL, ConnectTimeout: 50 * time.Millisecond}
	if _, err := c.Connect(context.Background(), nil); !errors.Is(err, ErrConnectTimeout) {
		t.Fatalf("err = %v", err)
	}
}
