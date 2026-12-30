package compact

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 97: what is left out of a conversation too long to be summed up.

func said(text string) codexapi.Item { return userinput.Input{userinput.Text(text)}.Message() }

// returned is a call and an output of about so many tokens, which starts and ends with
// words of its own.
func returned(id string, tokens int) []codexapi.Item {
	out := "start of " + id + "\n" + strings.Repeat("06:41:08 k2 ok\n", tokens/8) + "end of " + id
	return []codexapi.Item{modeltest.Call(id, "exec_command", `{"cmd":"cat `+id+`"}`), {Type: "function_call_output", CallID: id, Output: out}}
}

func text(it codexapi.Item) string {
	b, _ := json.Marshal(it)
	return string(b)
}

func sizes(items []codexapi.Item) (out []int64) {
	for _, it := range items {
		out = append(out, tokencount.Item(it))
	}
	return out
}

// TestFitWhole: what fits is not touched.
func TestFitWhole(t *testing.T) {
	items := append([]codexapi.Item{said("看一下")}, returned("a", 3000)...)
	n := tokencount.Items(items)
	if got, left, ok := Fit(items, n); !ok || left.Any() || !reflect.DeepEqual(got, items) {
		t.Errorf("Fit = %v, %+v, %v", sizes(got), left, ok)
	}
	if _, left, ok := Fit(items, n-1); !ok || left.Outputs != 1 {
		t.Errorf("one token more than there is room for: %+v, %v", left, ok)
	}
}

// TestFitLastRound: three outputs that came together are what is too much. They are
// cut, start and end left, and the one before them is not, for the server has that
// one in its cache.
func TestFitLastRound(t *testing.T) {
	items := append([]codexapi.Item{said("看一下")}, returned("before", 4000)...)
	a, b, c := returned("a", 3000), returned("b", 6000), returned("c", 100)
	items = append(items, a[0], b[0], c[0], a[1], b[1], c[1])
	was := slices.Clone(items)
	got, left, ok := Fit(items, 7000)
	if !ok || left.Outputs != 2 || left.Steps+left.Pictures+left.Messages != 0 {
		t.Fatalf("Fit: %+v, %v", left, ok)
	}
	if n := tokencount.Items(got); n > 7000 || n < 6800 {
		t.Errorf("%d tokens where there is room for 7,000", n)
	}
	if !reflect.DeepEqual(got[:6], was[:6]) || !reflect.DeepEqual(got[8], was[8]) {
		t.Errorf("something else was touched: %v, were %v", sizes(got), sizes(was))
	}
	for i, id := range map[int]string{6: "a", 7: "b"} {
		if s := got[i].Output; !strings.HasPrefix(s, "start of "+id) || !strings.HasSuffix(s, "end of "+id) || !strings.Contains(s, "tokens left out of this request…") {
			t.Errorf("of %s there is left %.60q…", id, s)
		}
	}
	if d := tokencount.Item(got[6]) - tokencount.Item(got[7]); d > 30 || d < -30 {
		t.Errorf("the two are not cut to the same: %v", sizes(got))
	}
	if !reflect.DeepEqual(items, was) {
		t.Error("Fit changed what it was given")
	}
}

