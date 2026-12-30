package kcodex_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 99: a question the model did not wait for, once the conversation it was
// asked in is short.

// openIn are the titles of the questions that the file of s leaves open.
func openIn(t *testing.T, s *kcodex.Session) (titles []string) {
	t.Helper()
	saved, err := rollout.Load(s.RolloutPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range kcodex.OpenQuestions(saved) {
		titles = append(titles, q.Title)
	}
	return titles
}

// TestQuestionOutlivesSummary: the turn that asked goes on, reads a lot, and the
// conversation is made short in the middle of it. The question is open as before, in
// the file too, the model has it in each request from there on, after the user's words
// and before the summary, and the session resumed. Answered, it goes with the rest the
// next time.
func TestQuestionOutlivesSummary(t *testing.T) {
	m := &noting{Model: modeltest.New(t, asyncCall("c1", "1 号删吗？"),
		modeltest.Calls(modeltest.Call("c2", "big", `{}`)),
		modeltest.Answer(summary), modeltest.Answer("别的都弄完了，1 号等你定。"),
		modeltest.Answer("1 号删了。"), modeltest.Answer(wordy), modeltest.Answer(summary), modeltest.Answer("好。"))}
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", AskAsync: true, Tools: []kcodex.Tool{big()}, SessionsDir: filepath.Join(t.TempDir(), "sessions")}
	cfg.ModelOverrides.ContextWindow = 8_000
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	var made []kcodex.Compacted
	var asked kcodex.QuestionsPosted
	on := func(ev kcodex.Event) {
		switch ev := ev.(type) {
		case kcodex.Compacted:
			made = append(made, ev)
		case kcodex.QuestionsPosted:
			asked = ev
		}
	}
	if _, err := s.Run(t.Context(), "把过期的笔记删掉", on); err != nil {
		t.Fatal(err)
	}
	if len(made) != 1 || made[0].Phase != engine.WithinTurn || made[0].Said != 1 {
		t.Fatalf("made short %+v; want once, within the turn, one message kept", made)
	}
	var got []string
	for _, it := range m.now() {
		if it.Type == "message" && it.Role != "user" || it.Type == "additional_tools" {
			continue
		}
		got = append(got, short(it))
	}
	if want := []string{"user: 把过期的笔记删掉", "calls c1", `c1: {"accepted":true}`, "user: <conversation_summary>"}; !slices.Equal(got, want) {
		t.Errorf("the turn goes on from %q\nwant %q", got, want)
	}
	// The call that is there still is no reason to keep the tools out of the history.
	if !slices.ContainsFunc(m.now(), func(it codexapi.Item) bool { return it.Type == "additional_tools" }) {
		t.Error("the tools are told at the front of each request from here on, and not once, in the conversation")
	}
	if got := openIn(t, s); !slices.Equal(got, []string{"1 号删吗？"}) {
		t.Errorf("open in the file: %q", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = a.ResumeID(t.Context(), s.ID()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, kcodex.ReplyMessage(asked.Questions[0].Reply("删")))
	if got := openIn(t, s); len(got) != 0 {
		t.Errorf("answered, open in the file: %q", got)
	}
	say(t, s, "再说说")
	if _, err := s.Compact(t.Context(), "", nil); err != nil {
		t.Fatal(err)
	}
	say(t, s, "好")
	for _, it := range m.now() {
		if it.IsToolCall() || it.IsToolOutput() {
			t.Errorf("it was answered, and %s is there still", short(it))
		}
	}
}

// big is a tool with a lot to say: more than a window of 8,000 tokens has room for
// beside the rest.
func big() kcodex.Tool {
	return kcodex.NewTool(kcodex.ToolSpec{Type: "function", Name: "big", Description: "Reads the till.", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)},
		func(context.Context, struct{}) (string, error) {
			return strings.Repeat("2031-05-05 17:02:00 id=50231 store=S02 fen=4747\n", 500), nil
		})
}
