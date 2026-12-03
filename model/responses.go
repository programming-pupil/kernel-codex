package model

import (
	"context"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Responses is the real model: it sends each prompt to the Responses API
// through a codexapi.Client. For now it waits for the whole reply and plays
// it back as events; the next lesson reads the reply as it streams in,
// and nothing that uses a Model has to change.
type Responses struct {
	Client *codexapi.Client
}

// Stream sends one request. store false and stream false are its choice,
// not the engine's: the Prompt says what, the Model decides how.
func (m Responses) Stream(ctx context.Context, p Prompt) (Stream, error) {
	reply, err := m.Client.Create(ctx, codexapi.ResponsesRequest{
		Model:       p.Model,
		ServiceTier: p.ServiceTier,
		Input:       p.Input,
		Tools:       p.Tools,
		Reasoning:   p.Reasoning,
		Text:        p.Text,
	})
	if err != nil {
		return nil, err
	}
	return Replay(reply.Events()...), nil
}
