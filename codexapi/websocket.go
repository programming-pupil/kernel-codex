package codexapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/websocket"
)

// Lesson 32: the Responses API over a WebSocket. One connection stays
// open, and requests go over it one after another, each a text message
// {"type": "response.create", …} with the body a POST would carry; the
// reply comes back as text messages, one event each, the same events as
// over SSE. Codex's ResponsesWebsocketClient
// (codex-api/src/endpoint/responses_websocket.rs).

// OpenAIBetaHeader and ResponsesWebsocketsBeta: the handshake asks for
// the Responses API's WebSocket in this header, with this value, as
// Codex does (core/src/client.rs).
const (
	OpenAIBetaHeader        = "OpenAI-Beta"
	ResponsesWebsocketsBeta = "responses_websockets=2026-02-06"
)

// MaxMessageBytesHeader is the handshake reply's header that says how
// long a message the server takes; a request any longer is not sent
// (MessageTooLargeError). The name is Codex's.
const MaxMessageBytesHeader = "x-codex-websocket-max-message-bytes"

// LiteMetadataKey says Responses Lite over a WebSocket: a message has no
// headers of its own, so the request's ResponsesLiteHeader goes in its
// client_metadata, under this key. Codex's
// WS_REQUEST_HEADER_RESPONSES_LITE_CLIENT_METADATA_KEY.
const LiteMetadataKey = "ws_request_header_x_openai_internal_codex_responses_lite"

// DefaultConnectTimeout is how long a handshake may take: Codex's
// default websocket_connect_timeout_ms (model-provider-info/src/lib.rs).
const DefaultConnectTimeout = 15 * time.Second

// The ways a reply over a WebSocket ends before response.completed. The
// words are Codex's.
var (
	// ErrWebsocketIdleTimeout: no message for the idle timeout.
	ErrWebsocketIdleTimeout = errors.New("idle timeout waiting for websocket")
	// ErrClosedByServer: the server closed the connection, with a close
	// frame, before the reply was whole.
	ErrClosedByServer = errors.New("websocket closed by server before response.completed")
	// ErrBinaryMessage: a binary message, which the Responses API never
	// sends.
	ErrBinaryMessage = errors.New("unexpected binary websocket event")
	// ErrConnectTimeout: the handshake took longer than the client's
	// ConnectTimeout. Not context.DeadlineExceeded: that one says the
	// caller ran out of time, and is not tried again (model.Classify).
	ErrConnectTimeout = errors.New("timed out opening the websocket")
)

// ErrSocketInUse is a request on a Socket that is busy with another
// reply, or that is closed.
var ErrSocketInUse = errors.New("codexapi: websocket is busy or closed")

// ErrWarmupOverHTTP is a warmup (ResponsesRequest.Warmup) sent over HTTP:
// the API documents "generate": false for its WebSocket only, and Codex
// sends it there only. Over HTTP it would come back with a reply, and cost
// one. Lesson 33.
var ErrWarmupOverHTTP = errors.New("codexapi: a warmup goes over a WebSocket only")

// MessageTooLargeError is a request longer than the server takes in one
// message: the handshake's MaxMessageBytesHeader said so, or the server
// closed the connection with 1009 before it answered. Over HTTP the same
// request goes: Codex falls back to HTTP for it
// (ApiError::WebsocketMessageTooLarge, protocol/src/error.rs).
type MessageTooLargeError struct {
	Size, Limit int // 0 if not known
}

func (e *MessageTooLargeError) Error() string {
	if e.Limit == 0 {
		return "websocket message too large: the server closed the connection with 1009"
	}
	return fmt.Sprintf("websocket message too large: %d bytes, the server takes %d", e.Size, e.Limit)
}

// UpgradeError is a handshake the server refused: it answered with
// another status than 101 Switching Protocols. What it answered is an
// *APIError, as for a POST it refused, which errors.As finds: a 401 or a
// 429 reads the same over both.
type UpgradeError struct {
	API *APIError
}

func (e *UpgradeError) Error() string { return "websocket handshake: " + e.API.Error() }
func (e *UpgradeError) Unwrap() error { return e.API }

// Socket is one WebSocket to the Responses API. It carries one reply at a
// time: Stream sends a request and returns its reply; once that reply is
// whole, the next request may go. A reply that ends any other way (an
// error, a timeout, a turn stopped, a stream closed before Completed)
// closes the connection: what the server is still sending of it would
// come before the next reply. Codex does the same: it drops the socket on
// any error.
type Socket struct {
	c     *Client
	conn  *websocket.Conn
	limit int // MaxMessageBytesHeader; 0 if the server did not say
	// model is the model the handshake's reply named (ServerModelHeader),
	// "" if none: each reply over s hands it out first, as Codex does
	// (Lesson 36).
	model string

	msgs chan wsMessage // what pump read: a text message, or the error that ended the connection
	gone chan struct{}  // closed once pump has stopped: the connection is over

	mu      sync.Mutex
	busy    bool
	dropped bool
	drop1   sync.Once
	dropCh  chan struct{}
}

