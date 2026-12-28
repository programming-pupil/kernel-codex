package model

import (
	"context"
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 76: a request, seen before it is sent. A session given a Draft for
// its Model does all it does for any: it records what the user says, tells
// the model the time, picks the tools. Only the last step is another: the
// request is kept, and goes nowhere.
//
// Codex's debug prompt-input puts the prompt together again beside the
// turn's own code (core/src/prompt_debug.rs): what it prints is close to
// what a turn sends, and nothing makes it the same.

// Draft is a Model that sends nothing: it keeps each request, written as
// the Responses API takes it, and has the reply end at once, with nothing
// in it. So a turn on it is one request.
type Draft struct {
	// As is the Model the requests would go to: a session does not ask for
	// what its API cannot carry (Capabilities). nil: any will do.
	As Model

	mu       sync.Mutex
	prompts  []Prompt
	requests []codexapi.ResponsesRequest
}

// Stream keeps the request p makes.
func (d *Draft) Stream(ctx context.Context, p Prompt) (Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := request(p)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prompts = append(d.prompts, p)
	d.requests = append(d.requests, req)
	return Replay(codexapi.Completed{}), nil
}

// Capabilities are those of the Model the requests would go to.
func (d *Draft) Capabilities() Capabilities { return CapabilitiesOf(d.As) }

// Requests are the requests kept, oldest first.
func (d *Draft) Requests() []codexapi.ResponsesRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.requests)
}

// Prompts are what the requests were made of, oldest first: for sending
// them after all, changed (Lesson 79).
func (d *Draft) Prompts() []Prompt {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.prompts)
}
