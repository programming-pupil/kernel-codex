package model

import (
	"context"
	"io"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Watched is a Model that has someone look at each request as it goes, and
// at what its reply was billed: all else is Model's. The request is the
// whole of it, as over HTTP, also when Model is a WebSocket and sends only
// what is new. A warmup is not shown. Lesson 77.
type Watched struct {
	Model Model
	// Sent is called with each request before it goes, one sent again
	// included; Replied, once its reply is whole, before the session hears
	// of it: reply is what the model said and what was billed for it. The
	// two are never called at the same time while the session makes one
	// request at a time; a session's events come on their own, so what is
	// printed from both of them can come out in another order.
	Sent    func(req codexapi.ResponsesRequest)
	Replied func(req codexapi.ResponsesRequest, reply *codexapi.Response)
}

// Stream sends p as Model does, and shows it.
func (w *Watched) Stream(ctx context.Context, p Prompt) (Stream, error) {
	req, err := request(p)
	if err != nil {
		return nil, err
	}
	w.Sent(req)
	s, err := w.Model.Stream(ctx, p)
	if err != nil {
		return nil, err
	}
	return &watchedStream{Stream: s, w: w, req: req}, nil
}

type watchedStream struct {
	Stream
	w     *Watched
	req   codexapi.ResponsesRequest
	reply codexapi.Response
}

func (s *watchedStream) Recv() (codexapi.Event, error) {
	ev, err := s.Stream.Recv()
	if err != nil {
		return ev, err
	}
	switch ev := ev.(type) {
	case codexapi.OutputItemDone:
		s.reply.Output = append(s.reply.Output, ev.Item)
	case codexapi.Completed:
		s.reply.Usage = ev.Usage
		s.w.Replied(s.req, &s.reply)
	}
	return ev, nil
}

// Capabilities are Model's.
func (w *Watched) Capabilities() Capabilities { return CapabilitiesOf(w.Model) }

// FallBack has Model fall back, if it can (FallBacker).
func (w *Watched) FallBack() bool {
	f, ok := w.Model.(FallBacker)
	return ok && f.FallBack()
}

// Prewarm has Model get ready, if it can (Prewarmer).
func (w *Watched) Prewarm(ctx context.Context, p Prompt) (*Warmed, error) {
	return prewarmOther(ctx, w.Model, p)
}

// Close closes Model, if it holds anything.
func (w *Watched) Close() error {
	if c, ok := w.Model.(io.Closer); ok {
		return c.Close()
	}
	return nil
}