// TestFitOldest: when even that is too much, the oldest steps go, whole, and what the
// user said in them stays; so does an earlier summary.
func TestFitOldest(t *testing.T) {
	items := []codexapi.Item{fragment.New(fragment.Instructions, "be brief"), said("cones.csv 别动"), fragment.New(fragment.ConversationSummary, "\n## Task\n分文件\n")}
	for i := range 20 {
		items = append(items, codexapi.Item{Type: "reasoning", EncryptedContent: strings.Repeat("x", 5000)}, modeltest.Message("commentary", fmt.Sprintf("看第 %d 个", i)))
		items = append(items, returned(fmt.Sprintf("call_%d", i), 2000)...)
		if i == 3 {
			items = append(items, said("文件名用第二种"))
		}
	}
	got, left, ok := Fit(items, 6000)
	if n := tokencount.Items(got); !ok || n > 6000 {
		t.Fatalf("Fit: %d tokens, %+v, %v", n, left, ok)
	}
	if left.Steps == 0 || left.Steps != left.Calls || left.Messages != 0 {
		t.Errorf("left out: %+v", left)
	}
	if err := modeltest.PairingError(got); err != nil {
		t.Error(err)
	}
	var all string
	for _, it := range got {
		all += text(it)
	}
	for _, want := range []string{"be brief", "cones.csv 别动", "分文件", "文件名用第二种", "看第 19 个", fmt.Sprintf("看第 %d 个", left.Steps)} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is gone", want)
		}
	}
	if strings.Contains(all, fmt.Sprintf("看第 %d 个", left.Steps-1)) {
		t.Errorf("a part of a step that was to go is there")
	}
	if n := strings.Count(all, fmt.Sprintf("%d replies, with %d calls and what they returned.", left.Steps, left.Calls)); n != 1 {
		t.Errorf("it is said %d times what is gone", n)
	}
	thoughts := 0
	for _, it := range got {
		if it.Type == "reasoning" {
			thoughts++
		}
	}
	if thoughts != 20-left.Steps {
		t.Errorf("%d reasoning items for %d steps", thoughts, 20-left.Steps)
	}
}

// TestFitOthers: what else is long, and was not written by the user or the model: the
// output of a command the user ran, and the tools a search found. What is told of the
// tools at the start stays, however little room there is.
func TestFitOthers(t *testing.T) {
	long := strings.Repeat("06:41:08 k2 ok\n", 800)
	shell := fragment.New(fragment.UserShell, "\n$ cat day.csv\n"+long)
	search := codexapi.Item{Type: "tool_search_call", CallID: "find"}
	found := codexapi.ToolResult(search, codexapi.Result{Tools: []codexapi.Tool{{Type: "function", Name: "kiln", Description: long}}})
	declared := codexapi.Item{Type: "additional_tools", Role: "developer", Tools: json.RawMessage(`[{"type":"function","name":"exec_command"}]`)}
	items := []codexapi.Item{declared, said("看一下"), shell, search, found}
	items = append(items, returned("a", 6000)...)
	got, left, ok := Fit(items, 2200)
	if !ok || left.Outputs != 3 || left.Steps != 0 {
		t.Fatalf("Fit: %v, %+v, %v", sizes(got), left, ok)
	}
	if s := text(got[2]); !strings.Contains(s, "$ cat day.csv") || !strings.Contains(s, "tokens left out of this request…") {
		t.Errorf("of the user's command there is left %.80q", s)
	}
	if s := string(got[4].Tools); s != "[]" || got[4].CallID != "find" {
		t.Errorf("of the tools that were found there is left %.80q", s)
	}
	for _, i := range []int{2, 6} {
		var n int64
		_, after, _ := strings.Cut(text(got[i]), "…")
		_, err := fmt.Sscan(after, &n)
		if d := tokencount.Item(items[i]) - tokencount.Item(got[i]) - n; err != nil || d > 60 || d < -60 {
			t.Errorf("item %d: it says that %d tokens are gone, of %d are left %d (%v)", i, n, tokencount.Item(items[i]), tokencount.Item(got[i]), err)
		}
	}
	for room := int64(2000); room > 0; room -= 100 {
		if got, _, _ := Fit(items, room); !reflect.DeepEqual(got[0], declared) {
			t.Errorf("room for %d: what is told of the tools is gone", room)
		}
	}
}

