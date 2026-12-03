package model

import (
	"context"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Streaming is the real model, reading the reply as it streams in
// (server-sent events): each event reaches the engine the moment it
// arrives, not when the whole reply is in. Codex does the same over HTTP:
// stream true on every request, and a ResponseStream filled as the bytes
// come (codex-api/src/sse/responses.rs).
//
// It is a second Model next to Responses, which asks for the whole reply.
// Nothing that uses a Model changes; the engine gets the same events,
// only sooner, and more kinds of them.
type Streaming struct {
	Client *codexapi.Client
}

// Stream sends one request with stream true.
func (m Streaming) Stream(ctx context.Context, p Prompt) (Stream, error) {
	s, err := m.Client.Stream(ctx, codexapi.ResponsesRequest{
		Model:       p.Model,
		ServiceTier: p.ServiceTier,
		Input:       p.Input,
		Tools:       p.Tools,
		Reasoning:   p.Reasoning,
		Text:        p.Text,
	})
	if err != nil {
		// Not "return s, err": a nil *EventStream in a Stream is not a nil Stream.
		return nil, err
	}
	return s, nil
}
