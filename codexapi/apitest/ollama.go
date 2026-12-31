package apitest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 108: a server that speaks the Responses API, and does not read all that OpenAI's does.
// No Ollama runs here: this is what its source does with a conversation (openai/responses.go,
// ollama/ollama at 41fe6e0, 2026-12), as far as kcodex's items go.

// Ollama has the server take a conversation as Ollama does, from here on: a type that it does
// not know it refuses, in its words; a search, and what is encrypted, it takes, and the model
// gets nothing of them. The model's template is an old one, which knows a system, a user, an
// assistant and a tool: what a developer says it leaves out (template/template.go). What the
// model thought it writes in its own way too (ollamaSays).
func (s *Server) Ollama() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ollama = true
}

// Heard is what the model got of each request that was taken, a line for each thing.
func (s *Server) Heard() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.heard)
}

// ollamaSays is ev as Ollama has it: what the model thought (reasoning_text, as a test says it) is
// the summary, and once more, word for word, the encrypted_content: "Plain text for now"
// (ToResponse, finishReasoning).
func ollamaSays(ev codexapi.Event) codexapi.Event {
	switch e := ev.(type) {
	case codexapi.OutputItemDone:
		if it := &e.Item; it.Type == "reasoning" && it.EncryptedContent == "" && len(it.Content) > 0 {
			for _, p := range it.Content {
				it.EncryptedContent += p.Text
			}
			it.Summary, it.Content = []codexapi.ContentPart{{Type: "summary_text", Text: it.EncryptedContent}}, nil
		}
		return e
	case codexapi.ReasoningTextDelta:
		return codexapi.ReasoningSummaryTextDelta{ItemID: e.ItemID, Delta: e.Delta}
	}
	return ev
}

// ollamas is Ollama's 400 to the request, or nil, and then the model has heard it.
func (s *Server) ollamas(body []byte) *codexapi.APIError {
	bad := func(i int, format string, args ...any) *codexapi.APIError {
		return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Message: fmt.Sprintf("input[%d]: ", i) + fmt.Sprintf(format, args...)}
	}
	var req struct {
		Input []codexapi.Item `json:"input"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Message: err.Error()}
	}
	var heard []string
	for i, it := range req.Input {
		name := it.Name
		if it.Namespace != "" { // qualifyNamespaceToolName
			name = it.Namespace + "." + name
		}
		switch it.Type {
		case "message":
			if it.Role == "developer" {
				continue
			}
			var text []string
			for _, p := range it.Content {
				text = append(text, p.Text)
			}
			heard = append(heard, it.Role+": "+strings.Join(text, ""))
		case "reasoning":
			for _, p := range slices.Concat(it.Summary, it.Content) { // and nothing of encrypted_content
				heard = append(heard, "thinking: "+p.Text)
			}
		case "function_call":
			if !json.Valid([]byte(it.Arguments)) || !strings.HasPrefix(strings.TrimSpace(it.Arguments), "{") {
				return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Message: "failed to parse function call arguments: " + it.Arguments}
			}
			heard = append(heard, "call "+name+": "+it.Arguments)
		case "custom_tool_call":
			if strings.TrimSpace(it.CallID) == "" {
				return bad(i, "custom tool call requires a non-empty call_id")
			}
			heard = append(heard, "call "+name+": "+it.Input)
		case "tool_search_call":
			heard = append(heard, "call tool_search: "+it.Arguments)
		case "function_call_output", "custom_tool_call_output":
			if it.CallID == "" && it.Name == "" {
				return bad(i, "standalone function output is missing name")
			}
			heard = append(heard, "tool: "+it.Output)
		case "tool_search_output":
			heard = append(heard, "tool: "+string(it.Tools))
		case "web_search_call":
			// "Built-in tool calls are history metadata."
		case "agent_message", "compaction", "compaction_trigger":
		default:
			return bad(i, "unknown input item type: %q", it.Type)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heard = append(s.heard, heard)
	return nil
}
