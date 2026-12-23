package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 32: a turn's requests over one WebSocket. Over HTTP each request
// opens a connection, or takes one from the pool, and carries the whole
// conversation. Over a WebSocket the connection stays open from request
// to request, and the server keeps the last reply in its memory: a
// request that only adds to the last one names that reply
// (previous_response_id) and carries only what is new, the tool results
// say. Codex does this in its ModelClientSession (core/src/client.rs).

// WebSocket is the real model over a WebSocket. Unlike Responses,
// Streaming and Chat it holds state: the connection it keeps between
// requests, and what it last sent on it. One WebSocket serves one
// session: make one per session, and pass it by pointer.
//
// Requests at the same time each get a connection of their own; one is
// kept for the next request, the one whose reply was last whole. Codex
// keeps one per session the same way: a turn takes it, and gives it back
// when it is done (cached_websocket_session).
type WebSocket struct {
	Client *codexapi.Client
	// HTTP, if set, is what requests go over once the WebSocket is given
	// up (FallBack): Streaming, to the same server. Not set, it never is.
	HTTP Model

	fellBack atomic.Bool
	mu       sync.Mutex
	kept     *wsConn // the connection kept for the next request; nil: none
}

// wsConn is one connection and what went over it last.
type wsConn struct {
	sock *codexapi.Socket
	// last is the last request sent on sock, its input whole; reply is
	// the id of its reply once whole, "" until then; added are that
	// reply's items. The next request carries on from them if its input
	// starts with last's and added.
	last  codexapi.ResponsesRequest
	reply string
	added []codexapi.Item
}

// Stream sends one request over the connection kept, or over a new one:
// the whole input, or, when the request only adds to the last one sent
// on that connection, only what is new.
//
// A server that has no WebSocket, a request longer than the server takes
// in a message: the request goes over HTTP, and so do all after it
// (FallBack).
func (m *WebSocket) Stream(ctx context.Context, p Prompt) (Stream, error) {
	if m.fellBack.Load() {
		return m.HTTP.Stream(ctx, p)
	}
	req, err := request(p)
	if err != nil {
		return nil, err
	}
	c := m.take()
	if c == nil {
		var header http.Header
		if p.Meta != nil {
			header = p.Meta.Header() // who asks: with the handshake, as a POST sends it (Lesson 30)
		}
		sock, err := m.Client.Connect(ctx, header)
		if err != nil {
			if noWebsocket(err) && m.HTTP != nil {
				m.FallBack()
				return m.HTTP.Stream(ctx, p)
			}
			return nil, err
		}
		c = &wsConn{sock: sock}
	}
	send := req
	if rest, ok := c.carryOn(req); ok {
		send.PreviousResponseID, send.Input = c.reply, rest
	}
	s, err := c.sock.Stream(ctx, send)
	var tooLarge *codexapi.MessageTooLargeError
	if errors.As(err, &tooLarge) && m.HTTP != nil {
		m.FallBack()
		_ = c.sock.Close()
		return m.HTTP.Stream(ctx, p) // over HTTP a body has no such limit
	}
	if err != nil {
		if c.sock.Usable() {
			m.keep(c) // nothing went out: it serves the next request as it was
		} else {
			_ = c.sock.Close()
		}
		return nil, err
	}
	c.last, c.reply, c.added = req, "", nil
	return &wsStream{s: s, c: c, m: m}, nil
}

// FallBack gives up the WebSocket for the rest of the session: from now
// on every request goes over HTTP. It reports whether it did so now:
// false if it had already, or if there is no HTTP to go over. The engine
// calls it when a request's retries are used up (model.FallBacker).
// Codex's force_http_fallback: the session's disable_websockets, which
// stays set.
func (m *WebSocket) FallBack() bool {
	if m.HTTP == nil || !m.fellBack.CompareAndSwap(false, true) {
		return false
	}
	_ = m.Close()
	return true
}

// noWebsocket reports whether err, a handshake's, says the server has no
// WebSocket there: it refused the handshake with a status that says
// nothing of the key (401, 403), of the rate (429) or of the server being
// down (408, 5xx). Those are what a POST would get too; the others (426,
// 404, 405…) a POST may not. Codex falls back at once on a 426 only, and
// tries any other status again, five times, before it does.
func noWebsocket(err error) bool {
	var ue *codexapi.UpgradeError
	if !errors.As(err, &ue) {
		return false
	}
	switch st := ue.API.StatusCode; {
	case st == http.StatusUnauthorized, st == http.StatusForbidden,
		st == http.StatusRequestTimeout, st == http.StatusTooManyRequests, st >= 500:
		return false
	}
	return true
}

