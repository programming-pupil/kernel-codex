package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// chatRequest is one request as it goes over the wire: each input item is
// the JSON the API would get.
type chatRequest struct {
	Input     []json.RawMessage
	Reasoning *codexapi.Reasoning
}

// fakeChatModel answers with replies recorded from a real two-turn
// conversation: turn 1 asks for three files, then answers; turn 2 answers
// from the history. It picks the reply from the end of the input, so the
// same request sent again gets the same reply. Under reasoning.context
// current_turn it drops the reasoning items that come before the last user
// message, saying so in input_transformations, the way the real API does.
// It is in charge of the debug commands until the test ends.
func fakeChatModel(t *testing.T) *modeltest.Model {
	t.Helper()
	replies := map[string]modeltest.Reply{}
	for _, name := range []string{"chat_reply1_commentary", "chat_reply2_answer", "chat_reply3_turn2"} {
		replies[name] = modeltest.Recorded(t, "../../codexapi/testdata/"+name+".json")
	}
	m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		input := p.Input
		users, lastUser := 0, 0
		for i, it := range input {
			if it.Type == "message" && it.Role == "user" {
				users, lastUser = users+1, i
			}
		}
		name := "chat_reply3_turn2"
		switch {
		case input[len(input)-1].Type == "function_call_output":
			name = "chat_reply2_answer"
		case users == 1:
			name = "chat_reply1_commentary"
		}
		reply := modeltest.Reply{Events: slices.Clone(replies[name].Events)}
		last := len(reply.Events) - 1
		done := reply.Events[last].(codexapi.Completed)
		done.Reasoning = &codexapi.Reasoning{Effort: "high", Context: "all_turns"}
		done.InputTransformations = nil
		if p.Reasoning != nil && p.Reasoning.Context == "current_turn" {
			done.Reasoning.Context = "current_turn"
			for _, it := range input[:lastUser] {
				if it.Type == "reasoning" {
					done.InputTransformations = append(done.InputTransformations, codexapi.InputTransformation{
						Action: "removed", ID: it.ID, Reason: "turn_boundary", Type: "reasoning"})
				}
			}
		}
		reply.Events[last] = done
		return reply
	})
	useModel(t, m)
	return m
}

// sent turns the prompts the fake got into what would have gone over the
// wire.
func sent(t *testing.T, m *modeltest.Model) []chatRequest {
	t.Helper()
	var out []chatRequest
	for _, p := range m.Prompts() {
		r := chatRequest{Reasoning: p.Reasoning}
		for _, it := range p.Input {
			raw, err := json.Marshal(it)
			if err != nil {
				t.Fatal(err)
			}
			r.Input = append(r.Input, raw)
		}
		out = append(out, r)
	}
	return out
}

const (
	chatQ1 = "项目里有 go.mod、Makefile 和 .github/workflows/ci.yml。如果我把 go.mod 里的 Go 版本降到 1.21，CI 会不会出问题？"
	chatQ2 = "那只降到 1.24 呢？"
)

// TestDebugChat holds two turns and checks the rule of this lesson: each
// request is the one before it, byte for byte, plus new items at the end.
func TestDebugChat(t *testing.T) {
	m := fakeChatModel(t)
	workDir(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "chat", chatQ1, chatQ2}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	bodies := sent(t, m)
	if len(bodies) != 3 {
		t.Fatalf("got %d requests, want 3", len(bodies))
	}
	for i := 1; i < 3; i++ {
		prev, next := bodies[i-1].Input, bodies[i].Input
		if len(next) <= len(prev) {
			t.Fatalf("request %d has %d items, request %d has %d", i+1, len(next), i, len(prev))
		}
		for j := range prev {
			if !bytes.Equal(prev[j], next[j]) {
				t.Errorf("request %d item %d changed:\n was: %s\n now: %s", i+1, j, prev[j], next[j])
			}
		}
	}

	// Request 3: turn 1 as it went, then the new question.
	var items []codexapi.Item
	for _, raw := range bodies[2].Input {
		var it codexapi.Item
		_ = json.Unmarshal(raw, &it)
		items = append(items, it)
	}
	want := []string{"message developer", "message user", "reasoning", "message assistant commentary",
		"function_call", "function_call", "function_call",
		"function_call_output", "function_call_output", "function_call_output",
		"reasoning", "message assistant final_answer", "message user"}
	if len(items) != len(want) {
		t.Fatalf("request 3 has %d items, want %d", len(items), len(want))
	}
	for i, it := range items {
		got := it.Type
		if it.Type == "message" {
			got = strings.TrimSpace("message " + it.Role + " " + it.Phase)
		}
		if got != want[i] {
			t.Errorf("request 3 item %d = %s, want %s", i, got, want[i])
		}
	}
	if !bytes.Contains(bodies[2].Input[3], []byte(`"annotations":[],"logprobs":[]`)) {
		t.Errorf("the commentary lost its annotations and logprobs: %s", bodies[2].Input[3])
	}
	for _, s := range []string{
		"→ request 3: 13 items, 1 new",
		"  + [12] message",
		"    [0]  message",
		"answer: 从这三份文件看",
		"answer: 降到 `go 1.24`",
	} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
		}
	}
	if strings.Contains(stdout.String(), "answer: 我会同时检查") {
		t.Errorf("the commentary was printed as an answer")
	}
}