type wsMessage struct {
	data []byte
	err  error
	at   time.Time // when it came: maybe before anyone read it (Lesson 90)
}

// Connect opens a WebSocket to the server's /responses: a GET at the
// address a POST goes to, with the same query and headers (the provider's,
// header, the request's name, the token) and OpenAI-Beta, that asks the
// server to switch protocols. A 401 to a token from Auth gets one more
// try with a new token, as a POST does (Lesson 27). The handshake has
// the client's ConnectTimeout, or DefaultConnectTimeout; ctx bounds it
// too, and only it: the connection lasts until Close.
//
// A server that refuses the handshake gives an *UpgradeError.
func (c *Client) Connect(ctx context.Context, header http.Header) (*Socket, error) {
	timeout := c.ConnectTimeout
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	s, err := c.connect(hctx, header)
	if err != nil && ctx.Err() == nil && errors.Is(hctx.Err(), context.DeadlineExceeded) {
		return nil, beforeSending{ErrConnectTimeout}
	}
	if err != nil {
		return nil, beforeSending{err} // whatever it was, no request has gone: NeverSent
	}
	return s, nil
}

func (c *Client) connect(ctx context.Context, header http.Header) (*Socket, error) {
	token := c.APIKey
	if c.Auth != nil {
		var err error
		if token, err = c.Auth.Token(ctx); err != nil {
			return nil, fmt.Errorf("get a token: %w", err)
		}
	}
	s, err := c.dial(ctx, header, token)
	var ue *UpgradeError
	if !errors.As(err, &ue) || ue.API.StatusCode != http.StatusUnauthorized || c.Auth == nil {
		return s, err
	}
	fresh, rerr := c.Auth.Refresh(ctx, token)
	if errors.Is(rerr, ErrNoRefresh) {
		return nil, err
	}
	if rerr != nil {
		return nil, fmt.Errorf("%w; and no new token: %w", err, rerr)
	}
	if c.Trace != nil {
		fmt.Fprintln(c.Trace, "→ GET /responses  (WebSocket, again, with a new token)")
	}
	return c.dial(ctx, header, fresh)
}

// dial is one handshake, with token.
func (c *Client) dial(ctx context.Context, own http.Header, token string) (*Socket, error) {
	u, err := c.address("/responses")
	if err != nil {
		return nil, err
	}
	h := c.header(own, token)
	h.Set(OpenAIBetaHeader, ResponsesWebsocketsBeta)
	if c.Trace != nil {
		fmt.Fprintln(c.Trace, "→ GET /responses  (WebSocket)")
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	asked := time.Now()
	conn, resp, err := websocket.Dial(ctx, httpClient, u.String(), h)
	if resp != nil {
		c.hears(Heard{Asked: asked, Got: time.Now(), Header: resp.Header}) // taken or refused (Lesson 90)
	}
	var he *websocket.HandshakeError
	if errors.As(err, &he) {
		c.trace("← "+resp.Status, he.Body)
		return nil, &UpgradeError{API: apiError(resp, he.Body, time.Now())}
	}
	if err != nil {
		return nil, err
	}
	if c.Trace != nil {
		fmt.Fprintln(c.Trace, "← "+resp.Status)
	}
	s := &Socket{
		c:      c,
		conn:   conn,
		msgs:   make(chan wsMessage, feedAhead),
		gone:   make(chan struct{}),
		dropCh: make(chan struct{}),
	}
	s.limit, _ = strconv.Atoi(resp.Header.Get(MaxMessageBytesHeader))
	s.model = resp.Header.Get(ServerModelHeader)
	go s.pump()
	return s, nil
}

// feedAhead is how many messages pump reads ahead of the reply's reader.
const feedAhead = 64

// pump reads the connection for as long as it is open, a reply being read
// or not: ReadMessage answers the server's pings on the way, so a quiet
// connection between two requests stays open, and a connection the
// server closes is seen closed before the next request is sent on it.
// Codex's WsStream runs such a task too.
func (s *Socket) pump() {
	defer close(s.gone)
	for {
		op, data, err := s.conn.ReadMessage()
		if err == nil && op != websocket.OpText {
			err = ErrBinaryMessage
		}
		select {
		case s.msgs <- wsMessage{data, err, time.Now()}:
		case <-s.dropCh:
			return
		}
		if err != nil {
			return
		}
	}
}

// Usable reports whether a request may go over s now: no reply is being
// read, and the connection is open.
func (s *Socket) Usable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy || s.dropped {
		return false
	}
	select {
	case <-s.gone:
		return false
	default:
		return true
	}
}

