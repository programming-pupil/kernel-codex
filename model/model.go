// Package model is all the engine sees of a model: it hands over a Prompt
// and reads the reply as a stream of events. URLs, keys, JSON and how the
// reply travels stay behind the interface, so the engine works the same
// with the real API and with a fake one in tests (package modeltest).
//
// It is kcodex's counterpart of Codex's ModelClientSession::stream
// (core/src/client.rs), which takes a Prompt and returns a ResponseStream.
package model

import (
	"context"
	"errors"
	"io"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Prompt is what the engine wants to say in one request: which model, the
// whole conversation, the tools, the reasoning settings. How it is sent
// (store, stream, the URL, the key) is the Model's business. Codex's Prompt
// (core/src/client_common.rs) holds the input and the tools; the model and
// the reasoning settings come with each call instead.
type Prompt struct {
	Model     string
	Input     []codexapi.Item
	Tools     []codexapi.Tool
	Reasoning *codexapi.Reasoning
	// ToolChoice, if not nil, says which of Tools the model may call in
	// this reply (codexapi.ToolChoice); nil leaves it to the server:
	// "auto". Lesson 49.
	ToolChoice *codexapi.ToolChoice
	// ParallelToolCalls, if not nil, says whether one reply may hold
	// several calls: false, one call at most. Nil leaves it out, and the
	// server takes true. Responses Lite sends false whatever it says.
	// Lesson 49.
	ParallelToolCalls *bool
	// ServiceTier and Text are what the model's catalog entry lets
	// through of the settings: the tier, the verbosity (Lesson 24).
	ServiceTier string
	Text        *codexapi.TextControls
	// ResponsesLite asks for the request in Responses Lite's way, as the
	// model's catalog entry says (use_responses_lite). The engine hands
	// over Tools all the same: how they travel is the Model's business
	// (Lesson 25).
	ResponsesLite bool
	// Declared: Input tells the model of Tools itself, in additional_tools
	// items (package declared), and the Model does not. Tools is all of them
	// all the same: ToolChoice is about those. Lesson 85.
	Declared bool
	// AccessProgram, if not "", is the access program the request asks
	// to run under (codexapi.AccessPrograms); "" leaves it to the server.
	// The engine passes on what the session picked for the turn. Lesson
	// 37.
	AccessProgram string
	// CacheKey, if not "", is what the server keeps the request under in
	// its prompt cache: requests under another key find nothing of it. The
	// Chat API's requests go without: not every server that speaks it knows
	// the field. Lesson 77.
	CacheKey string
	// CacheTTL, if not "", is how long the server is to keep what the
	// request adds to the cache: promptcache.TTL30m, TTL12h. Left out over
	// the Chat API, as CacheKey is. Lesson 77.
	CacheTTL string
	// Meta, if not nil, says who asks: which session, which turn. It
	// goes with the request, for the server; the model never sees it. A
	// fake model may ignore it. Lesson 30.
	Meta *Metadata
	// TurnState, if not nil, is the turn's sticky routing
	// (codexapi.TurnState): the same for every request of a turn. Lesson
	// 30.
	TurnState *codexapi.TurnState
}

// Model sends a prompt and streams back the reply. An error from Stream
// means there is no reply at all: the request was refused (an
// *codexapi.APIError) or never got through.
type Model interface {
	Stream(ctx context.Context, p Prompt) (Stream, error)
}

// FallBacker is a Model that has another way to send a request, for when
// its own keeps failing: a WebSocket has HTTP (Lesson 32). FallBack gives
// up its own way for good, and reports whether it did so now.
type FallBacker interface {
	FallBack() bool
}

// Stream is one reply, an event at a time.
type Stream interface {
	// Recv returns the next event. After the last one it returns io.EOF.
	Recv() (codexapi.Event, error)
	// Close lets go of the reply, read to the end or not.
	Close() error
}

// ErrStreamClosed means the stream ended before Completed: the reply was
// cut short. The words are Codex's (core/src/session/turn.rs).
var ErrStreamClosed = errors.New("stream closed before response.completed")

// Collect reads a reply up to Completed and puts it back together: the
// items in the order they came, then what Completed says. A stream that
// ends first is an error, ErrStreamClosed: the items read so far may be
// only part of the reply. Collect closes the stream.
func Collect(s Stream) (*codexapi.Response, error) {
	defer s.Close()
	r := &codexapi.Response{}
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return nil, ErrStreamClosed
		}
		if err != nil {
			return nil, err
		}
		switch ev := ev.(type) {
		case codexapi.Created:
			r.ID = ev.ResponseID
		case codexapi.OutputItemDone:
			r.Output = append(r.Output, ev.Item)
		case codexapi.Completed:
			r.Status = "completed"
			r.Usage = ev.Usage
			r.Reasoning = ev.Reasoning
			r.InputTransformations = ev.InputTransformations
			r.EndTurn = ev.EndTurn
			return r, nil
		}
	}
}

// Replay returns a stream that plays back events already in hand, then
// ends.
func Replay(events ...codexapi.Event) Stream {
	return &replay{events: events}
}

type replay struct {
	events []codexapi.Event
}

func (s *replay) Recv() (codexapi.Event, error) {
	if len(s.events) == 0 {
		return nil, io.EOF
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev, nil
}

func (s *replay) Close() error {
	s.events = nil
	return nil
}
