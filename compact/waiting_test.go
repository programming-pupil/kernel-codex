package compact

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 99: a question the model did not wait for, and what a summary leaves of
// it.

// asks is the model asking titles, and being told that they are out.
func asks(id string, titles ...string) []codexapi.Item {
	qs := make([]string, len(titles))
	for i, title := range titles {
		qs[i] = fmt.Sprintf(`{"title":%q}`, title)
	}
	c := codexapi.Item{Type: "function_call", ID: "fc_" + id, CallID: id, Name: ask.AsyncTool, Arguments: `{"questions":[` + strings.Join(qs, ",") + `]}`}
	return []codexapi.Item{c, codexapi.ToolOutput(c, ask.Accepted)}
}

// answers is the user's reply to question n of the call id.
func answers(id string, n int) codexapi.Item {
	return says(ask.Message(ask.Post(id, make([]ask.AsyncQuestion, n+1))[n].Reply("留着")))
}

// left is short in a word each: what the user said, the calls and their outputs,
// and that the summary is there.
func left(t *testing.T, items []codexapi.Item) (got []string) {
	t.Helper()
	for _, it := range items {
		switch {
		case it.IsToolCall(), it.IsToolOutput():
			if it.ID != "" {
				t.Errorf("%s has its id still", it.CallID)
			}
			got = append(got, map[bool]string{true: "asks ", false: "told "}[it.IsToolCall()]+it.CallID)
		case strings.HasPrefix(it.Content[0].Text, "<conversation_summary>"):
			got = append(got, "summary")
		case strings.HasPrefix(it.Content[0].Text, "<send_user_message_question_reply>"):
			got = append(got, "reply")
		default:
			got = append(got, it.Content[0].Text)
		}
	}
	return got
}

// TestReplaceQuestions: which stay, and where. Made short twice, it is the same.
func TestReplaceQuestions(t *testing.T) {
	refused := asks("c1", "删吗？")
	refused[1].Output = "error: nobody can be asked here."
	for _, tt := range []struct {
		name  string
		items []codexapi.Item
		want  []string
	}{
		{"open", slices.Concat([]codexapi.Item{says("一")}, asks("c1", "删吗？"), []codexapi.Item{model("", "等你定。")}), []string{"一", "asks c1", "told c1", "summary"}},
		{"the user went on to something else", slices.Concat([]codexapi.Item{says("一")}, asks("c1", "删吗？"), []codexapi.Item{says("二")}, asks("c2", "发吗？")),
			[]string{"一", "asks c1", "told c1", "二", "asks c2", "told c2", "summary"}},
		{"answered", slices.Concat([]codexapi.Item{says("一")}, asks("c1", "删吗？"), []codexapi.Item{answers("c1", 0)}), []string{"一", "reply", "summary"}},
		{"one of two answered", slices.Concat([]codexapi.Item{says("一")}, asks("c1", "删吗？", "发吗？"), []codexapi.Item{answers("c1", 1)}),
			[]string{"一", "asks c1", "told c1", "reply", "summary"}},
		{"both", slices.Concat([]codexapi.Item{says("一")}, asks("c1", "删吗？", "发吗？"), []codexapi.Item{answers("c1", 1), answers("c1", 0)}),
			[]string{"一", "reply", "reply", "summary"}},
		{"refused", slices.Concat([]codexapi.Item{says("一")}, refused), []string{"一", "summary"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			short := Replace(tt.items, "", "## Task\n一", UserTokens, 0)
			if got := left(t, short.Items); !slices.Equal(got, tt.want) {
				t.Errorf("%q\nwant %q", got, tt.want)
			}
			if again := Replace(short.Items, "", "## Task\n二", UserTokens, 0); !slices.Equal(left(t, again.Items), tt.want) || again.Said != short.Said {
				t.Errorf("the second time %q, %d said\nwant %q, %d", left(t, again.Items), again.Said, tt.want, short.Said)
			}
			words := 0
			for _, w := range tt.want {
				if !strings.HasPrefix(w, "asks ") && !strings.HasPrefix(w, "told ") && w != "summary" {
					words++
				}
			}
			if short.Said != words || short.Left != 0 {
				t.Errorf("%d said, %d left; want %d, 0", short.Said, short.Left, words)
			}
		})
	}
}

// TestReplaceQuestionsRoom: they take of the same room, and are as old as the words
// around them: what was asked before the last words there is room for goes as those
// do. One too long for what is left goes alone.
func TestReplaceQuestionsRoom(t *testing.T) {
	size := func(items ...codexapi.Item) (n int64) {
		for _, it := range items {
			it.ID = ""
			n += tokencount.Item(it)
		}
		return n
	}
	old, long, last := asks("old", "删吗？"), asks("long", strings.Repeat("这一份还要不要？", 300)), asks("last", "发吗？")
	said := says(strings.Repeat("再看一遍。", 40))
	items := slices.Concat([]codexapi.Item{says("一")}, old, []codexapi.Item{says("二")}, long, []codexapi.Item{said}, last)
	for _, tt := range []struct {
		name string
		room int64
		want []string
		left int
	}{
		{"for all", UserTokens, []string{"一", "asks old", "told old", "二", "asks long", "told long", said.Content[0].Text, "asks last", "told last", "summary"}, 0},
		{"not for the long one", size(append(last, append(old, said)...)...) + size(says("二"), says("一")),
			[]string{"一", "asks old", "told old", "二", said.Content[0].Text, "asks last", "told last", "summary"}, 0},
		{"for the long one and what came after", size(slices.Concat(long, []codexapi.Item{said}, last)...),
			[]string{"asks long", "told long", said.Content[0].Text, "asks last", "told last", "summary"}, 2},
		{"for the last alone", size(last...), []string{"asks last", "told last", "summary"}, 3},
	} {
		short := Replace(items, "", "## Task\n一", tt.room, 0)
		if got := left(t, short.Items); !slices.Equal(got, tt.want) || short.Left != tt.left {
			t.Errorf("room %s: %q, %d left\nwant %q, %d", tt.name, got, short.Left, tt.want, tt.left)
		}
	}
	// There is room for a short question still, and for nothing of the words after it.
	short := asks("old", "删？")
	if n := size(short...); n >= leastCut {
		t.Fatalf("the short one has %d tokens", n)
	}
	made := Replace(slices.Concat(short, []codexapi.Item{said}, last), "", "## Task\n一", size(slices.Concat(last, short)...), 0)
	if got, want := left(t, made.Items), []string{"asks last", "told last", "summary"}; !slices.Equal(got, want) || made.Left != 1 {
		t.Errorf("%q, %d left\nwant %q, 1", got, made.Left, want)
	}
}