// TestDebugChatCurrentTurn sends reasoning.context current_turn: the first
// turn's reasoning still goes out, and the server drops it, saying why.
func TestDebugChatCurrentTurn(t *testing.T) {
	m := fakeChatModel(t)
	workDir(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "chat", "-c", "current_turn", chatQ1, chatQ2}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	bodies := sent(t, m)
	for i, b := range bodies {
		if b.Reasoning == nil || b.Reasoning.Context != "current_turn" {
			t.Errorf("request %d: reasoning = %+v, want context current_turn", i+1, b.Reasoning)
		}
	}
	out := stdout.String()
	if n := strings.Count(out, "dropped by the server:"); n != 1 {
		t.Errorf("%d requests had items dropped, want 1 (request 3)", n)
	}
	if !strings.Contains(out, "dropped by the server: reasoning rs_0a47ca85b7… (turn_boundary), reasoning rs_0a47ca85b7… (turn_boundary)") {
		t.Errorf("stdout is missing the dropped reasoning:\n%s", out)
	}
}

// TestDebugChatExperiments sends the last request again, changed seven ways.
// Each one starts from the same request 3: the history is never touched.
func TestDebugChatExperiments(t *testing.T) {
	m := fakeChatModel(t)
	workDir(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "chat", "-x", "all", chatQ1, chatQ2}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	bodies := sent(t, m)
	if len(bodies) != 3+len(chatExperiments) {
		t.Fatalf("got %d requests, want %d", len(bodies), 3+len(chatExperiments))
	}
	req3 := bodies[2].Input
	changed := func(i int) (n int, items []int) { // how request 3+i differs from request 3
		got := bodies[3+i].Input
		for j := range min(len(got), len(req3)) {
			if !bytes.Equal(got[j], req3[j]) {
				items = append(items, j)
			}
		}
		return len(got), items
	}
	for i, e := range chatExperiments {
		n, items := changed(i)
		switch e.name {
		case "again", "current-turn":
			if n != 13 || len(items) != 0 {
				t.Errorf("%s: %d items, changed %v; want request 3 as it was", e.name, n, items)
			}
		case "edit-output":
			if n != 13 || len(items) != 1 || items[0] != 7 {
				t.Errorf("%s: %d items, changed %v; want only item 7 changed", e.name, n, items)
			}
		case "swap-phase":
			if n != 13 || len(items) != 1 || items[0] != 3 {
				t.Errorf("%s: %d items, changed %v; want only item 3 changed", e.name, n, items)
			}
		case "drop-phase":
			all, _ := json.Marshal(bodies[3+i].Input)
			if n != 13 || len(items) != 2 || bytes.Contains(all, []byte(`"phase"`)) {
				t.Errorf("%s: %d items, changed %v; want no phase left", e.name, n, items)
			}
		case "qa-only":
			if n != 4 {
				t.Errorf("%s: %d items, want 4: instructions, question, answer, question", e.name, n)
			}
		case "no-history":
			if n != 2 {
				t.Errorf("%s: %d items, want 2", e.name, n)
			}
		}
	}
	if c := bodies[4].Reasoning; c == nil || c.Context != "current_turn" {
		t.Errorf("current-turn: reasoning = %+v", c)
	}
	if c := bodies[3].Reasoning; c == nil || c.Context != "" {
		t.Errorf("again: reasoning = %+v, want no context, like request 3", c)
	}
	for _, s := range []string{
		"experiment again: the same request again, 13 items",
		"experiment current-turn: reasoning.context current_turn, 13 items\n    usage:",
		"    dropped by the server: reasoning rs_0a47ca85b7… (turn_boundary)",
		"experiment no-history: only the instructions and the last question, 2 items",
	} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("stdout is missing %q:\n%s", s, stdout.String())
		}
	}
}

func TestDebugChatUnknownExperiment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "k")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "chat", "-x", "again,nope", "hi"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), `unknown experiment "nope"`) {
		t.Errorf("stderr = %q", stderr.String())
	}
}
