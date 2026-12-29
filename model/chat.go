package model

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// Chat is the model behind a server that speaks Chat Completions only
// (POST /chat/completions), not the Responses API. The engine hands it
// the same Prompt; Chat writes the history as messages, and reads the
// reply back into the same events, so nothing that uses a Model changes.
// Lesson 31.
//
// Codex had the same until February 2026 (wire_api = "chat"), then took
// it out: it held back new features. kcodex keeps it, an extension of its
// own: some services still speak nothing else. What it cannot send that
// way, Chat refuses with *Unsupported; it never leaves it out and sends
// the rest, as Codex did.
type Chat struct {
	Client *codexapi.Client
}

// Stream sends one request to /chat/completions, streamed.
func (m Chat) Stream(ctx context.Context, p Prompt) (Stream, error) {
	req, err := chatRequest(p)
	if err != nil {
		return nil, err
	}
	s, err := m.Client.ChatStream(ctx, req)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Unsupported is a Prompt asking for what Chat does not send over Chat
// Completions: What names it. Some of it the API has no place for: a
// summary of the reasoning, Responses Lite, a Responses server's
// encrypted reasoning. Some of it OpenAI's Chat Completions has, and not
// every server that speaks it does, and kcodex writes none of it yet: a
// custom tool, tool_choice, parallel_tool_calls. Sending the rest would
// leave it out with nobody told: a tool the model never sees, a summary that never
// comes. Sending it again cannot help (Classify: Fatal).
type Unsupported struct {
	What string
}

func (e *Unsupported) Error() string {
	return "cannot send over Chat Completions: " + e.What
}

// chatRequest is the body p makes, as Chat Completions takes it:
//
//   - the developer's messages are "system" messages: "developer" is
//     OpenAI's newer name, which not every server knows;
//   - what the model wrote in one reply, its reasoning, its text, its
//     calls, is one assistant message: the reasoning as text in
//     reasoning_content, the calls in tool_calls;
//   - a picture in a message of the user's is an "image_url" part, the
//     words around it "text" parts (Lesson 60);
//   - a call's output is a "tool" message, its text: a picture in it is
//     refused (Lesson 59);
//   - a call of a custom tool, which a session that comes from a
//     Responses server has in its history (Lesson 56), is a call of a
//     function whose one argument, input, is the text;
//   - the tools are functions, nested in "function";
//   - the effort goes at the top, reasoning_effort;
//   - Meta goes in the headers only: Chat Completions' metadata field is
//     not client_metadata, and a server may refuse what it does not know.
//
// It changes nothing p points to.
func chatRequest(p Prompt) (codexapi.ChatRequest, error) {
	req := codexapi.ChatRequest{Model: p.Model, ServiceTier: p.ServiceTier, TurnState: p.TurnState}
	switch {
	case p.ResponsesLite:
		return req, &Unsupported{"a Responses Lite request"}
	case p.Reasoning != nil && p.Reasoning.Summary != "":
		return req, &Unsupported{"a summary of the reasoning (reasoning.summary)"}
	case p.Reasoning != nil && p.Reasoning.Context != "":
		return req, &Unsupported{"which turns' reasoning the model reads (reasoning.context)"}
	case p.ToolChoice != nil: // Lesson 49
		return req, &Unsupported{"which tools the model may call (tool_choice)"}
	case p.ParallelToolCalls != nil: // Lesson 49
		return req, &Unsupported{"whether one reply may hold several calls (parallel_tool_calls)"}
	}
	if p.Reasoning != nil {
		req.ReasoningEffort = p.Reasoning.Effort
	}
	if p.Text != nil {
		req.Verbosity = p.Text.Verbosity
	}
	if p.Meta != nil { // Lesson 30
		req.Header = p.Meta.Header()
	}
	for _, t := range p.Tools {
		if t.Type != "function" {
			return req, &Unsupported{fmt.Sprintf("a tool of type %q (%s)", t.Type, t.Name)}
		}
		req.Tools = append(req.Tools, codexapi.ChatTool{Type: "function", Function: codexapi.ChatFunction{
			Name: t.Name, Description: t.Description, Parameters: t.Parameters, Strict: t.Strict}})
	}
	var err error
	req.Messages, err = messages(p.Input)
	return req, err
}

// messages is the history as Chat Completions' messages. The items one
// reply of the model made, its reasoning, its message, its calls, become
// one assistant message, as the reply came; a second message of the
// model's starts a new one.
func messages(input []codexapi.Item) ([]codexapi.ChatMessage, error) {
	var out []codexapi.ChatMessage
	var reply *codexapi.ChatMessage // the assistant message being made
	flush := func() {
		if reply != nil {
			out = append(out, *reply)
			reply = nil
		}
	}
	answered, said := map[string]bool{}, 0
	for _, it := range input {
		switch {
		case it.Type == "message" && it.Role == "assistant":
			text, err := plainText(it)
			if err != nil {
				return nil, err
			}
			if reply != nil && (reply.Content != nil || reply.ToolCalls != nil) {
				flush()
			}
			if reply == nil {
				reply = &codexapi.ChatMessage{Role: "assistant"}
			}
			reply.Content = &text // its phase has nowhere to go: Chat has none
		case it.Role == "user" && slices.ContainsFunc(it.Content, isPicture): // Lesson 60
			flush()
			parts, err := chatParts(it)
			if err != nil {
				return nil, err
			}
			out = append(out, codexapi.ChatMessage{Role: "user", Parts: parts})
		case it.Type == "message":
			text, err := plainText(it)
			if err != nil {
				return nil, err
			}
			role := it.Role
			switch role {
			case "developer", "system":
				role = "system"
			case "user":
			default:
				return nil, &Unsupported{fmt.Sprintf("a message from %q", it.Role)}
			}
			flush()
			out = append(out, codexapi.ChatMessage{Role: role, Content: &text})
		case it.Type == "reasoning":
			text, err := reasoningText(it)
			if err != nil {
				return nil, err
			}
			if reply != nil && (reply.Content != nil || reply.ToolCalls != nil) {
				flush() // reasoning comes first in a reply: this is the next one's
			}
			if reply == nil {
				reply = &codexapi.ChatMessage{Role: "assistant"}
			}
			reply.ReasoningContent += text
		case it.IsToolCall():
			if it.QualifiedName() != it.Name { // Lesson 47: Chat has no namespaces
				return nil, &Unsupported{fmt.Sprintf("a call to a tool in a namespace (%s)", it.QualifiedName())}
			}
			if reply == nil {
				reply = &codexapi.ChatMessage{Role: "assistant"}
			}
			arguments, err := chatArguments(it)
			if err != nil {
				return nil, err
			}
			reply.ToolCalls = append(reply.ToolCalls, codexapi.ChatToolCall{ID: it.CallID, Type: "function",
				Function: codexapi.ChatFunctionCall{Name: it.Name, Arguments: arguments}})
		case it.IsToolOutput():
			flush()
			output, err := chatOutput(it)
			if err != nil {
				return nil, err
			}
			id := it.CallID
			if cell, _, ok := it.Notice(); ok && answered[id] {
				said++
				ask := noticed(cell, said)
				id, out = ask.ToolCalls[0].ID, append(out, ask)
			}
			answered[id] = true
			out = append(out, codexapi.ChatMessage{Role: "tool", ToolCallID: id, Content: &output})
		case it.IsContextOutput(): // Lesson 82
			// A "tool" message has to answer a call. So it is the user's,
			// between marks that say it is from elsewhere.
			flush()
			output, err := chatOutput(it)
			if err != nil {
				return nil, err
			}
			output = fragment.External(it.Name, output)
			out = append(out, codexapi.ChatMessage{Role: "user", Content: &output})
		default:
			// configuration_update, additional_tools (Lesson 25), and any
			// kind to come.
			return nil, &Unsupported{fmt.Sprintf("an item of type %q", it.Type)}
		}
	}
	flush()
	return out, nil
}

// noticed is what comes before the n'th thing a script said by itself, a
// second output of its call (codexapi.ScriptNotice). In Chat Completions the
// "tool" messages stand right behind the message with their calls, one for
// each, and OpenAI's answers 400 to any other. So this is written as if the
// model had asked after the script, cell, just then: a call of wait, which it
// has if a script can run on. As a "user" message the words would be sent
// with less ado, and would be the user's. Lesson 73.
//
// The history has nothing of the call. It is the same one each time the
// history is sent, for that only gets longer: what the server has cached of
// it stays good.
func noticed(cell, n int) codexapi.ChatMessage {
	return codexapi.ChatMessage{Role: "assistant", ToolCalls: []codexapi.ChatToolCall{{ID: fmt.Sprintf("notice_%d", n), Type: "function",
		Function: codexapi.ChatFunctionCall{Name: "wait", Arguments: fmt.Sprintf(`{"cell_id":"%d"}`, cell)}}}}
}

// chatArguments are the arguments of call it in Chat Completions, where
// few servers know custom tools: the text of such a call as the function
// takes it that apply_patch is for a model without them, {"input": …}.
// Lesson 56.
func chatArguments(it codexapi.Item) (string, error) {
	if it.Type != "custom_tool_call" {
		return it.Arguments, nil
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // <, > and & as they are: a patch has many
	err := enc.Encode(struct {
		Input string `json:"input"`
	}{it.Input})
	return strings.TrimSuffix(b.String(), "\n"), err
}

// chatOutput is the result of a call as a "tool" message holds it: text,
// and OpenAI's Chat Completions takes nothing else there. An image is
// refused: "[image]" in its place would have the model talk of a picture
// it never saw. Lesson 59. A session sends none this way: what goes out
// has a line in its place, which says why (Capabilities.ToolImages,
// Lesson 60).
func chatOutput(it codexapi.Item) (string, error) {
	r := it.Result()
	if r.HasImage() {
		return "", &Unsupported{"an image in a tool's result"}
	}
	return r.String(), nil
}

func isPicture(c codexapi.ContentPart) bool { return c.Type == "input_image" }

// chatParts is the content of message it, a user's with a picture in it,
// part by part. A picture that is not in the message, one uploaded before
// say, is refused: there is nothing to send.
func chatParts(it codexapi.Item) ([]codexapi.ChatPart, error) {
	var out []codexapi.ChatPart
	for _, c := range it.Content {
		switch {
		case c.Type == "input_text":
			out = append(out, codexapi.ChatPart{Type: "text", Text: c.Text})
		case isPicture(c) && c.ImageURL != "":
			out = append(out, codexapi.ChatPart{Type: "image_url", ImageURL: &codexapi.ChatImageURL{URL: c.ImageURL}})
		default:
			return nil, &Unsupported{fmt.Sprintf("a message part of type %q", c.Type)}
		}
	}
	return out, nil
}

// plainText is the text of message it: its parts joined. A part that is
// not text is refused.
func plainText(it codexapi.Item) (string, error) {
	var b strings.Builder
	for _, c := range it.Content {
		switch c.Type {
		case "input_text", "output_text":
			b.WriteString(c.Text)
		default:
			return "", &Unsupported{fmt.Sprintf("a message part of type %q", c.Type)}
		}
	}
	return b.String(), nil
}

// reasoningText is the reasoning of it as text: what a Chat Completions
// server sent (reasoning_text parts). A reasoning item a Responses server
// made, its thinking encrypted, has no text to send.
func reasoningText(it codexapi.Item) (string, error) {
	var b strings.Builder
	for _, c := range it.Content {
		if c.Type == "reasoning_text" {
			b.WriteString(c.Text)
		}
	}
	if b.Len() == 0 && (it.EncryptedContent != "" || len(it.Summary) > 0) {
		return "", &Unsupported{"reasoning a Responses server made (encrypted_content)"}
	}
	return b.String(), nil
}