// Close closes the connection.
func (s *Socket) Close() error {
	s.drop()
	return nil
}

// drop closes the connection, without waiting for the server's close:
// Codex's comment on dropping a socket, "Waiting for a graceful close
// handshake here can stall indefinitely".
func (s *Socket) drop() {
	s.drop1.Do(func() {
		s.mu.Lock()
		s.dropped = true
		s.mu.Unlock()
		close(s.dropCh)
		_ = s.conn.Close(websocket.CloseNormal, "")
	})
}

// release makes s free for the next request: the reply was whole.
func (s *Socket) release() {
	s.mu.Lock()
	s.busy = false
	s.mu.Unlock()
}

// Stream sends req as a response.create message and returns its reply,
// an event at a time, as Client.Stream does over HTTP. req.Header is not
// sent: a message has no headers, and the connection's went with the
// handshake. The turn's sticky routing goes in client_metadata
// (TurnStateHeader), and comes back in a response.metadata event;
// Responses Lite goes in client_metadata too (LiteMetadataKey).
//
// The idle timeout runs from message to message, as over SSE. When the
// reply is whole, s is free for the next request; when it ends any other
// way, or Close is called before it is whole, s is closed.
func (s *Socket) Stream(ctx context.Context, req ResponsesRequest) (*EventStream, error) {
	body, err := req.createMessage()
	if err != nil {
		return nil, err
	}
	if s.limit > 0 && len(body) > s.limit {
		return nil, &MessageTooLargeError{Size: len(body), Limit: s.limit}
	}
	s.mu.Lock()
	if s.busy || s.dropped {
		s.mu.Unlock()
		return nil, ErrSocketInUse
	}
	s.busy = true
	s.mu.Unlock()
	s.c.trace("→ response.create", body)

	ctx, cancel := context.WithCancel(ctx)
	asked, came := time.Now(), time.Time{} // when the message in hand came
	es := &EventStream{
		cancel: cancel,
		idle:   s.c.IdleTimeout,
		events: serverModelNamed(s.model),
		dec: &wsDecoder{turnState: req.TurnState, hears: func(h Heard) { // Lesson 90
			h.Asked, h.Got, h.Model = asked, came, req.Model
			if came.Before(asked) {
				h.Asked = came // left over from the reply before
			}
			s.c.hears(h)
		}},
		idleErr: ErrWebsocketIdleTimeout,
		finish: func(whole bool) {
			if whole {
				s.release()
			} else {
				s.drop()
			}
		},
	}
	if es.idle <= 0 {
		es.idle = DefaultIdleTimeout
	}
	es.timer = time.AfterFunc(es.idle, func() {
		es.timedOut.Store(true)
		cancel()
	})
	gotText := false
	es.read = func() (string, error) {
		select {
		case m := <-s.msgs:
			if m.err != nil {
				return "", s.ended(m.err, gotText)
			}
			gotText, came = true, m.at
			if s.c.Trace != nil {
				fmt.Fprintf(s.c.Trace, "← %s\n", m.data)
			}
			return string(m.data), nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	// A write that does not go through in time, or that the turn stops,
	// is cut off by closing the connection.
	stop := context.AfterFunc(ctx, s.drop)
	err = s.conn.WriteText(body)
	if !stop() && err == nil {
		// It went through, and the connection is being closed all the same,
		// now or in a moment: nothing that comes over it is of use, and
		// least of all is it one to keep. Lesson 67.
		err = ctx.Err()
	}
	if err != nil {
		cerr := ctx.Err()
		es.Close()
		if cerr != nil && !es.timedOut.Load() {
			return nil, cerr // the turn was stopped
		}
		return nil, es.why(err)
	}
	return es, nil
}

// ended is what the error that ended the connection means to a reply that
// was not whole yet; gotText says whether any of it had come.
func (s *Socket) ended(err error, gotText bool) error {
	var ce *websocket.CloseError
	switch {
	case errors.As(err, &ce) && ce.Code == websocket.CloseMessageTooBig && !gotText:
		// Closed for the size of what was sent: the request.
		return &MessageTooLargeError{}
	case errors.As(err, &ce):
		return ErrClosedByServer
	}
	return err // io.EOF: the connection ended without a close frame
}

// createMessage is req as it goes over a WebSocket: {"type":
// "response.create"} and the fields of the body a POST would carry, in the
// same order, stream true; a warmup adds "generate": false (Lesson 33).
// Codex's ResponsesWsRequest (codex-api/src/common.rs).
func (req ResponsesRequest) createMessage() ([]byte, error) {
	req.Stream = true
	md := maps.Clone(req.ClientMetadata)
	if req.TurnState != nil {
		if token := req.TurnState.Token(); token != "" {
			if md == nil {
				md = map[string]string{}
			}
			md[TurnStateHeader] = token // back where the turn began (Lesson 30)
		}
	}
	if req.ResponsesLite {
		if md == nil {
			md = map[string]string{}
		}
		md[LiteMetadataKey] = "true"
	}
	req.ClientMetadata = md
	var generate *bool
	if req.Warmup {
		generate = new(bool) // false: no reply, only an id to carry on from
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		ResponsesRequest
		Generate *bool `json:"generate,omitempty"`
	}{"response.create", req, generate})
}

// wsDecoder reads the events of a reply over a WebSocket: the Responses
// API's, as over SSE, and a few more.
//
//   - response.metadata carries headers a POST's reply would carry: the
//     turn's sticky routing among them (Lesson 30), which it keeps; the
//     model that wrote the reply (Lesson 36), which the Responses decoder
//     hands out, as it does from any event's headers.
//   - codex.response.metadata carries the model catalog's ETag
//     (ModelsETagHeader), which it hands out as ModelsETag. Codex reads it
//     there, and only there (Lesson 34).
//   - An error with a status is what over HTTP would be a reply other than
//     200 OK: it comes back as an *APIError, with that status, so that it
//     is sorted the same way (model.Classify). Codex's
//     map_wrapped_websocket_error_event.
//   - codex.rate_limits says what of the account's limits is used: no part of
//     the reply. It goes to whoever listens (Client.Heard), as the headers of
//     a POST's reply do, and those that an error brings. Lesson 90.
type wsDecoder struct {
	responsesDecoder
	turnState *TurnState
	hears     func(Heard) // it says when, and of which model
}

// wsEvent is what wsDecoder reads of an event before the Responses
// decoder does.
type wsEvent struct {
	Type   string `json:"type"`
	Status int    `json:"status"`
	Error  *struct {
		APIError
		Headers map[string]any `json:"headers"`
	} `json:"error"`
	Headers map[string]any `json:"headers"`
}

func (d *wsDecoder) next(data string) ([]Event, error) {
	var e wsEvent
	_ = json.Unmarshal([]byte(data), &e) // not JSON: the Responses decoder says so
	switch {
	case e.Type == "codex.rate_limits": // Lesson 90
		d.heard(Heard{Event: []byte(data)})
		return nil, nil
	case e.Type == "response.metadata":
		if d.turnState != nil {
			if token := headerValue(e.Headers, TurnStateHeader); token != "" {
				d.turnState.Keep(token)
			}
		}
		return d.responsesDecoder.next(data) // what else it says (Lesson 36)
	case e.Type == "codex.response.metadata": // Lesson 34
		evs, err := d.responsesDecoder.next(data)
		if etag := headerValue(e.Headers, ModelsETagHeader); etag != "" {
			evs = append(evs, ModelsETag{ETag: etag})
		}
		return evs, err
	case e.Type == "error" && e.Status >= 300:
		ae := &APIError{Message: data}
		var inner map[string]any
		if e.Error != nil {
			ae, inner = &e.Error.APIError, e.Error.Headers
		}
		ae.StatusCode = e.Status
		ae.RetryAt = adviceIn(ae.Code, ae.Message, time.Now(), inner, e.Headers)
		h := asHeader(e.Headers, inner) // Lesson 90
		ae.refused(h, time.Now())
		d.heard(Heard{Header: h})
		return nil, ae
	}
	return d.responsesDecoder.next(data)
}

func (d *wsDecoder) heard(h Heard) {
	if d.hears != nil {
		d.hears(h)
	}
}

// asHeader is headers as an event carries them, made what a reply has. Of a
// name in two of them, the last one's.
func asHeader(all ...map[string]any) http.Header {
	h := http.Header{}
	for _, headers := range all {
		for k, v := range headers {
			switch v := v.(type) {
			case string:
				h.Set(k, v)
			case float64:
				h.Set(k, strconv.FormatFloat(v, 'f', -1, 64))
			}
		}
	}
	return h
}

// headerValue is the value of the header name among headers, as an event
// carries them: a JSON object, a string to each name.
func headerValue(headers map[string]any, name string) string {
	for k, v := range headers {
		if s, ok := v.(string); ok && http.CanonicalHeaderKey(k) == http.CanonicalHeaderKey(name) {
			return s
		}
	}
	return ""
}
