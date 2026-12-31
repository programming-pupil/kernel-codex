package compact

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 105: what is kept of what the user was told.

func user(s string) codexapi.Item { return userinput.Words(s).Message() }

func TestTold(t *testing.T) {
	const head = "\n\n## What the user was told, word for word\n"
	call := codexapi.Item{Type: "function_call", CallID: "c", Name: "lookup", Arguments: "{}"}
	for name, tt := range map[string]struct {
		items []codexapi.Item
		want  string
	}{
		"nothing":            {nil, ""},
		"no answer yet":      {[]codexapi.Item{user("看 a"), call}, ""},
		"two turns":          {[]codexapi.Item{user("看 a"), call, model("final_answer", "三处。\n"), user("看 b\n快点"), model("final_answer", "没有。")}, head + "### 看 a\n三处。\n### 看 b\n没有。"},
		"while it worked":    {[]codexapi.Item{user("看 a"), model("commentary", "先看一眼。"), model("final_answer", "三处。")}, head + "### 看 a\n三处。"},
		"stopped after that": {[]codexapi.Item{says("看 a"), model("commentary", "先看一眼。"), call, says("算了")}, ""},
		"no phases":          {[]codexapi.Item{user("看 a"), model("", "先看一眼。"), call, model("", "三处。"), user("看 b")}, head + "### 看 a\n三处。"},
		"one was stopped":    {[]codexapi.Item{user("看 a"), call, user("算了，看 b"), model("final_answer", "没有。")}, head + "### 算了，看 b\n没有。"},
		"kcodex says things": {[]codexapi.Item{user("看 a"), fragment.New(fragment.TurnAborted, "停了"), model("final_answer", "三处。")}, head + "### 看 a\n三处。"},
	} {
		if got := Told(tt.items); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

// TestToldAgain: the conversation was made short before, while nobody was there, and has gone on.
// What the user was told before that stays with what they were told since, also the third time.
func TestToldAgain(t *testing.T) {
	items := []codexapi.Item{says("看 a"), model("final_answer", "三处：\n\n- main.go\n- b.go"), says("看 b"), model("final_answer", "没有。")}
	want := Told(items)
	for _, more := range []string{"看 c", "看 d"} {
		items = Replace(items, "", "## Done\n都看过了。"+Told(items), 10_000, 0).Items
		items = append(items, says(more), model("final_answer", "一处。"))
		want += "\n### " + more + "\n一处。"
		if got := Told(items); got != want {
			t.Fatalf("after %s: %q, want %q", more, got, want)
		}
	}
	items = append(Replace(items, "", "## Done\n都看过了。", 10_000, 0).Items, says("看 e"), model("final_answer", "两处。")) // one that has none of it
	if got := Told(items); strings.Contains(got, "看 a") || !strings.HasSuffix(got, "### 看 e\n两处。") {
		t.Errorf("%q", got)
	}
}

// TestToldRoom: the latest of it, and of one there is only some room for its start and its end.
func TestToldRoom(t *testing.T) {
	var items []codexapi.Item
	for i := range 40 {
		items = append(items, user(fmt.Sprint("第 ", i, " 问")), model("final_answer", fmt.Sprint("开头 ", i, strings.Repeat("改了一行。", 40), "结尾 ", i)))
	}
	got := Told(items)
	if n := tokencount.Text(got); n > ToldTokens+30 || n < ToldTokens*9/10 {
		t.Errorf("%d tokens", n)
	}
	if !strings.HasSuffix(got, "结尾 39") || strings.Contains(got, "第 0 问") {
		t.Errorf("not the latest: %.200q", got)
	}
	items = append(items, user("都写出来"), model("final_answer", "开头"+strings.Repeat("改了一行。", 5_000)+"结尾"))
	if got = Told(items); !strings.Contains(got, "word for word\n### 都写出来\n开头") || !strings.HasSuffix(got, "结尾") || tokencount.Text(got) > ToldTokens+30 {
		t.Errorf("%d tokens: %.200q", tokencount.Text(got), got)
	}
}
