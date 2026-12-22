package codexapi

import (
	"context"
	"encoding/json"
	"net/http"
)

// Lesson 31: Chat Completions, the API before Responses (POST
// /chat/completions). Codex spoke it until February 2026, when it was
// taken out (pull request 10157); kcodex keeps it, for the servers that
// speak nothing else. Where Responses has a list of typed items, Chat
// Completions has messages: who said it (role), what (content), and the
// tool calls of the model's message. This file is the wire format; what
// the engine's history becomes in it is the model package's business
// (model.Chat), as Codex kept it in codex-api/src/requests/chat.rs before
// it was taken out.

// ChatRequest is the JSON body of POST /chat/completions.
type ChatRequest struct {
	Model    string        `json:"model"`
	Messages []ChatMessage `json:"messages"`
	Tools    []ChatTool    `json:"tools,omitempty"`
	// ReasoningEffort is the effort, at the top level: Chat Completions
	// has no reasoning object, and no summary of the reasoning to ask for.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	ServiceTier     string `json:"service_tier,omitempty"`
	Verbosity       string `json:"verbosity,omitempty"`
	// Store false: keep nothing. OpenAI's default here depends on the
	// project's settings (the Responses default is true), so it is always
	// sent, as with Responses.
	Store  bool `json:"store"`
	Stream bool `json:"stream"`
	// StreamOptions asks for the token counts in a streamed reply: without
	// include_usage, a streamed reply has none.
	StreamOptions *ChatStreamOptions `json:"stream_options,omitempty"`

	// Header and TurnState go with the request, not in its body, as with
	// ResponsesRequest (Lesson 30).
	Header    http.Header `json:"-"`
	TurnState *TurnState  `json:"-"`
}

// ChatStreamOptions is the "stream_options" request field.
type ChatStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// ChatMessage is one message of the conversation. Role is "system",
// "user", "assistant" or "tool". Content is text; an assistant message
// that only calls tools has none, and sends null. A "tool" message is the
// result of the call ToolCallID.
type ChatMessage struct {
	Role    string  `json:"role"`
	Content *string `json:"content"`
	// ReasoningContent is the model's reasoning, as text, sent back with
	// the assistant message it came with. Not OpenAI's field: OpenAI's
	// Chat Completions returns no reasoning. DeepSeek returns it under
	// this name, and wants it back in every request that has tools, or
	// answers 400 (its guide, Thinking Mode, Tool Calls).
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []ChatToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
}

// Text is a message's content as a string: "" for null.
func (m ChatMessage) Text() string {
	if m.Content == nil {
		return ""
	}
	return *m.Content
}

// ChatToolCall is one call in an assistant message. ID pairs it with the
// "tool" message that answers it: the call_id of Responses.
type ChatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"` // "function"
	Function ChatFunctionCall `json:"function"`
}

// ChatFunctionCall is the function a call names, and its arguments: a
// string that holds JSON, as in Responses.
type ChatFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ChatTool is one tool the model may call. Responses puts the function's
// fields at the top of the tool; Chat Completions nests them in
// "function".
type ChatTool struct {
	Type     string       `json:"type"` // "function"
	Function ChatFunction `json:"function"`
}

// ChatFunction is a function tool, as Chat Completions takes it.
type ChatFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"`
}

// ChatStream sends req with stream true, and include_usage, to the
// server's /chat/completions, and returns the reply as it arrives: the
// same events a Responses reply gives (ChatStream's decoder puts them
// together from the chunks). An error means there is no reply, as with
// Stream.
func (c *Client) ChatStream(ctx context.Context, req ChatRequest) (*EventStream, error) {
	req.Stream = true
	req.StreamOptions = &ChatStreamOptions{IncludeUsage: true}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out := outgoing{path: "/chat/completions", body: body, stream: true, header: req.Header,
		turnState: req.TurnState}
	return c.stream(ctx, out, &chatDecoder{})
}
