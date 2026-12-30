package codexapi

import (
	"cmp"
	"strings"
)

// Response is the reply to a request sent with stream false.
type Response struct {
	ID string `json:"id"`
	// Status is "completed" when the reply is whole, "incomplete" when it
	// was cut short (IncompleteDetails says why, e.g. the output limit).
	Status            string             `json:"status"`
	IncompleteDetails *IncompleteDetails `json:"incomplete_details"`
	// Model is the model the reply names. On the official API it is the
	// name the request gave, letter for letter; a server that handed the
	// request to another model says so in ServerModelHeader, which is what
	// Codex reads (Lesson 36).
	Model string `json:"model"`
	// Output is what the model wrote, as a list of items: a "reasoning"
	// item for its thinking, a "message" item for its answer, and
	// "function_call" items for the tools it wants the program to run.
	Output []Item `json:"output"`
	Usage  *Usage `json:"usage"`
	// Reasoning is what the model actually used. Its Context is
	// "current_turn" or "all_turns", whatever the request asked for.
	Reasoning *Reasoning `json:"reasoning"`
	// InputTransformations lists what the server took out of the input
	// before the model saw it, and why. Checking it is how you find out
	// that reasoning items were dropped.
	InputTransformations []InputTransformation `json:"input_transformations"`
	// EndTurn, when the server sends it, says whether the model is done
	// with the turn (see Completed).
	EndTurn *bool `json:"end_turn"`
	// ServiceTier is the tier that served the request: the price goes by
	// this one, not by the one asked for ("Ramp rate limit" in the Fast mode
	// guide: a request for fast may be served, and billed, as "default").
	// Lesson 89.
	ServiceTier string `json:"service_tier"`
	// ToolUsage is what the server's own tools did for the reply. Lesson 89.
	ToolUsage ToolUsage `json:"tool_usage"`
}

// ToolUsage is what the server's own tools did for one reply, and Usage does
// not count: a web search costs so much each, beside the tokens of what it
// found.
type ToolUsage struct {
	WebSearch struct {
		Requests int `json:"num_requests"`
	} `json:"web_search"`
}

// InputTransformation is one change the server made to the input. Reasons
// for dropping a reasoning item include "turn_boundary" (an earlier turn's,
// under current_turn), "prefix_mismatch" (something before it was edited;
// GPT-6.2 on) and "model_mismatch" (made by another model family).
type InputTransformation struct {
	Action string `json:"action"` // "removed"
	ID     string `json:"id"`     // the id of the item, e.g. "rs_…"
	Reason string `json:"reason"`
	Type   string `json:"type"` // the type of the item, e.g. "reasoning"
}

// IncompleteDetails says why a reply stopped early.
type IncompleteDetails struct {
	Reason string `json:"reason"` // "max_output_tokens", "content_filter"…
}

// Usage counts the tokens of one request; it is what gets billed. Codex
// reads the same six numbers (TokenUsage in codex-api/src/sse/responses.rs).
type Usage struct {
	// InputTokens counts everything sent: the whole conversation.
	InputTokens        int `json:"input_tokens"`
	InputTokensDetails struct {
		// CachedTokens is the part of the input the server had seen before
		// and kept; it is billed at a lower price.
		CachedTokens int `json:"cached_tokens"`
		// CacheWriteTokens is the part of the input the server had not,
		// and kept for the next request: it costs more than input that is
		// not kept. The rest, InputTokens less these two, is neither.
		// Lesson 77.
		CacheWriteTokens int `json:"cache_write_tokens"`
		// CacheWriteDetails is how long it keeps them: what it keeps for
		// twelve hours costs more to keep. Lesson 89.
		CacheWriteDetails struct {
			TTL12h int `json:"ttl_12h_tokens"`
		} `json:"cache_write_tokens_details"`
	} `json:"input_tokens_details"`
	// OutputTokens counts everything the model wrote, thinking included.
	OutputTokens        int `json:"output_tokens"`
	OutputTokensDetails struct {
		// ReasoningTokens is the thinking part of OutputTokens.
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
	TotalTokens int `json:"total_tokens"`
}

// Total is TotalTokens; or, of a server that leaves it out, what it is the sum
// of. 0: the server said nothing of what it counted. Lesson 88.
func (u *Usage) Total() int {
	if u == nil {
		return 0
	}
	return cmp.Or(u.TotalTokens, u.InputTokens+u.OutputTokens)
}

// OutputText joins the text of all the assistant messages in Output, notes
// written before tool calls included. Other items, such as reasoning, are
// skipped. FinalAnswer keeps only the answer.
func (r *Response) OutputText() string {
	var b strings.Builder
	for _, it := range r.Output {
		if it.Type == "message" && it.Role == "assistant" {
			b.WriteString(it.text())
		}
	}
	return b.String()
}

// FinalAnswer joins the text of the messages in Output that are the answer
// (IsFinalAnswer). It is "" while the model is still working.
func (r *Response) FinalAnswer() string {
	var b strings.Builder
	for _, it := range r.Output {
		if it.IsFinalAnswer() {
			b.WriteString(it.text())
		}
	}
	return b.String()
}

// IsFinalAnswer reports whether it is the model's answer, not a note it
// writes while still working. The phase says which: "final_answer" is the
// answer, "commentary" and "partial_answer" are not. Older models send no
// phase; then a model message with text counts as the answer. Codex decides
// the same way (assistant_message_is_final, core/src/stream_events_utils.rs).
func (it Item) IsFinalAnswer() bool {
	if it.Type != "message" || it.Role != "assistant" {
		return false
	}
	switch it.Phase {
	case "final_answer":
		return true
	case "":
		return strings.TrimSpace(it.text()) != ""
	}
	return false // "commentary", "partial_answer"
}

// text joins the output_text parts of a message.
func (it Item) text() string {
	var b strings.Builder
	for _, p := range it.Content {
		if p.Type == "output_text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// ToolCalls returns the calls in Output, in order, of functions, of custom
// tools (Lesson 56) and of tool_search (Lesson 65): each needs its answer
// (ToolOutput) in the next request.
func (r *Response) ToolCalls() []Item {
	var calls []Item
	for _, it := range r.Output {
		if it.IsToolCall() {
			calls = append(calls, it)
		}
	}
	return calls
}

// FunctionCalls returns the function_call items in Output, in order. Each
// one needs a function_call_output with the same CallID in the next request.
func (r *Response) FunctionCalls() []Item {
	var calls []Item
	for _, it := range r.Output {
		if it.Type == "function_call" {
			calls = append(calls, it)
		}
	}
	return calls
}
