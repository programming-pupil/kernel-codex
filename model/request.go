package model

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// request is the body p makes: what the engine wants said, written the
// way the model takes it. It changes nothing p points to. Codex's
// build_responses_request (core/src/client.rs) does this for both models
// over HTTP and WebSocket.
func request(p Prompt) (codexapi.ResponsesRequest, error) {
	req := codexapi.ResponsesRequest{
		Model:       p.Model,
		ServiceTier: p.ServiceTier,
		Input:       p.Input,
		Tools:       p.Tools,
		ToolChoice:  p.ToolChoice.For(p.Tools), // Lesson 56: a custom tool by its own type
		Reasoning:   p.Reasoning,
		Text:        p.Text,

		PromptCacheKey: p.CacheKey, // Lesson 77
		// Lesson 49: nil, left out; Lite's false comes below
		ParallelToolCalls: p.ParallelToolCalls,
	}
	if p.CacheTTL != "" { // Lesson 77
		req.PromptCacheOptions = &codexapi.PromptCacheOptions{TTL: p.CacheTTL}
	}
	if p.AccessProgram != "" { // Lesson 37: none, not null
		req.AccessPrograms = &codexapi.AccessPrograms{Cyber: p.AccessProgram}
	}
	if p.Meta != nil { // Lesson 30
		req.ClientMetadata = p.Meta.ClientMetadata()
		req.Header = p.Meta.Header()
	}
	req.TurnState = p.TurnState
	if p.Declared { // Lesson 85: the input tells of the rest
		req.Tools = slices.DeleteFunc(slices.Clone(p.Tools), func(t codexapi.Tool) bool { return !t.Hosted() })
	}
	if !p.ResponsesLite {
		return req, nil
	}
	return lite(req)
}

// lite rewrites req the way Responses Lite takes it, as Codex does when
// the model's catalog entry says use_responses_lite (Lesson 25):
//
//   - the tools go into an additional_tools item at the head of the
//     input, and the tools field is left out; one the server runs stays
//     there, for it is no function to describe, and the server refuses
//     the request: a session with web search does not ask in Lite's way
//     (Lesson 63). A session that has its tools in the input has done so
//     itself (Prompt.Declared, Lesson 85);
//   - parallel_tool_calls is false, sent: left out, the server takes true;
//     false whatever the prompt said, as in Codex (prompt.parallel_tool_calls
//     && !use_responses_lite);
//   - reasoning.context is all_turns: the model reads earlier turns'
//     reasoning too (Lesson 3);
//   - the request header says Responses Lite, and the server holds the
//     request to the two above: either missing is a 400.
//
// The input is a new slice: the history the engine passed stays as it was.
//
// tool_choice goes as it is. Codex sends auto there, as everywhere; how the
// server takes another one, with the tools in the input, was not tried
// (Lesson 49).
func lite(req codexapi.ResponsesRequest) (codexapi.ResponsesRequest, error) {
	var ours, hosted []codexapi.Tool
	for _, t := range req.Tools {
		if t.Hosted() { // Lesson 63
			hosted = append(hosted, t)
		} else {
			ours = append(ours, t)
		}
	}
	req.Tools = hosted
	if len(ours) > 0 {
		head, err := codexapi.AdditionalTools(ours)
		if err != nil {
			return req, err
		}
		req.Input = append([]codexapi.Item{head}, req.Input...)
	}
	no := false
	req.ParallelToolCalls = &no
	var r codexapi.Reasoning
	if req.Reasoning != nil {
		r = *req.Reasoning
	}
	r.Context = "all_turns"
	req.Reasoning = &r
	req.ResponsesLite = true
	return req, nil
}
