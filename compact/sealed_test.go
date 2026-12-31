package compact

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 102: what the server made stands where a summary would.

// TestFromServer: exactly one of it, with something in it; else there is none, and why.
func TestFromServer(t *testing.T) {
	a, b := modeltest.Sealed("gpt-6-luna", 100), modeltest.Sealed("gpt-6-luna", 100)
	empty := codexapi.Item{Type: "compaction", ID: "cmp_1"}
	answer := modeltest.Message("final_answer", "好。")
	for _, tt := range []struct {
		name   string
		output []codexapi.Item
		why    string // "": it is a
	}{
		{"one", []codexapi.Item{a}, ""},
		{"one, and an answer", []codexapi.Item{a, answer}, ""},
		{"none", nil, "nothing in its reply"},
		{"an answer instead", []codexapi.Item{answer}, "nothing in its reply"},
		{"two", []codexapi.Item{a, b}, "it made 2 things"},
		{"an empty one", []codexapi.Item{empty}, "is empty"},
	} {
		got, none := FromServer(&codexapi.Response{Output: tt.output})
		if tt.why == "" && (none != nil || got.ID != a.ID) || tt.why != "" && (none == nil || !strings.Contains(none.Error(), tt.why) || got.Type != "") {
			t.Errorf("%s: %+v, %v", tt.name, got, none)
		}
	}
}

// TestReplaceSealed: the conversation is what it would be with a summary, but for that one
// item, which is as the server sent it; and it counts as one for whoever looks for it.
func TestReplaceSealed(t *testing.T) {
	made, next := modeltest.Sealed("gpt-6-luna", 4000), modeltest.Sealed("gpt-6-luna", 4000)
	items := []codexapi.Item{fragment.New(fragment.Instructions, "旧"), says("第一句"), call("a"), returned("a", 10)[1], model("final_answer", "好。"), says(strings.Repeat("第二句很长。", 200)), says("第三句")}
	for _, room := range []int64{UserTokens, 300} {
		words, short := Replace(items, "新", "## Task\n一", room, 2), ReplaceSealed(items, "新", made, room, 2)
		n := len(words.Items) - 1
		if !reflect.DeepEqual(short.Items[:n], words.Items[:n]) || short.Said != words.Said || short.Left != words.Left {
			t.Errorf("room for %d: %+v, with a summary %+v", room, short, words)
		}
		if len(short.Items) != n+1 || !reflect.DeepEqual(short.Items[n], made) {
			t.Errorf("room for %d: it ends with %+v", room, short.Items[n:])
		}
		if Last(short.Items) != n || Last(words.Items) != n {
			t.Errorf("last made short at %d and %d, not %d", Last(short.Items), Last(words.Items), n)
		}
		if Worth(short.Items) || Worth(append(short.Items, says("还有"))) || !Worth(append(short.Items, model("final_answer", "好。"))) {
			t.Error("whether there is anything to make short again")
		}
		// Again: the last one is the only one there is, whoever made it.
		again := append(short.Items, says("再来"), model("final_answer", "好。"))
		if got := ReplaceSealed(again, "新", next, UserTokens, 0).Items; Last(got) != len(got)-1 || got[len(got)-1].ID != next.ID || Last(got[:len(got)-1]) >= 0 {
			t.Errorf("by the server again: %+v", got)
		}
		if got := Replace(again, "新", "## Task\n二", UserTokens, 0).Items; Last(got) != len(got)-1 || got[len(got)-1].IsSealed() || Last(got[:len(got)-1]) >= 0 {
			t.Errorf("then by the model: %+v", got)
		}
	}
	if Last(items) != -1 {
		t.Error("a conversation that never was made short")
	}
	if both := []codexapi.Item{made, says("一"), fragment.New(fragment.ConversationSummary, "二"), says("三")}; Last(both) != 2 || Last(append(both, next)) != 4 {
		t.Error("of both kinds, the last goes")
	}
}

// TestFitKeepsSealed: however little room there is, what the server made is all there is
// of what was before it, and stays.
func TestFitKeepsSealed(t *testing.T) {
	made := modeltest.Sealed("gpt-6-luna", 20_000)
	items := []codexapi.Item{fragment.New(fragment.Instructions, "be brief"), said("cones.csv 别动"), made}
	for i := range 20 {
		items = append(items, returned(fmt.Sprintf("call_%d", i), 2000)...)
	}
	got, left, ok := Fit(items, 3000)
	if n := tokencount.Items(got); !ok || n > 3000 || left.Steps == 0 {
		t.Fatalf("Fit: %d tokens, %+v, %v", n, left, ok)
	}
	if at := Last(got); at != 2 || !reflect.DeepEqual(got[at], made) {
		t.Errorf("it is at %d", at)
	}
}

// TestBy: who makes it short, and nobody else.
func TestBy(t *testing.T) {
	for b, ok := range map[By]bool{"": true, ByModel: true, ByServer: true, "v2": false} {
		if err := b.Check(); (err == nil) != ok {
			t.Errorf("%q: %v", b, err)
		}
	}
}
