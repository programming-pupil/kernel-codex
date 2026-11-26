package codexapi

import "strings"

// Response is the reply to a request sent with stream false.
type Response struct {
	ID string `json:"id"`
	// Status is "completed" when the reply is whole, "incomplete" when it
	// was cut short (IncompleteDetails says why, e.g. the output limit).
	Status            string             `json:"status"`
	IncompleteDetails *IncompleteDetails `json:"incomplete_details"`
	// Model is the model that answered. It can differ from the one asked for.
	Model string `json:"model"`
	// Output is what the model wrote, as a list of items: a "reasoning"
	// item for its thinking, a "message" item for its answer, and
	// "function_call" items for the tools it wants the program to run.
	Output []Item `json:"output"`
	Usage  *Usage `json:"usage"`
}

// IncompleteDetails says why a reply stopped early.
type IncompleteDetails struct {
	Reason string `json:"reason"` // "max_output_tokens", "content_filter"…
}

// Usage counts the tokens of one request; it is what gets billed. Codex
// reads the same five numbers (TokenUsage in codex-api/src/sse/responses.rs).
type Usage struct {
	// InputTokens counts everything sent: the whole conversation.
	InputTokens        int `json:"input_tokens"`
	InputTokensDetails struct {
		// CachedTokens is the part of the input the server had seen before
		// and kept; it is billed at a lower price.
		CachedTokens int `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	// OutputTokens counts everything the model wrote, thinking included.
	OutputTokens        int `json:"output_tokens"`
	OutputTokensDetails struct {
		// ReasoningTokens is the thinking part of OutputTokens.
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
	TotalTokens int `json:"total_tokens"`
}

// OutputText joins the text of the assistant messages in Output: the answer.
// Other items, such as reasoning, are skipped.
func (r *Response) OutputText() string {
	var b strings.Builder
	for _, it := range r.Output {
		if it.Type != "message" || it.Role != "assistant" {
			continue
		}
		for _, p := range it.Content {
			if p.Type == "output_text" {
				b.WriteString(p.Text)
			}
		}
	}
	return b.String()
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
