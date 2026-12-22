package kcodex_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 31: a session whose model speaks Chat Completions only.

// thought is a reasoning item as a Chat Completions server gives it.
func thought(text string) codexapi.Item {
	return codexapi.Item{Type: "reasoning", ID: "rs_" + text,
		Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: text}}}
}

// TestChatTurn: a turn on a server that speaks Chat Completions only, and
// wants the reasoning back as DeepSeek does: the model reads a file, then
// answers. The second request carries the first reply as one assistant
// message, its reasoning in it, and the file in a tool message.
func TestChatTurn(t *testing.T) {
	h := kcodextest.NewWith(t, kcodextest.Options{Layer: kcodextest.Chat, Files: map[string]string{"a.txt": "A"}},
		modeltest.Items(thought("要读 a.txt"), modeltest.Call("call_1", "read_file", `{"path":"a.txt"}`)),
		modeltest.Items(thought("读到了"), modeltest.Message("", "a.txt 里是 A")))
	h.API.WantReasoningBack()
	res, err := h.Run("a.txt 里是什么")
	if err != nil {
		t.Fatal(err)
	}
	if res.LastMessage != "a.txt 里是 A" || res.Requests != 2 {
		t.Errorf("answer %q after %d requests", res.LastMessage, res.Requests)
	}
	sent := h.API.ChatRequests()
	var roles []string
	for _, m := range sent[1].Messages {
		roles = append(roles, m.Role)
	}
	if want := []string{"user", "assistant", "tool"}; !slices.Equal(roles, want) {
		t.Errorf("roles %q, want %q", roles, want)
	}
	last := sent[1].Messages[1:]
	if last[0].ReasoningContent != "要读 a.txt" || last[0].ToolCalls[0].Function.Name != "read_file" ||
		last[1].ToolCallID != "call_1" || last[1].Text() != "A" {
		t.Errorf("the reply and the file: %+v", last)
	}
	if h.Metas()[1] == nil || h.Metas()[1].TurnID != "1" {
		t.Errorf("the turn's metadata, from the headers: %+v", h.Metas())
	}
}

// TestChatNarrows: the same model and settings, a summary asked for and
// the effort changed between two turns. Over Responses the requests go
// in Responses Lite's way, ask for the summary, and carry the change of
// effort as a configuration_update item. Over Chat Completions the
// session asks for none of these: the tools go in the tools field, no
// summary, the new effort at the top of the request.
func TestChatNarrows(t *testing.T) {
	for _, l := range []kcodextest.Layer{kcodextest.HTTP, kcodextest.Chat} {
		t.Run(l.String(), func(t *testing.T) {
			cfg := kcodex.Config{ModelName: "gpt-6.2-sol", Summary: "concise"}
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: cfg},
				modeltest.Answer("一。"), modeltest.Answer("二。"))
			if _, err := h.Run("第一问"); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Effort: kcodex.Value("high")}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Run("第二问"); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, p := range h.Prompts() {
				var effort, summary string
				if r := p.Reasoning; r != nil {
					effort, summary = r.Effort, r.Summary
				}
				updates := 0
				for _, it := range p.Input {
					if it.Type == "configuration_update" {
						updates++
					}
				}
				lite := h.API.Requests()[len(got)].Header.Get(codexapi.ResponsesLiteHeader) == "true"
				got = append(got, strings.Join([]string{effort, summary, yes(lite), yes(updates > 0), yes(len(p.Tools) > 0)}, "/"))
			}
			// effort/summary/Lite/configuration_update/tools
			want := map[kcodextest.Layer][]string{
				kcodextest.HTTP: {"low/concise/y/y/y", "low/concise/y/y/y"},
				kcodextest.Chat: {"low//-/-/y", "high//-/-/y"},
			}[l]
			if !slices.Equal(got, want) {
				t.Errorf("sent %q,\nwant %q", got, want)
			}
		})
	}
}

func yes(b bool) string {
	if b {
		return "y"
	}
	return "-"
}

// TestChatUnknownModel: a model no catalog knows runs with the fallback
// entry, whose summary is auto. Over Chat Completions, which has no
// summaries, the requests ask for none, and the turn goes through: had
// the session asked, the Chat model would have refused every request.
func TestChatUnknownModel(t *testing.T) {
	h := kcodextest.NewWith(t, kcodextest.Options{Layer: kcodextest.Chat, Config: kcodex.Config{ModelName: "deepseek-flash"}},
		modeltest.Answer("好。"))
	res, err := h.Run("你好")
	if err != nil || res.LastMessage != "好。" {
		t.Fatalf("%q, %v", res.LastMessage, err)
	}
	if r := h.Prompts()[0].Reasoning; r != nil && r.Summary != "" {
		t.Errorf("asked for summary %q", r.Summary)
	}
}

// TestChatReasoningAcrossTurns: the second turn's request carries the
// reasoning of the first turn's replies too, not only of this turn's: a
// server like DeepSeek wants all of it back once there are tools, or
// answers 400. Codex, before it took Chat out, sent back only the
// reasoning after the last user message.
func TestChatReasoningAcrossTurns(t *testing.T) {
	h := kcodextest.NewWith(t, kcodextest.Options{Layer: kcodextest.Chat, Files: map[string]string{"a.txt": "A"}},
		modeltest.Items(thought("要读 a.txt"), modeltest.Call("call_1", "read_file", `{"path":"a.txt"}`)),
		modeltest.Items(thought("读到了"), modeltest.Message("", "是 A")),
		modeltest.Items(thought("上一轮读过"), modeltest.Message("", "还是 A")))
	h.API.WantReasoningBack()
	for _, q := range []string{"a.txt 里是什么", "再说一遍"} {
		if _, err := h.Run(q); err != nil {
			t.Fatal(err)
		}
	}
	var back []string
	for _, m := range h.API.ChatRequests()[2].Messages {
		if m.ReasoningContent != "" {
			back = append(back, m.ReasoningContent)
		}
	}
	if want := []string{"要读 a.txt", "读到了"}; !slices.Equal(back, want) {
		t.Errorf("the third request carries back %q, want %q", back, want)
	}
}