// TestFitPictures: pictures go before any step does.
func TestFitPictures(t *testing.T) {
	pic := codexapi.ContentPart{Type: "input_image", ImageURL: "data:image/png;base64," + strings.Repeat("A", 4000)}
	var items []codexapi.Item
	for i := range 6 {
		c := modeltest.Call(fmt.Sprintf("call_%d", i), "view_image", `{"path":"a.png"}`)
		items = append(items, c, codexapi.ToolResult(c, codexapi.Result{Parts: []codexapi.ContentPart{codexapi.TextPart("a.png"), pic}}))
	}
	got, left, ok := Fit(items, tokencount.Items(items)/2)
	if !ok || left.Pictures != 6 || left.Steps != 0 {
		t.Errorf("Fit: %+v, %v", left, ok)
	}
	if s := text(got[1]); strings.Contains(s, "base64") || !strings.Contains(s, "a picture was here") {
		t.Errorf("the output is %s", s)
	}
	if !strings.Contains(text(items[1]), "base64") {
		t.Error("Fit changed what it was given")
	}
	bare, left := WithoutPictures(items)
	if left.Pictures != 6 || strings.Contains(text(bare[11]), "base64") || !strings.Contains(text(items[11]), "base64") {
		t.Errorf("WithoutPictures: %+v", left)
	}
}

// TestFitMessages: the user's own words are cut last, and if they cannot be cut enough
// it says so.
func TestFitMessages(t *testing.T) {
	items := append([]codexapi.Item{said("短的一句"), said(strings.Repeat("一二三四五六七八九十", 2000))}, returned("a", 3000)...)
	got, left, ok := Fit(items, 1000)
	if !ok || left.Messages != 1 || left.Steps != 1 || tokencount.Items(got) > 1000 {
		t.Errorf("Fit: %+v, %v, %v", left, ok, sizes(got))
	}
	if !strings.Contains(text(got[0]), "短的一句") {
		t.Errorf("the short one is cut: %s", text(got[0]))
	}
	if _, _, ok := Fit(items, 60); ok {
		t.Error("60 tokens are room enough?")
	}
}

// TestFitAny makes up conversations, and rooms for them. Whatever they are: it fits, or
// says that it does not; calls and outputs are in pairs; nothing was changed that was
// given; and what is before the first change is the start of what there was.
func TestFitAny(t *testing.T) {
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(97, seed))
		var items []codexapi.Item
		n := 0
		for range 1 + r.IntN(12) {
			switch r.IntN(6) {
			case 0:
				items = append(items, said(strings.Repeat("改这里 ", 1+r.IntN(300))))
			case 1:
				items = append(items, fragment.New(fragment.UserShell, strings.Repeat("ok\n", r.IntN(3000))))
			default:
				if r.IntN(2) == 0 {
					items = append(items, codexapi.Item{Type: "reasoning", EncryptedContent: strings.Repeat("x", r.IntN(9000))})
				}
				var calls, outs []codexapi.Item
				for range 1 + r.IntN(3) {
					n++
					c := returned(fmt.Sprintf("call_%d", n), r.IntN(5000))
					calls, outs = append(calls, c[0]), append(outs, c[1])
				}
				items = append(append(items, calls...), outs...)
			}
		}
		was := slices.Clone(items)
		total := tokencount.Items(items)
		room := 200 + r.Int64N(total+1)
		got, left, ok := Fit(items, room)
		if n := tokencount.Items(got); ok != (n <= room) || !ok && room > 3000 {
			t.Errorf("seed %d: %d tokens for %d, and it says %v (%+v)", seed, n, room, ok, left)
		}
		if err := modeltest.PairingError(got); err != nil {
			t.Errorf("seed %d: %v", seed, err)
		}
		if !reflect.DeepEqual(items, was) {
			t.Errorf("seed %d: Fit changed what it was given", seed)
		}
		if left.Any() != (total > room) {
			t.Errorf("seed %d: %d tokens for %d, left out %+v", seed, total, room, left)
		}
		if again, more, _ := Fit(got, room); ok && (more.Any() || !reflect.DeepEqual(again, got)) {
			t.Errorf("seed %d: what fits was cut again", seed)
		}
		if left.Steps == 0 && len(got) != len(items) {
			t.Errorf("seed %d: %d items of %d, and no step is said to be gone", seed, len(got), len(items))
		}
	}
}
