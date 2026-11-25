// Package codexapi talks to the model over the Responses API
// (POST /v1/responses). It is kcodex's counterpart of Codex's codex-api
// crate: the engine decides what to send, this package sends it and reads
// the reply.
package codexapi

// ResponsesRequest is the JSON body of POST /responses. The fields keep the
// order of Codex's ResponsesApiRequest (codex-api/src/common.rs), which puts
// the routing fields first. Lesson 1 needs four of them; later lessons add
// tools, reasoning and the rest.
type ResponsesRequest struct {
	// Model names the model that should answer.
	Model string `json:"model"`
	// Stream asks for the reply as a stream of events. Codex always sets
	// it; lesson 1 reads the reply in one piece, so it stays false here.
	Stream bool `json:"stream"`
	// Input is the whole conversation, oldest first: a list of items.
	Input []Item `json:"input"`
	// Store false tells the server to keep nothing. The model remembers
	// nothing between requests anyway, so every request carries the whole
	// conversation. The server's default is true, so the field is always
	// sent (no omitempty), like Codex does.
	Store bool `json:"store"`
}

// Item is one entry of a request's input or a response's output. Every
// entry has a Type; lesson 1 writes "message" items and also reads
// "reasoning" items in replies. Output items have the same shape as input
// items, so a reply can go into the next request as it is.
type Item struct {
	Type    string        `json:"type"`
	ID      string        `json:"id,omitempty"`     // set by the server on output items
	Status  string        `json:"status,omitempty"` // "completed", "incomplete"…
	Role    string        `json:"role,omitempty"`   // "developer", "user" or "assistant"
	Content []ContentPart `json:"content,omitempty"`
}

// ContentPart is one piece of a message. Text written by the program or the
// user is "input_text"; text written by the model is "output_text".
type ContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// DeveloperMessage is an instruction from the program: the rules the model
// should follow. Codex sends its base instructions this way, as the first
// item of the input.
func DeveloperMessage(text string) Item { return inputMessage("developer", text) }

// UserMessage is what the user typed.
func UserMessage(text string) Item { return inputMessage("user", text) }

func inputMessage(role, text string) Item {
	return Item{Type: "message", Role: role, Content: []ContentPart{{Type: "input_text", Text: text}}}
}
