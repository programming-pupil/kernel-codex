package codexapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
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
	out, err := req.outgoing()
	if err != nil {
		return nil, err
	}
	return c.stream(ctx, out, responsesDecoder{})
}

// A decoder turns what a server streams into the events the engine
// reads. Responses sends one event for each the engine reads, or none
// (responsesDecoder); Chat Completions sends chunks that a decoder has to
// put together first (Lesson 31). Each reply gets a decoder of its own.
type decoder interface {
	// next is what the data of one server-sent event says: no event, one,
	// or several.
	next(data string) ([]Event, error)
	// end is what the reply says once its events run out: nothing, for a
	// reply cut short; the events still held back, for a reply that was
	// done; or why it is not whole, if it said so, and there was more to come
	// after (Lesson 89).
	end() ([]Event, error)
	// whole is what a whole reply says, for a server that ignored stream
	// true and sent the reply in one JSON body.
	whole(data []byte) ([]Event, error)
}

// responsesDecoder reads the Responses API's events.
type responsesDecoder struct{}

func (responsesDecoder) next(data string) ([]Event, error) {
	e, err := parseEvent(data)
	if err != nil {
		return nil, err
	}
	notes := e.notes() // Lesson 36
	ev, err := e.event()
	if err != nil {
		return nil, err
	}
	if ev == nil {
		return notes, nil // a kind the engine does not need, or only notes
	}
	return append(notes, ev), nil
}

func (responsesDecoder) end() ([]Event, error) { return nil, nil }

func (responsesDecoder) whole(data []byte) ([]Event, error) {
	var reply Response
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}
	return reply.Events(), nil
}

// stream sends out, which asks for a streamed reply, and reads the reply
// with dec.
func (c *Client) stream(ctx context.Context, out outgoing, dec decoder) (*EventStream, error) {
	c.trace(out.line(), out.body)

	ctx, cancel := context.WithCancel(ctx)
	s := &EventStream{cancel: cancel, idle: c.IdleTimeout, dec: dec}
	if s.idle <= 0 {
		s.idle = DefaultIdleTimeout
	}
	// The clock starts now: waiting for the headers counts too. When it
	// fires, cancel aborts the request, and the read that was waiting fails.
	s.timer = time.AfterFunc(s.idle, func() {
		s.timedOut.Store(true)
		cancel()
	})

	// The clock counts the time to get a token too (Lesson 27).
	resp, err := c.post(ctx, out)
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
	out.turnState.take(resp) // Lesson 30
	// The model that wrote the reply (Lesson 36) and the catalog's version
	// (Lesson 34) come before the reply's own events, in Codex's order.
	first := serverModelFirst(resp.Header)
	if etag := resp.Header.Get(ModelsETagHeader); etag != "" {
		first = append(first, ModelsETag{ETag: etag})
	}

	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mediaType {
	case "text/event-stream":
		var r io.Reader = resp.Body
		if c.Trace != nil {
			fmt.Fprintf(c.Trace, "← %s\n", resp.Status)
			r = io.TeeReader(r, c.Trace) // the events, as they come
		}
		sse := NewSSEReader(r)
		s.read = func() (string, error) {
			ev, err := sse.Next()
			return ev.Data, err
		}
		s.events = first
		return s, nil
	case "application/json":
		// The server ignored stream true and sent the whole reply. Read it
		// and hand it out as events.
		defer resp.Body.Close()
		defer s.stop()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, s.why(err)
		}
		c.trace("← "+resp.Status, data)
		if s.events, err = dec.whole(data); err != nil {
			return nil, err
		}
		s.events = append(first, s.events...)
		s.done = true // nothing more to read
		return s, nil
	}
	s.Close()
	return nil, fmt.Errorf("reply is %q, not text/event-stream", resp.Header.Get("Content-Type"))
}

// EventStream is one streamed reply. It reads events off the connection
// as Recv asks for them, so each one reaches the engine the moment it
// arrives; it holds no goroutine and no buffer of events.
type EventStream struct {
	body io.ReadCloser
	// read is the data of the next event: of a server-sent event, or of a
	// WebSocket message (Lesson 32); io.EOF where the reply ends. nil:
	// nothing to read, the events are all in hand.
	read   func() (string, error)
	dec    decoder
	events []Event // decoded, not handed out yet

	idle     time.Duration
	timer    *time.Timer
	timedOut atomic.Bool
	idleErr  error // what a reply gone quiet fails with: ErrIdleTimeout, or the WebSocket's
	cancel   context.CancelFunc
	done     bool

	// finish, if set, is told once how the reply ended: whole (Completed
	// handed out) or not. A reply over a WebSocket gives the connection
	// back for the next request, or drops it (Lesson 32).
	finish   func(whole bool)
	finished bool
}

// Recv returns the next event. After the last one it returns io.EOF:
// after Completed it stops reading, even if the server keeps the
// connection open. A stream that ends before Completed also gives io.EOF;
// telling the two apart is the reader's job (model.Collect). Other errors:
// ErrIdleTimeout, a *StreamError, or the connection's.
func (s *EventStream) Recv() (Event, error) {
	for {
		if len(s.events) > 0 {
			ev := s.events[0]
			s.events = s.events[1:]
			if _, ok := ev.(Completed); ok {
				s.done, s.events = true, nil // the reply is whole: read no further
				s.end(true)
			}
			return ev, nil
		}
		if s.done || s.read == nil {
			s.done = true
			return nil, io.EOF
		}
		data, err := s.read()
		if err != nil {
			s.done = true
			held, said := s.dec.end() // what the decoder held back, if the reply was done
			if said != nil {
				return nil, said // the server ended it, before the read failed
			}
			if errors.Is(err, io.EOF) && !s.timedOut.Load() {
				s.events = held
				continue
			}
			return nil, s.why(err)
		}
		s.timer.Reset(s.idle) // an event came: the clock starts over
		if s.events, err = s.dec.next(data); err != nil {
			s.done, s.events = true, nil
			return nil, err
		}
	}
}

// Close lets go of the reply, read to the end or not.
func (s *EventStream) Close() error {
	s.done = true
	s.end(false)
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

// end tells finish, once, how the reply ended.
func (s *EventStream) end(whole bool) {
	if s.finish != nil && !s.finished {
		s.finished = true
		s.finish(whole)
	}
}

// why turns the error of a read that the idle timer cut off into
// ErrIdleTimeout, or the WebSocket's (idleErr).
func (s *EventStream) why(err error) error {
	if s.timedOut.Load() {
		return cmp.Or(s.idleErr, ErrIdleTimeout)
	}
	return err
}
