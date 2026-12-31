package handoff_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/userinput"
)

func said(text string) codexapi.Item { return userinput.Words(text).Message() }

func texts(all []handoff.Said) (ts []string) {
	for _, s := range all {
		ts = append(ts, s.String())
	}
	return ts
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %#v\nwant %#v", what, got, want)
	}
}

// Everything the user said, and nothing that somebody else did, in the user's place or not.
func TestSaidIn(t *testing.T) {
	call := codexapi.Item{Type: "function_call", Name: "request_user_input", CallID: "c1",
		Arguments: `{"questions":[{"id":"b","question":"Which\nmonth?"},{"id":"a","question":"Write to the group?"}]}`}
	other := codexapi.Item{Type: "function_call", Name: "exec_command", CallID: "c2", Arguments: `{"cmd":"x"}`}
	items := []codexapi.Item{
		fragment.New(fragment.Instructions, "You are …"),
		fragment.New(fragment.EnvironmentContext, "<cwd>/work</cwd>"),
		fragment.HostContext("ticket", "never pay", false),
		said("Match the payments.\n\nBy the way: do not guess.\r\n\r\n```\na\n\nb\n```\nthat is the log"),
		{Type: "message", Role: "assistant", Content: []codexapi.ContentPart{{Type: "output_text", Text: "I say something."}}},
		call, codexapi.ToolOutput(call, ask.Answers{"a": {"No", "not yet"}, "b": {"December"}}.String()),
		other, codexapi.ToolOutput(other, ask.Answers{"a": {"I am a command"}}.String()),
		said(ask.Message(ask.Reply{Answer: "keep it", Question: "Delete the old one?", ID: "x"})),
		fragment.New(fragment.SaidBefore, "\nwhat they said elsewhere\n"),
		said("   \n\n"),
	}
	equal(t, "said", texts(handoff.SaidIn(items)), []string{
		"Match the payments.", "By the way: do not guess.", "```\na\n\nb\n```\nthat is the log",
		`(asked: "Write to the group?") No; not yet`, `(asked: "Which month?") December`,
		`(asked: "Delete the old one?") keep it`,
	})
}

// A picture is not copied. That there was one is said, and where it is, if it was in a file.
func TestSaidWithPictures(t *testing.T) {
	picture := func(path string) userinput.Part { return userinput.Part{Image: []byte("png"), Path: path} }
	items := []codexapi.Item{
		userinput.Input{picture("shots/a b.png"), userinput.Text("像这样。\n\n红的不要。")}.Message(),
		userinput.Input{picture(""), picture("/w/c.png"), userinput.Text("这两张呢")}.Message(),
		userinput.Input{picture("")}.Message(),
		said("好"),
	}
	const a = ` (with a picture that is not here; look in "shots/a b.png")`
	equal(t, "said", texts(handoff.SaidIn(items)), []string{"像这样。" + a, "红的不要。" + a,
		`这两张呢 (with 2 pictures that are not here; look in "/w/c.png")`, "(with a picture that is not here)", "好"})
}

// The list has all of a short talk; of a long one what was said last, and it says so.
func TestPromptList(t *testing.T) {
	p := handoff.Prompt("  the next job\n", []handoff.Said{{Text: "one"}, {Text: "two\nlines"}})
	for _, want := range []string{"<next_job>\nthe next job\n</next_job>", "numbered:\n\n<user_said>\n1. one\n2. two\nlines\n</user_said>"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	var many []handoff.Said
	for i := range 200 {
		many = append(many, handoff.Said{Text: fmt.Sprintf("wish %d %s", i+1, strings.Repeat("word ", 400))})
	}
	p = handoff.Prompt("j", many)
	_, list, _ := strings.Cut(p, "<user_said>\n")
	var first int
	if _, err := fmt.Sscanf(list, "%d. wish %d", &first, &first); err != nil || first < 100 {
		t.Fatalf("the list starts with %q: %v", list[:40], err)
	}
	if want := fmt.Sprintf("but for the first %d, which there was no room for", first-1); !strings.Contains(p, want) {
		t.Errorf("the prompt does not say %q", want)
	}
	if !strings.Contains(list, "200. wish 200 ") {
		t.Error("what was said last is not in the list")
	}
	// One that is long by itself keeps its place, and its two ends: a log that was pasted.
	p = handoff.Prompt("j", []handoff.Said{{Text: "see " + strings.Repeat("word ", 4000) + "why?"}, {Text: "and"}})
	if _, list, _ := strings.Cut(p, "<user_said>\n"); len(list) > 8000 || !strings.HasPrefix(list, "1. see word") || !strings.Contains(list, "word why?\n2. and\n") {
		t.Errorf("a long one is listed in %d bytes: %.60s", len(list), list)
	}
	if p = handoff.Prompt("j", nil); !strings.Contains(p, "<user_said>\n(nothing)\n</user_said>") {
		t.Error("nothing was said, and the list does not say so")
	}
}

func TestRead(t *testing.T) {
	for _, c := range []struct {
		name, text string
		picked     []int
		notes, why string
	}{
		{"as it came", "## The user said\n- 1：只能用自带库；2 天\n- 3：没写单号的\n4. 先别发\n\n## Found out\n48212 paid 11-05\n", []int{1, 3, 4}, "### Found out\n48212 paid 11-05", ""},
		{"several on a line", "## The user said\n1, 3 和 4\n3\n* 2 and 5\n## Look first at\nx", []int{1, 2, 3, 4, 5}, "### Look first at\nx", ""},
		{"none holds", "Here it is.\n## Tried and dropped\nby date\n", nil, "Here it is.\n### Tried and dropped\nby date", ""},
		{"the numbers alone", "## **The user said**\n2\n", []int{2}, "", ""},
		{"in another case", "## The User Said\n2\n", []int{2}, "", ""},
		{"a heading that is quoted", "## Found out\n```\n## The user said\n9\n```\n", nil, "### Found out\n```\n## The user said\n9\n```", ""},
		{"no such number", "## The user said\n6\n## Found out\nx", nil, "", "it named number 6 of what the user said, and there are 5"},
		{"far too long a number", "## The user said\n99999999999999999999\n", nil, "", "it named number -1 of what the user said, and there are 5"},
		{"other headings", "## 用户说过的\n1、3\n## 查到的\nx", nil, "", "none of the headings is in it"},
		{"it went on with the job", "Let me look at match.py first.", nil, "", "none of the headings is in it"},
		{"headings with nothing under them", "## The user said\n\n## Found out\n", nil, "", "none of the headings is in it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, why := handoff.Read(c.text, 5)
			equal(t, "why", why, c.why)
			equal(t, "picked", r.Picked, c.picked)
			equal(t, "notes", r.Wrote, c.notes)
		})
	}
}

func TestTake(t *testing.T) {
	all := []handoff.Said{{Text: "a"}, {Text: "b", Asked: "q?"}, {Text: "c"}}
	took, left := handoff.Reply{Picked: []int{2}}.Take(all)
	equal(t, "took", took, []handoff.Said{{Text: "b", Asked: "q?"}})
	equal(t, "left", left, []handoff.Said{{Text: "a"}, {Text: "c"}})
}

// How it is kept, in the first line of a session's file: a file is read for longer than a
// kcodex is used.
func TestSaidKept(t *testing.T) {
	b, err := json.Marshal([]handoff.Said{{Text: "a"}, {Text: "b", Asked: "q?"}})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "kept", string(b), `[{"text":"a"},{"text":"b","asked":"q?"}]`)
}
