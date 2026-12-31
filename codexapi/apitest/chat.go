package apitest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 31: the fake as a server that speaks Chat Completions only. The
// scripts are the same: a reply's items go out as chunks, the way such a
// server streams them, and what a Chat Completions reply cannot carry
// does not go out (a summary of the reasoning, a phase, encrypted
// reasoning). A request comes back in Prompts as the history it was made
// from, as near as the messages say.

// Chat makes the server speak Chat Completions: POST /v1/chat/completions
// (or where At says), its replies streamed in chunks. Call it before the
// first request.
func (s *Server) Chat() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chat = true
	s.path = strings.TrimSuffix(s.path, "/responses") + s.endpoint()
}

// WantReasoningBack holds the requests that have tools to DeepSeek's rule
// for its thinking mode: the reasoning of every earlier reply must come
// back, in the reasoning_content of its assistant message, or the
// request gets a 400. The rule is DeepSeek's (its guide, Thinking Mode,
// Tool Calls); the words of the 400 are the fake's.
func (s *Server) WantReasoningBack() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wantBack = true
}

// ChatRequests returns the body of each Chat Completions request received
// so far, oldest first, as it came.
func (s *Server) ChatRequests() []codexapi.ChatRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []codexapi.ChatRequest
	for _, r := range s.requests {
		if r.Chat != nil {
			out = append(out, *r.Chat)
		}
	}
	return out
}

// serveChat answers a request to Chat Completions, the at'th received.
func (s *Server) serveChat(w http.ResponseWriter, r *http.Request, at int) {
	var req codexapi.ChatRequest
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusBadRequest,
			Type: "invalid_request_error", Message: "apitest: " + err.Error()})
		return
	}
	p := chatPrompt(req)
	s.mu.Lock()
	s.requests[at].Chat, s.requests[at].Body = &req, body // Lesson 77
	s.prompts = append(s.prompts, p)
	n := len(s.prompts)
	missing := s.missingReasoning(req)
	s.mu.Unlock()

	if err := openAIsChatTerms(req); err != nil { // Lesson 108
		writeError(w, err)
		return
	}
	if err := outOfPlace(req.Messages); err != nil { // Lesson 73
		writeError(w, err)
		return
	}
	if err := modeltest.PairingError(p.Input); err != nil {
		var ae *codexapi.APIError
		errors.As(err, &ae)
		writeError(w, ae)
		return
	}
	if missing != "" {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
			Message: fmt.Sprintf("apitest: reasoning_content %q of an earlier reply did not come back", missing)})
		return
	}
	reply, ok := s.next(n, p)
	if !ok {
		http.Error(w, "no responses queued", http.StatusInternalServerError)
		return
	}
	if reply.Err != nil {
		var ae *codexapi.APIError
		if errors.As(reply.Err, &ae) {
			writeError(w, ae)
			return
		}
		hangUp()
	}
	for k, vs := range reply.Header {
		w.Header()[k] = vs
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	flush()
	enc := &chatEncoder{}
	for i, ev := range reply.Events {
		if !pass(r.Context(), reply, i) {
			return
		}
		data := enc.encode(ev)
		if text := enc.reasoning(); text != "" {
			s.mu.Lock()
			s.sent = append(s.sent, text)
			s.mu.Unlock()
		}
		if _, err := w.Write(data); err != nil {
			return
		}
		flush()
	}
	if !pass(r.Context(), reply, len(reply.Events)) {
		return
	}
	var se *codexapi.StreamError
	if errors.As(reply.End, &se) {
		_, _ = w.Write(chunk(map[string]any{"error": map[string]any{"code": se.Code, "message": se.Message}}))
		return
	}
	s.end(w, r, reply.End)
}

// outOfPlace holds messages to a rule of Chat Completions that Responses
// does not have: a "tool" message stands behind the message with its call,
// with nothing but other "tool" messages between. The words are those of
// OpenAI's API. Lesson 73.
func outOfPlace(messages []codexapi.ChatMessage) *codexapi.APIError {
	var open []string // the calls of the message before, not answered yet
	for _, m := range messages {
		if m.Role != "tool" {
			open = nil
			for _, c := range m.ToolCalls {
				open = append(open, c.ID)
			}
			continue
		}
		i := slices.Index(open, m.ToolCallID)
		if i < 0 {
			return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
				Message: "Invalid parameter: messages with role 'tool' must be a response to a preceeding message with 'tool_calls'."}
		}
		open = slices.Delete(open, i, i+1)
	}
	return nil
}

// missingReasoning is the first reasoning sent that req, which has tools,
// does not carry back, under WantReasoningBack; "" if none is missing.
// s.mu is held.
func (s *Server) missingReasoning(req codexapi.ChatRequest) string {
	if !s.wantBack || len(req.Tools) == 0 {
		return ""
	}
	back := map[string]bool{}
	for _, m := range req.Messages {
		if m.Role == "assistant" {
			back[m.ReasoningContent] = true
		}
	}
	for _, text := range s.sent {
		if !back[text] {
			return text
		}
	}
	return ""
}