// take takes the connection kept, if it is still open.
func (m *WebSocket) take() *wsConn {
	m.mu.Lock()
	c := m.kept
	m.kept = nil
	m.mu.Unlock()
	if c != nil && !c.sock.Usable() {
		_ = c.sock.Close() // the server closed it while nobody used it
		return nil
	}
	return c
}

// keep keeps c for the next request, in place of the one kept, if any.
func (m *WebSocket) keep(c *wsConn) {
	m.mu.Lock()
	old := m.kept
	m.kept = c
	m.mu.Unlock()
	if old != nil {
		_ = old.sock.Close()
	}
}

// Close closes the connection kept. The WebSocket may still be used: the
// next request opens a new one.
func (m *WebSocket) Close() error {
	if c := m.take(); c != nil {
		return c.sock.Close()
	}
	return nil
}

// carryOn says whether req only adds to the last request sent on c, and
// what it adds: the items of its input after those of the last request
// and its reply. Codex's prepare_websocket_request: the last reply must
// be whole and have an id; every field but the input must be the same
// (another model, other tools, another effort: Codex sends the whole
// input, though the API takes them from each request as it comes); and
// the input must start with the last input and the reply's items, each
// the same. The turn's metadata and sticky routing may differ: they say
// who asks, not what.
func (c *wsConn) carryOn(req codexapi.ResponsesRequest) ([]codexapi.Item, bool) {
	if c.reply == "" || !sameSettings(c.last, req) {
		return nil, false
	}
	n := len(c.last.Input) + len(c.added)
	if len(req.Input) < n {
		return nil, false // the input got shorter: compacted, say
	}
	for i, prev := range append(c.last.Input[:len(c.last.Input):len(c.last.Input)], c.added...) {
		if !sameItem(prev, req.Input[i]) {
			return nil, false
		}
	}
	return req.Input[n:], true
}

// sameSettings reports whether a and b are the same request but for
// their input, who asks, and the access program. Compared as JSON: a
// field added to ResponsesRequest is compared too.
//
// The access program is not (Lesson 37): the server checks it for each
// reply, the one that carries on from another included, and it has
// nothing to do with what the input was. Codex leaves it out of the same
// check, for that reason ("Access programs are authorized per response,
// including continuations, without replaying input",
// responses_request_properties_mismatch in core/src/client.rs).
func sameSettings(a, b codexapi.ResponsesRequest) bool {
	if a.ResponsesLite != b.ResponsesLite {
		return false
	}
	a.Input, b.Input = nil, nil
	a.ClientMetadata, b.ClientMetadata = nil, nil
	a.AccessPrograms, b.AccessPrograms = nil, nil
	ja, erra := json.Marshal(a)
	jb, errb := json.Marshal(b)
	return erra == nil && errb == nil && bytes.Equal(ja, jb)
}

// sameItem reports whether a and b are the same item, as JSON.
func sameItem(a, b codexapi.Item) bool {
	ja, erra := json.Marshal(a)
	jb, errb := json.Marshal(b)
	return erra == nil && errb == nil && bytes.Equal(ja, jb)
}

// wsStream is one reply over c. It notes the reply's items as they come;
// once the reply is whole, c is kept for the next request, before
// Completed is handed out, so that the request the engine sends next
// finds it.
type wsStream struct {
	s *codexapi.EventStream
	c *wsConn
	m *WebSocket
}

func (w *wsStream) Recv() (codexapi.Event, error) {
	ev, err := w.s.Recv()
	var tooLarge *codexapi.MessageTooLargeError
	if errors.As(err, &tooLarge) {
		w.m.FallBack() // the server closed with 1009: the request goes again over HTTP
	}
	switch ev := ev.(type) {
	case codexapi.OutputItemDone:
		w.c.added = append(w.c.added, ev.Item)
	case codexapi.Completed:
		w.c.reply = ev.ResponseID
		w.m.keep(w.c)
	}
	return ev, err
}

// Close lets go of the reply. One not whole has closed the connection
// (codexapi.Socket.Stream): it is not kept.
func (w *wsStream) Close() error {
	return w.s.Close()
}
