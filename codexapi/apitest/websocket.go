package apitest

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/websocket"
)

// Lesson 32: the API over a WebSocket, as the real one serves it at the
// address of POST /responses. One connection takes requests one after
// another, each a response.create message; the reply comes back as text
// messages, one event each. The connection keeps its last reply in memory:
// a request whose previous_response_id names it carries only what is new,
// and the server puts the whole input back together; one that names any
// other gets the API's previous_response_not_found, as with store false.

// websockets is what the server keeps of its WebSockets.
type websockets struct {
	refuse *codexapi.APIError // RefuseWebsocket's; nil: handshakes are taken
	limit  int                // MaxMessageBytes'
	model  string             // ModelInHandshake's (Lesson 36)
	n      int                // handshakes taken so far
	warm   int                // warmups answered so far (Lesson 33)
	bill   *codexapi.Usage    // BillWarmups'
	open   map[*websocket.Conn]bool
}

// RefuseWebsocket makes the server refuse WebSocket handshakes with e,
// as a server that has no WebSocket does: a 426, a 404, a 405.
func (s *Server) RefuseWebsocket(e *codexapi.APIError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ws.refuse = e
}

// MaxMessageBytes makes the server say, in the handshake's reply, how
// long a message it takes (codexapi.MaxMessageBytesHeader).
func (s *Server) MaxMessageBytes(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ws.limit = n
}

// BillWarmups makes the server give u as the usage of each warmup it
// answers, as the API does: it read the request, and wrote nothing. Lesson 89.
func (s *Server) BillWarmups(u *codexapi.Usage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ws.bill = u
}

// ModelInHandshake makes the server name model, in the handshake's reply,
// as the one that writes the replies (codexapi.ServerModelHeader). Lesson
// 36.
func (s *Server) ModelInHandshake(model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ws.model = model
}

// Websockets is how many WebSocket handshakes the server has taken.
func (s *Server) Websockets() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ws.n
}

// CloseWebsockets closes every WebSocket open, with 1001 (going away), as
// a server does that restarts, or that ends a connection at its time
// limit.
func (s *Server) CloseWebsockets() {
	s.mu.Lock()
	open := s.ws.open
	s.ws.open = nil
	s.mu.Unlock()
	for c := range open {
		_ = c.Close(websocket.CloseGoingAway, "")
	}
}