// chatPrompt is the Prompt that made req, as near as its messages say:
// each assistant message is its reasoning, its text, its calls, in that
// order; a system message is the developer's.
func chatPrompt(req codexapi.ChatRequest) model.Prompt {
	p := model.Prompt{Model: req.Model, ServiceTier: req.ServiceTier}
	if req.ReasoningEffort != "" {
		p.Reasoning = &codexapi.Reasoning{Effort: req.ReasoningEffort}
	}
	if req.Verbosity != "" {
		p.Text = &codexapi.TextControls{Verbosity: req.Verbosity}
	}
	for _, t := range req.Tools {
		p.Tools = append(p.Tools, codexapi.Tool{Type: t.Type, Name: t.Function.Name,
			Description: t.Function.Description, Strict: t.Function.Strict, Parameters: t.Function.Parameters})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			p.Input = append(p.Input, codexapi.DeveloperMessage(m.Text()))
		case "user":
			p.Input = append(p.Input, chatUser(m))
		case "tool":
			p.Input = append(p.Input, codexapi.FunctionCallOutput(m.ToolCallID, m.Text()))
		case "assistant":
			if m.ReasoningContent != "" {
				p.Input = append(p.Input, codexapi.Item{Type: "reasoning",
					Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: m.ReasoningContent}}})
			}
			if m.Text() != "" {
				p.Input = append(p.Input, codexapi.Item{Type: "message", Role: "assistant",
					Content: []codexapi.ContentPart{{Type: "output_text", Text: m.Text()}}})
			}
			for _, c := range m.ToolCalls {
				p.Input = append(p.Input, codexapi.Item{Type: "function_call", CallID: c.ID,
					Name: c.Function.Name, Arguments: c.Function.Arguments})
			}
		default:
			p.Input = append(p.Input, codexapi.Item{Type: "message", Role: m.Role})
		}
	}
	return p
}

// chatUser is the user's message m was made from (Lesson 60).
func chatUser(m codexapi.ChatMessage) codexapi.Item {
	if m.Parts == nil {
		return codexapi.UserMessage(m.Text())
	}
	it := codexapi.Item{Type: "message", Role: "user"}
	for _, c := range m.Parts {
		if c.Type == "image_url" && c.ImageURL != nil {
			it.Content = append(it.Content, codexapi.ImagePart(c.ImageURL.URL))
		} else {
			it.Content = append(it.Content, codexapi.TextPart(c.Text))
		}
	}
	return it
}

// chatEncoder writes a script's events as Chat Completions chunks.
type chatEncoder struct {
	id       string
	streamed map[string]bool // items whose text went out in deltas
	calls    int             // the calls written so far
	text     string          // the reasoning of the last event, if it had some
}

// reasoning is the reasoning the last event wrote, whole, if it wrote some.
func (e *chatEncoder) reasoning() string { return e.text }

// encode writes ev: a text delta as a chunk with content, a reasoning one
// with reasoning_content; an item done as the chunks of what is not out
// yet (a call: its id and name, then its arguments in two pieces);
// Completed as the finish_reason, the usage, [DONE]. A summary of the
// reasoning has no Chat form, and is not written.
func (e *chatEncoder) encode(ev codexapi.Event) []byte {
	e.text = ""
	if e.streamed == nil {
		e.streamed = map[string]bool{}
	}
	delta := func(d map[string]any) []byte {
		return chunk(map[string]any{"id": e.id, "object": "chat.completion.chunk",
			"choices": []any{map[string]any{"index": 0, "delta": d}}})
	}
	switch ev := ev.(type) {
	case codexapi.Created:
		e.id = ev.ResponseID
	case codexapi.OutputTextDelta:
		e.streamed[ev.ItemID] = true
		return delta(map[string]any{"content": ev.Delta})
	case codexapi.ReasoningTextDelta:
		e.streamed[ev.ItemID] = true
		return delta(map[string]any{"reasoning_content": ev.Delta})
	case codexapi.OutputItemDone:
		it := ev.Item
		switch it.Type {
		case "message":
			if !e.streamed[it.ID] {
				return delta(map[string]any{"content": text(it.Content, "output_text")})
			}
		case "reasoning":
			e.text = text(it.Content, "reasoning_text")
			if e.text != "" && !e.streamed[it.ID] {
				return delta(map[string]any{"reasoning_content": e.text})
			}
		case "function_call":
			n := e.calls
			e.calls++
			half := len(it.Arguments) / 2
			first := delta(map[string]any{"tool_calls": []any{map[string]any{"index": n, "id": it.CallID,
				"type": "function", "function": map[string]any{"name": it.Name, "arguments": it.Arguments[:half]}}}})
			rest := delta(map[string]any{"tool_calls": []any{map[string]any{"index": n,
				"function": map[string]any{"arguments": it.Arguments[half:]}}}})
			return append(first, rest...)
		}
	case codexapi.Completed:
		reason := "stop"
		if e.calls > 0 {
			reason = "tool_calls"
		}
		out := chunk(map[string]any{"id": e.id, "choices": []any{map[string]any{"index": 0,
			"delta": map[string]any{}, "finish_reason": reason}}})
		if u := ev.Usage; u != nil {
			out = append(out, chunk(map[string]any{"id": e.id, "choices": []any{}, "usage": map[string]any{
				"prompt_tokens": u.InputTokens, "completion_tokens": u.OutputTokens, "total_tokens": u.TotalTokens,
				"prompt_tokens_details":     map[string]any{"cached_tokens": u.InputTokensDetails.CachedTokens},
				"completion_tokens_details": map[string]any{"reasoning_tokens": u.OutputTokensDetails.ReasoningTokens}}})...)
		}
		return append(out, "data: [DONE]\n\n"...)
	}
	return nil
}

// text joins the parts of kind kind.
func text(parts []codexapi.ContentPart, kind string) string {
	var b strings.Builder
	for _, c := range parts {
		if c.Type == kind {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// chunk writes data on a "data:" line, then a blank line.
func chunk(data map[string]any) []byte {
	b, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	return []byte("data: " + string(b) + "\n\n")
}
