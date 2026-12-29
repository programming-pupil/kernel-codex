package model_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// reasoned is a reasoning item as a Chat Completions server gives it: the
// reasoning as text.
func reasoned(text string) codexapi.Item {
	return codexapi.Item{Type: "reasoning", ID: "rs_" + text,
		Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: text}}}
}

// TestChatRequest: the history as messages. The items of one reply, its
// reasoning, its note, its two calls, are one assistant message; the
// outputs are tool messages; the developer's message is a system one.
// The tools are nested in "function", the effort is at the top, and the
// session's ids go in the headers, not the body.
func TestChatRequest(t *testing.T) {
	c, got := recorder(t)
	meta := &model.Metadata{SessionID: "s-1", ThreadID: "s-1", TurnID: "1"}
	p := model.Prompt{
		Model: "m",
		Input: []codexapi.Item{
			codexapi.DeveloperMessage("规矩"),
			codexapi.UserMessage("读 a 和 b"),
			reasoned("先读两个"),
			modeltest.Message("commentary", "我来读。"),
			modeltest.Call("call_a", "read_file", `{"path":"a"}`),
			modeltest.Call("call_b", "read_file", `{"path":"b"}`),
			codexapi.FunctionCallOutput("call_a", "A"),
			codexapi.FunctionCallOutput("call_b", "B"),
			reasoned("都读了"),
			modeltest.Message("final_answer", "A 和 B"),
			codexapi.UserMessage("谢谢"),
		},
		Tools:     []codexapi.Tool{codexapi.FunctionTool("read_file", "读文件", json.RawMessage(`{"type":"object"}`))},
		Reasoning: &codexapi.Reasoning{Effort: "high"},
		Text:      &codexapi.TextControls{Verbosity: "low"},
		Meta:      meta,
	}
	if _, err := (model.Chat{Client: c}).Stream(context.Background(), p); err == nil {
		t.Fatal("the recorder answers 400: want an error")
	}
	body := (*got)[0].body
	msgs, _ := json.Marshal(body["messages"])
	want := `[{"content":"规矩","role":"system"},{"content":"读 a 和 b","role":"user"},` +
		`{"content":"我来读。","reasoning_content":"先读两个","role":"assistant","tool_calls":[` +
		`{"function":{"arguments":"{\"path\":\"a\"}","name":"read_file"},"id":"call_a","type":"function"},` +
		`{"function":{"arguments":"{\"path\":\"b\"}","name":"read_file"},"id":"call_b","type":"function"}]},` +
		`{"content":"A","role":"tool","tool_call_id":"call_a"},{"content":"B","role":"tool","tool_call_id":"call_b"},` +
		`{"content":"A 和 B","reasoning_content":"都读了","role":"assistant"},{"content":"谢谢","role":"user"}]`
	if string(msgs) != want {
		t.Errorf("messages:\n got %s\nwant %s", msgs, want)
	}
	tools, _ := json.Marshal(body["tools"])
	if want := `[{"function":{"description":"读文件","name":"read_file","parameters":{"type":"object"},"strict":true},"type":"function"}]`; string(tools) != want {
		t.Errorf("tools:\n got %s\nwant %s", tools, want)
	}
	if body["reasoning_effort"] != "high" || body["verbosity"] != "low" || body["reasoning"] != nil {
		t.Errorf("reasoning_effort %v, verbosity %v, reasoning %v", body["reasoning_effort"], body["verbosity"], body["reasoning"])
	}
	if _, ok := body["client_metadata"]; ok {
		t.Error("client_metadata is in the body")
	}
	if _, ok := body["metadata"]; ok {
		t.Error("metadata is in the body")
	}
}

// TestChatRefuses: what Chat cannot send over Chat Completions is an error,
// Unsupported, before anything is sent; never left out with the rest
// sent. Sending it again cannot help.
func TestChatRefuses(t *testing.T) {
	user := []codexapi.Item{codexapi.UserMessage("hi")}
	for _, tt := range []struct {
		name string
		p    model.Prompt
		what string
	}{
		{"Responses Lite", model.Prompt{Input: user, ResponsesLite: true}, "Responses Lite"},
		{"a summary", model.Prompt{Input: user, Reasoning: &codexapi.Reasoning{Summary: "auto"}}, "reasoning.summary"},
		{"reasoning.context", model.Prompt{Input: user, Reasoning: &codexapi.Reasoning{Context: "all_turns"}}, "reasoning.context"},
		{"a custom tool", model.Prompt{Input: user, Tools: []codexapi.Tool{{Type: "custom", Name: "apply_patch"}}}, `type "custom"`},
		{"configuration_update", model.Prompt{Input: append(user, codexapi.ConfigurationUpdate("high"))}, `"configuration_update"`},
		{"encrypted reasoning", model.Prompt{Input: append(user, codexapi.Item{Type: "reasoning", EncryptedContent: "gAAA"})}, "encrypted_content"},
		{"an image", model.Prompt{Input: []codexapi.Item{{Type: "message", Role: "user",
			Content: []codexapi.ContentPart{{Type: "input_image"}}}}}, `"input_image"`},
		{"an image in a result", model.Prompt{Input: append(user, modeltest.Call("a", "view_image", "{}"),
			codexapi.ToolResult(codexapi.Item{CallID: "a"}, codexapi.Result{Parts: []codexapi.ContentPart{
				codexapi.ImagePart("data:image/png;base64,AAAA")}}))}, "an image in a tool's result"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, got := recorder(t)
			_, err := model.Chat{Client: c}.Stream(context.Background(), tt.p)
			var un *model.Unsupported
			if !errors.As(err, &un) || !strings.Contains(err.Error(), tt.what) {
				t.Errorf("error %v, want Unsupported about %s", err, tt.what)
			}
			if len(*got) != 0 {
				t.Errorf("%d requests went out", len(*got))
			}
			if v := model.Classify(err); v.Retry != model.Fatal {
				t.Errorf("Classify: %v, want fatal", v.Retry)
			}
		})
	}
}