// serveWebsocket takes the handshake of request at, then answers the
// requests that come over the connection, one after another, until the
// client closes it.
func (s *Server) serveWebsocket(w http.ResponseWriter, r *http.Request, at int) {
	s.mu.Lock()
	refuse, limit, model := s.ws.refuse, s.ws.limit, s.ws.model
	s.requests[at].Handshake = true
	if refuse == nil {
		s.ws.n++
		s.requests[at].Websocket = s.ws.n
	}
	n := s.ws.n
	s.mu.Unlock()
	if refuse != nil {
		writeError(w, refuse)
		return
	}
	h := http.Header{}
	if limit > 0 {
		h.Set(codexapi.MaxMessageBytesHeader, strconv.Itoa(limit))
	}
	if model != "" {
		h.Set(codexapi.ServerModelHeader, model)
	}
	conn, err := websocket.Accept(w, r, h)
	if err != nil {
		return
	}
	defer conn.Close(websocket.CloseNormal, "")
	s.mu.Lock()
	if s.ws.open == nil {
		s.ws.open = map[*websocket.Conn]bool{}
	}
	s.ws.open[conn] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.ws.open, conn)
		s.mu.Unlock()
	}()

	// One goroutine reads the connection, so that a client that goes away
	// is seen gone while a reply is held at a gate.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	msgs := make(chan []byte)
	go func() {
		defer cancel()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			select {
			case msgs <- data:
			case <-ctx.Done():
				return
			}
		}
	}()
	c := &wsConn{s: s, conn: conn, r: r, n: n}
	for {
		select {
		case data := <-msgs:
			if !c.answer(ctx, data) {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// wsConn is one WebSocket the server answers on.
type wsConn struct {
	s    *Server
	conn *websocket.Conn
	r    *http.Request // the handshake
	n    int
	// last is the connection's memory: the last reply that completed, by
	// its id, and the whole input that leads up to the next request, its
	// output included.
	last *remembered
}

type remembered struct {
	id    string
	input []codexapi.Item
}

// answer answers one message. false: the connection is to close.
func (c *wsConn) answer(ctx context.Context, data []byte) bool {
	var msg struct {
		Type string `json:"type"`
		codexapi.ResponsesRequest
		Generate *bool `json:"generate"` // Lesson 33
	}
	if err := json.Unmarshal(data, &msg); err != nil || msg.Type != "response.create" {
		return c.fail(&codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
			Message: "apitest: not a response.create: " + string(data)})
	}
	if ev := limitsEvent(c.s.limitsNow()); ev != nil && !c.send(ev) { // Lesson 90
		return false
	}
	req := msg.ResponsesRequest
	warmup := msg.Generate != nil && !*msg.Generate
	rec := Request{Path: c.r.URL.Path, Query: c.r.URL.Query(), Header: c.r.Header.Clone(),
		ClientMetadata: req.ClientMetadata, Websocket: c.n,
		PreviousResponseID: req.PreviousResponseID, Input: req.Input, Warmup: warmup, Body: data}
	if a := req.AccessPrograms; a != nil { // Lesson 37
		rec.AccessProgram = a.Cyber
	}
	last := c.last
	c.last = nil // a request that fails leaves nothing to carry on from
	if id := req.PreviousResponseID; id != "" {
		if last == nil || last.id != id {
			c.s.record(rec, nil)
			return c.fail(&codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
				Code: "previous_response_not_found", Param: "previous_response_id",
				Message: "Previous response with id '" + id + "' not found."})
		}
		req.Input = append(slices.Clone(last.input), req.Input...)
	}
	lite := req.ClientMetadata[codexapi.LiteMetadataKey] == "true"
	if ae := accessProgramsError(data); ae != nil { // Lesson 37
		c.s.record(rec, nil)
		return c.fail(ae)
	}
	if warmup {
		return c.warmup(rec, req, lite)
	}
	p := prompt(req, lite)
	pn := c.s.record(rec, &p)
	if lite {
		if ae := liteError(req); ae != nil {
			return c.fail(ae)
		}
	}
	if ae := openAIsTerms(req); ae != nil { // Lesson 108
		return c.fail(ae)
	}
	if err := modeltest.PairingError(req.Input); err != nil {
		var ae *codexapi.APIError
		errors.As(err, &ae)
		return c.fail(ae)
	}
	if err := modeltest.SealedError(req.Model, req.Input); err != nil { // Lesson 102
		var ae *codexapi.APIError
		errors.As(err, &ae)
		return c.fail(ae)
	}
	if se := modeltest.SearchError(req.Input, req.Tools); se != nil { // Lesson 63
		return c.send(streamErrorData(se))
	}
	reply, ok := c.s.next(pn, p)
	if !ok {
		return c.fail(&codexapi.APIError{StatusCode: http.StatusInternalServerError, Message: "no responses queued"})
	}
	if reply.Err != nil {
		var ae *codexapi.APIError
		if errors.As(reply.Err, &ae) {
			return c.fail(ae)
		}
		return false // any other error: the connection drops before a reply
	}
	if len(reply.Header) > 0 { // what a POST's 200 OK would carry (Lesson 30)
		headers := map[string]any{}
		var etag string
		for k, vs := range reply.Header {
			if len(vs) == 0 {
				continue
			}
			if http.CanonicalHeaderKey(k) == http.CanonicalHeaderKey(codexapi.ModelsETagHeader) {
				etag = vs[0] // in an event of its own, Codex's (Lesson 34)
				continue
			}
			headers[k] = vs[0]
		}
		if len(headers) > 0 && !c.send(map[string]any{"type": "response.metadata", "headers": headers}) {
			return false
		}
		if etag != "" && !c.send(map[string]any{"type": "codex.response.metadata",
			"headers": map[string]any{codexapi.ModelsETagHeader: etag}}) {
			return false
		}
	}
	output := slices.Clone(req.Input)
	completed := false
	for i, ev := range reply.Events {
		if !pass(ctx, reply, i) || !c.send(eventData(ev)) {
			return false
		}
		switch ev := ev.(type) {
		case codexapi.OutputItemDone:
			output = append(output, ev.Item)
		case codexapi.Completed:
			completed = true
			c.last = &remembered{id: ev.ResponseID, input: output}
		}
	}
	if !pass(ctx, reply, len(reply.Events)) {
		return false
	}
	var se *codexapi.StreamError
	switch end := reply.End; {
	case end == nil:
		return completed // a reply cut short: the connection drops
	case errors.As(end, &se):
		return c.send(streamErrorData(se))
	case errors.Is(end, codexapi.ErrIdleTimeout):
		<-ctx.Done() // say nothing until the client gives up
	}
	return false
}

// warmup answers a response.create with "generate": false, as the API
// does: the request is checked like any, then response.created and
// response.completed, with an id of the server's own and no output. The
// connection remembers it: the next request may carry on from it, with
// only what came after its input. It takes no reply of the script.
// Lesson 33.
func (c *wsConn) warmup(rec Request, req codexapi.ResponsesRequest, lite bool) bool {
	c.s.record(rec, nil)
	if lite {
		if ae := liteError(req); ae != nil {
			return c.fail(ae)
		}
	}
	if err := modeltest.PairingError(req.Input); err != nil {
		var ae *codexapi.APIError
		errors.As(err, &ae)
		return c.fail(ae)
	}
	c.s.mu.Lock()
	c.s.ws.warm++
	id := "resp_warm_" + strconv.Itoa(c.s.ws.warm)
	bill := c.s.ws.bill
	c.s.mu.Unlock()
	for _, ev := range []codexapi.Event{codexapi.Created{ResponseID: id}, codexapi.Completed{ResponseID: id, Usage: bill}} {
		if !c.send(eventData(ev)) {
			return false
		}
	}
	c.last = &remembered{id: id, input: req.Input}
	return true
}

// fail sends e as the API does over a WebSocket: an error event with the
// status a POST would have got, and the API's error object. The
// connection stays open.
func (c *wsConn) fail(e *codexapi.APIError) bool {
	ev := map[string]any{"type": "error", "status": e.StatusCode, "error": map[string]any{
		"type": e.Type, "code": nullIfEmpty(e.Code), "message": e.Message, "param": nullIfEmpty(e.Param)}}
	if !e.RetryAt.IsZero() {
		secs := math.Ceil(time.Until(e.RetryAt).Seconds())
		ev["headers"] = map[string]any{"retry-after": strconv.Itoa(max(0, int(secs)))}
	}
	return c.send(ev)
}

// send sends one event as a text message.
func (c *wsConn) send(ev map[string]any) bool {
	b, err := json.Marshal(ev)
	if err != nil {
		panic(err)
	}
	return c.conn.WriteText(b) == nil
}

// record keeps a request that came over a WebSocket, and p, the prompt
// that made it, if it got as far as one. It returns how many prompts
// there are now.
func (s *Server) record(r Request, p *model.Prompt) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r)
	if p != nil {
		s.prompts = append(s.prompts, *p)
	}
	return len(s.prompts)
}
