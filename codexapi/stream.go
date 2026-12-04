package codexapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// DefaultIdleTimeout is how long a stream may go without an event before it
// counts as stuck. It is Codex's default stream_idle_timeout_ms
// (model-provider-info/src/lib.rs).
const DefaultIdleTimeout = 300 * time.Second

// ErrIdleTimeout means no event came for the idle timeout: the connection
// is still open, but the reply is stuck. The words are Codex's
// (codex-api/src/sse/responses.rs).
var ErrIdleTimeout = errors.New("idle timeout waiting for SSE")

// Stream sends req with stream true and returns the reply as it arrives,
// an event at a time. An error means there is no reply: a status other
// than 200 OK comes back as an *APIError, as with Create. Errors after the
// 200 OK come from EventStream.Recv.
//
// There is no deadline for the whole reply, which may take minutes; the
// only clock is the idle timeout between two events (c.IdleTimeout).
func (c *Client) Stream(ctx context.Context, req ResponsesRequest) (*EventStream, error) {
	req.Stream = true
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	c.trace(postLine(req), body)

	ctx, cancel := context.WithCancel(ctx)
	s := &EventStream{cancel: cancel, idle: c.IdleTimeout}
	if s.idle <= 0 {
		s.idle = DefaultIdleTimeout
	}
	// The clock starts now: waiting for the headers counts too. When it
	// fires, cancel aborts the request, and the read that was waiting fails.
	s.timer = time.AfterFunc(s.idle, func() {
		s.timedOut.Store(true)
		cancel()
	})

	url := strings.TrimRight(c.BaseURL, "/") + "/responses"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		s.Close()
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream") // as Codex sends (codex-api/src/endpoint/responses.rs)
	httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	setLite(httpReq, req)

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		s.Close()
		return nil, s.why(err)
	}
	received := time.Now()
	s.body = resp.Body

	if resp.StatusCode != http.StatusOK {
		defer s.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, s.why(err)
		}
		c.trace("← "+resp.Status, data)
		return nil, apiError(resp, data, received)
	}

	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mediaType {
	case "text/event-stream":
		var r io.Reader = resp.Body
		if c.Trace != nil {
			fmt.Fprintf(c.Trace, "← %s\n", resp.Status)
			r = io.TeeReader(r, c.Trace) // the events, as they come
		}
		s.sse = NewSSEReader(r)
		return s, nil
	case "application/json":
		// The server ignored stream true and sent the whole reply. Read it
		// and hand it out as events, as Responses does.
		defer resp.Body.Close()
		defer s.stop()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, s.why(err)
		}
		c.trace("← "+resp.Status, data)
		var out Response
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, fmt.Errorf("decode reply: %w", err)
		}
		s.events = out.Events()
		return s, nil
	}
	s.Close()
	return nil, fmt.Errorf("reply is %q, not text/event-stream", resp.Header.Get("Content-Type"))
}

// EventStream is one streamed reply. It reads events off the connection
// as Recv asks for them, so each one reaches the engine the moment it
// arrives; it holds no goroutine and no buffer of events.
type EventStream struct {
	body   io.ReadCloser
	sse    *SSEReader
	events []Event // a whole JSON reply, already cut into events

	idle     time.Duration
	timer    *time.Timer
	timedOut atomic.Bool
	cancel   context.CancelFunc
	done     bool
}

// Recv returns the next event. After the last one it returns io.EOF:
// after Completed it stops reading, even if the server keeps the
// connection open. A stream that ends before Completed also gives io.EOF;
// telling the two apart is the reader's job (model.Collect). Other errors:
// ErrIdleTimeout, a *StreamError, or the connection's.
func (s *EventStream) Recv() (Event, error) {
	if s.done {
		return nil, io.EOF
	}
	if s.sse == nil { // a whole JSON reply
		if len(s.events) == 0 {
			s.done = true
			return nil, io.EOF
		}
		ev := s.events[0]
		s.events = s.events[1:]
		return ev, nil
	}
	for {
		sse, err := s.sse.Next()
		if err != nil {
			s.done = true
			return nil, s.why(err)
		}
		s.timer.Reset(s.idle) // an event came: the clock starts over
		ev, err := decodeEvent(sse.Data)
		if err != nil {
			s.done = true
			return nil, err
		}
		if ev == nil {
			continue // a kind the engine does not need
		}
		if _, ok := ev.(Completed); ok {
			s.done = true // the reply is whole: read no further
		}
		return ev, nil
	}
}

// Close lets go of the reply, read to the end or not.
func (s *EventStream) Close() error {
	s.done = true
	s.stop()
	if s.body != nil {
		return s.body.Close()
	}
	return nil
}

// stop stops the clock and cancels the request.
func (s *EventStream) stop() {
	s.timer.Stop()
	s.cancel()
}

// why turns the error of a read that the idle timer cut off into
// ErrIdleTimeout.
func (s *EventStream) why(err error) error {
	if s.timedOut.Load() {
		return ErrIdleTimeout
	}
	return err
}