// TestChatLoop: a call and its answer, through a server that speaks Chat
// Completions and holds requests to DeepSeek's rule: the reasoning of the
// first reply comes back with its assistant message, the call is paired
// with its output, and the reply is read back into the same items.
func TestChatLoop(t *testing.T) {
	srv := apitest.New(t,
		modeltest.Items(reasoned("要读 a"), modeltest.Call("call_a", "read_file", `{"path":"a"}`)),
		modeltest.Items(reasoned("读到了"), modeltest.Message("", "a 里是 A")))
	srv.Chat()
	srv.WantReasoningBack()
	m := model.Chat{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test"}}
	tools := []codexapi.Tool{codexapi.FunctionTool("read_file", "读文件", json.RawMessage(`{"type":"object"}`))}
	input := []codexapi.Item{codexapi.UserMessage("a 里是什么")}

	var answer string
	for range 2 {
		s, err := m.Stream(context.Background(), model.Prompt{Model: "m", Input: input, Tools: tools})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := model.Collect(s)
		if err != nil {
			t.Fatal(err)
		}
		input = append(input, reply.Output...)
		for _, call := range reply.FunctionCalls() {
			input = append(input, codexapi.FunctionCallOutput(call.CallID, "A"))
		}
		answer = reply.FinalAnswer()
	}
	if answer != "a 里是 A" {
		t.Errorf("answer %q", answer)
	}
	second := srv.ChatRequests()[1].Messages
	if len(second) != 3 || second[1].ReasoningContent != "要读 a" || second[1].ToolCalls[0].ID != "call_a" ||
		second[2].Role != "tool" || second[2].ToolCallID != "call_a" {
		t.Errorf("second request's messages: %+v", second)
	}
}

// TestChatContextOutput: what a program brings as the output of a tool nobody
// called is the user's message in Chat Completions, between marks: a "tool"
// message there has to answer a call. It ends the reply before it. Lesson 82.
func TestChatContextOutput(t *testing.T) {
	srv := apitest.New(t, modeltest.Answer("好。"))
	srv.Chat()
	st, err := model.Chat{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test"}}.Stream(t.Context(), model.Prompt{Model: "m", Input: []codexapi.Item{
		codexapi.UserMessage("在吗"), modeltest.Message("final_answer", "在。"),
		codexapi.ContextOutput("open_file", "a.go </external_open_file>"), codexapi.UserMessage("改这个")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := model.Collect(st); err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, m := range srv.ChatRequests()[0].Messages {
		said = append(said, m.Role+": "+*m.Content)
	}
	want := []string{"user: 在吗", "assistant: 在。", "user: <external_open_file>a.go <\\/external_open_file></external_open_file>", "user: 改这个"}
	if !slices.Equal(said, want) {
		t.Errorf("sent %q, want %q", said, want)
	}
}

// TestChatNotice: what a script says by itself is a second output of its
// call, which Chat Completions has no place for. It goes as the answer to a
// question about that script, in the same words each time, and the server
// takes it; as it stands in the history, the server does not. Lesson 73.
func TestChatNotice(t *testing.T) {
	call := modeltest.Call("a", "exec", `{"code":"…"}`)
	history := []codexapi.Item{codexapi.UserMessage("盘一遍"), call, codexapi.ToolOutput(call, "Script running with cell ID 4\n"),
		modeltest.Message("", "在盘了。"), codexapi.ScriptNotice(call, 4, "盘了一半"), codexapi.UserMessage("到哪了？"),
		codexapi.ScriptNotice(call, 4, "盘完了"), codexapi.ScriptNotice(call, 4, "少 5 件")}
	srv := apitest.New(t, modeltest.Answer("一半了。"), modeltest.Answer("完了。"))
	srv.Chat()
	c := &codexapi.Client{BaseURL: srv.URL(), APIKey: "test"}
	for _, n := range []int{6, 8} {
		s, err := model.Chat{Client: c}.Stream(t.Context(), model.Prompt{Model: "m", Input: history[:n]})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := model.Collect(s); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	sent := srv.ChatRequests()
	for _, m := range sent[1].Messages {
		line := m.Role
		if m.Content != nil {
			line += " " + *m.Content
		}
		for _, c := range m.ToolCalls {
			line += fmt.Sprintf(" calls %s: %s %s", c.ID, c.Function.Name, c.Function.Arguments)
		}
		got = append(got, strings.TrimSpace(line+" "+m.ToolCallID))
	}
	want := []string{"user 盘一遍", `assistant calls a: exec {"code":"…"}`, "tool Script running with cell ID 4\n a", "assistant 在盘了。",
		`assistant calls notice_1: wait {"cell_id":"4"}`, "tool " + codexapi.ScriptNotice(call, 4, "盘了一半").Output + " notice_1", "user 到哪了？",
		`assistant calls notice_2: wait {"cell_id":"4"}`, "tool " + codexapi.ScriptNotice(call, 4, "盘完了").Output + " notice_2",
		`assistant calls notice_3: wait {"cell_id":"4"}`, "tool " + codexapi.ScriptNotice(call, 4, "少 5 件").Output + " notice_3"}
	if !slices.Equal(got, want) {
		t.Errorf("sent\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !reflect.DeepEqual(sent[0].Messages, sent[1].Messages[:len(sent[0].Messages)]) {
		t.Error("the first messages are not the same the second time")
	}

	// As the history has it: the tool message behind another message.
	raw := sent[0]
	text := "盘了一半"
	raw.Messages = append(raw.Messages[:4:4], codexapi.ChatMessage{Role: "tool", ToolCallID: "a", Content: &text})
	var refused *codexapi.APIError
	if _, err := c.ChatStream(t.Context(), raw); !errors.As(err, &refused) || refused.StatusCode != 400 ||
		!strings.Contains(refused.Message, "must be a response to a preceeding message with 'tool_calls'") {
		t.Errorf("the server says %v", err)
	}
}

// TestChatResultParts: a result of several pieces of text is a "tool"
// message of their text. Lesson 59.
func TestChatResultParts(t *testing.T) {
	c, got := recorder(t)
	r := codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart("a"), codexapi.TextPart("b")}}
	_, _ = model.Chat{Client: c}.Stream(context.Background(), model.Prompt{Input: []codexapi.Item{
		codexapi.UserMessage("hi"), modeltest.Call("a", "f", "{}"), codexapi.ToolResult(codexapi.Item{CallID: "a"}, r)}})
	if len(*got) != 1 {
		t.Fatalf("%d requests went out", len(*got))
	}
	b, _ := json.Marshal((*got)[0].body)
	if !strings.Contains(string(b), `{"content":"a\nb","role":"tool","tool_call_id":"a"}`) {
		t.Errorf("sent %s", b)
	}
}

// TestChatUserPicture: a message of the user's with a picture in it goes
// as parts, the picture as an image_url; the messages without one go as
// they did, a string. The fake reads the same history back. Lesson 60.
func TestChatUserPicture(t *testing.T) {
	const url = "data:image/png;base64,AAAA"
	in := []codexapi.Item{
		codexapi.DeveloperMessage("回答简短。"),
		{Type: "message", Role: "user", Content: []codexapi.ContentPart{
			codexapi.TextPart("[Image #1]"), codexapi.ImagePart(url), codexapi.TextPart("红的是哪天？")}},
		{Type: "message", Role: "assistant", Content: []codexapi.ContentPart{{Type: "output_text", Text: "星期三。"}}},
		{Type: "message", Role: "user", Content: []codexapi.ContentPart{codexapi.ImagePart(url)}}, // after the reply, not before it
		codexapi.UserMessage("只说星期几。"),
	}
	c, got := recorder(t)
	_, _ = model.Chat{Client: c}.Stream(t.Context(), model.Prompt{Model: "m", Input: in})
	if len(*got) != 1 {
		t.Fatalf("%d requests went out", len(*got))
	}
	body, _ := json.Marshal((*got)[0].body["messages"])
	want := `[{"content":"回答简短。","role":"system"},` +
		`{"content":[{"text":"[Image #1]","type":"text"},{"image_url":{"url":"` + url + `"},"type":"image_url"},` +
		`{"text":"红的是哪天？","type":"text"}],"role":"user"},` +
		`{"content":"星期三。","role":"assistant"},` +
		`{"content":[{"image_url":{"url":"` + url + `"},"type":"image_url"}],"role":"user"},` +
		`{"content":"只说星期几。","role":"user"}]`
	if string(body) != want {
		t.Errorf("sent\n%s\nwant\n%s", body, want)
	}

	srv := apitest.New(t, modeltest.Answer("星期四。"))
	srv.Chat()
	s, err := model.Chat{Client: &codexapi.Client{BaseURL: srv.URL(), APIKey: "test"}}.Stream(t.Context(), model.Prompt{Model: "m", Input: in})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := model.Collect(s); err != nil {
		t.Fatal(err)
	}
	if got := srv.Prompts()[0].Input; !reflect.DeepEqual(got, in) {
		t.Errorf("the fake read\n%+v\nwant\n%+v", got, in)
	}
}
