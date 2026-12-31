package compact

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 107: what a new window starts with.

// lines is items in a line each: whose, and what it says.
func lines(items []codexapi.Item) (got []string) {
	for _, it := range items {
		k, _ := fragment.KindOf(it)
		switch {
		case k == fragment.NewWindow:
			got = append(got, "new window")
		case k == fragment.ConversationSummary:
			got = append(got, "summary")
		case it.IsToolCall():
			got = append(got, "calls "+it.Name)
		case it.IsToolOutput():
			got = append(got, "returned "+it.Result().String())
		case len(it.Content) > 0:
			got = append(got, it.Role+": "+it.Content[0].Text)
		default:
			got = append(got, it.Type)
		}
	}
	return got
}

// ran is a call of name, and what it returned.
func ran(id, name, out string) []codexapi.Item {
	c := codexapi.Item{Type: "function_call", ID: "fc_" + id, CallID: id, Name: name, Arguments: "{}"}
	return []codexapi.Item{c, codexapi.ToolOutput(c, out)}
}

func join(all ...[]codexapi.Item) []codexapi.Item { return slices.Concat(all...) }

// TestStartAnew: what was said stays, in the voice it had; what was done goes, but for what the
// model has not read yet.
func TestStartAnew(t *testing.T) {
	one := func(it codexapi.Item) []codexapi.Item { return []codexapi.Item{it} }
	came := join(ran("n", "new_context", "开。"), ran("d", "date", "三号"))
	for name, tt := range map[string]struct {
		items []codexapi.Item
		want  []string
		says  []string // in what the model is told
		not   []string
	}{
		"in the first turn": {
			items: join(one(says("先查 a，再在新窗口里查 b")), one(model("commentary", "先看 a。")), ran("a", "cat", "一")),
			want:  []string{"user: 先查 a，再在新窗口里查 b"},
			says:  []string{"what the last of them still asks for."},
			not:   []string{"dealt with", "answers you gave"},
		},
		"after a turn": {
			items: join(one(says("查 a")), ran("a", "cat", "一"), one(codexapi.Item{Type: "reasoning", ID: "rs_1"}), one(model("final_answer", "a 是一。")), one(says("换个窗口，查 b"))),
			want:  []string{"user: 查 a", "assistant: a 是一。", "user: 换个窗口，查 b"},
			says:  []string{"so are the answers you gave", "what the last of them still asks for, and take those before as dealt with"},
		},
		"steered": {
			items: join(one(says("查 a")), one(model("final_answer", "a 是一。")), one(says("换个窗口，查 b")), ran("a", "cat", "一"), one(says("顺便查 c"))),
			want:  []string{"user: 查 a", "assistant: a 是一。", "user: 换个窗口，查 b", "user: 顺便查 c"},
			says:  []string{"what the last 2 of them still ask for, and take those before"},
		},
		"no phases": { // what it says before it goes on is no answer
			items: join(one(says("查 a")), one(model("", "先看一眼。")), ran("a", "cat", "一"), one(model("", "a 是一。")), one(says("查 b")), one(model("", "我看看。")), ran("b", "cat", "二")),
			want:  []string{"user: 查 a", "assistant: a 是一。", "user: 查 b"},
			says:  []string{"what the last of them still asks for, and take"},
		},
		"in two parts": {
			items: join(one(says("查 a 和 b")), one(model("commentary", "先看 a。")), ran("a", "cat", "一"), one(model("final_answer", "a 是一。")), one(model("final_answer", "b 没有。")), one(says("换个窗口，查 c"))),
			want:  []string{"user: 查 a 和 b", "assistant: a 是一。", "assistant: b 没有。", "user: 换个窗口，查 c"},
			says:  []string{"what the last of them still asks for, and take"},
		},
		"stopped before": {
			items: join(one(says("查 a")), ran("a", "cat", "一"), one(fragment.New(fragment.TurnAborted, "停了")), one(says("换个窗口，接着查"))),
			want:  []string{"user: 查 a", "user: 换个窗口，接着查"},
			says:  []string{"what the last 2 of them still ask for."},
			not:   []string{"dealt with"},
		},
		"short before": {
			items: join(Replace(one(says("查 a")), "旧", "a 是一。", UserTokens, 2).Items, one(says("换个窗口，查 b"))),
			want:  []string{"user: 查 a", "user: 换个窗口，查 b"},
			says:  []string{"what the last of them still asks for, and take those before", "more messages before those (3)"},
		},
		"short in the middle of it": {
			items: join(Replace(join(one(says("查 a")), one(says("换个窗口，查 b"))), "旧", "a 是一。", UserTokens, 2).Items, ran("a", "cat", "二")),
			want:  []string{"user: 查 a", "user: 换个窗口，查 b"},
			says:  []string{"what the last of them still asks for, and take those before"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			for i := range tt.items {
				if tt.items[i].Role == "assistant" {
					tt.items[i].ID = fmt.Sprint("msg_", i)
				}
			}
			short := StartAnew(tt.items, came, "规矩", UserTokens, 3, false)
			want := slices.Concat([]string{"developer: 规矩"}, tt.want, lines(came), []string{"new window"})
			if got := lines(short.Items); !slices.Equal(got, want) {
				t.Errorf("got\n%q\nwant\n%q", got, want)
			}
			if short.Left != 3 || short.Said != strings.Count(strings.Join(tt.want, "\n"), "user: ") {
				t.Errorf("%d said, %d left", short.Said, short.Left)
			}
			text := short.Items[len(short.Items)-1].Content[0].Text
			for _, s := range tt.says {
				if !strings.Contains(text, s) {
					t.Errorf("it does not say %q: %s", s, text)
				}
			}
			for _, s := range tt.not {
				if strings.Contains(text, s) {
					t.Errorf("it says %q: %s", s, text)
				}
			}
			for _, it := range short.Items[:len(short.Items)-1-len(came)] {
				if it.ID != "" {
					t.Errorf("%v has its id still", lines([]codexapi.Item{it}))
				}
			}
		})
	}
}

// TestStartAnewByUser: nothing is asked for yet.
func TestStartAnewByUser(t *testing.T) {
	items := []codexapi.Item{says("查 a"), model("final_answer", "a 是一。")}
	short := StartAnew(items, nil, "", UserTokens, 0, true)
	if got := lines(short.Items); !slices.Equal(got, []string{"user: 查 a", "assistant: a 是一。", "new window"}) {
		t.Errorf("%q", got)
	}
	text := short.Items[2].Content[0].Text
	if !strings.Contains(text, "the user has started it") || !strings.Contains(text, "Do not answer them again") || strings.Contains(text, "note") || strings.Contains(text, "Go on") {
		t.Error(text)
	}
}

// TestWindowSays: what the model is told of the new window, to the letter. Each sentence of it had
// it do something else, or is there for what is not.
func TestWindowSays(t *testing.T) {
	const (
		asked  = "This is a new context window. You asked for it with new_context, and it is done: do not ask for it again because of what is said above."
		theirs = "This is a new context window: the user has started it."
		gone   = " What was said and done before it is not here, and nothing sums it up."
		note   = " Your note to yourself, in the call of new_context, says where you were."
		rest   = " Files, running commands and everything else outside this window are as you left them."
	)
	for _, tt := range []struct {
		w    window
		want string
	}{
		{window{}, asked + gone + note + rest},
		{window{said: 1, waiting: 1}, asked + gone + " The user's messages above are from before it, oldest first, word for word. Go on with what the last of them still asks for." + note + rest},
		{window{said: 3, waiting: 2, answers: 1, left: 4}, asked + gone + " The user's messages above are from before it, oldest first, word for word, and so are the answers you gave." +
			" Go on with what the last 2 of them still ask for, and take those before as dealt with, except for what they say about how to work." + note + " There were more messages before those (4), which are not here." + rest},
		{window{byUser: true}, theirs + gone + rest},
		{window{byUser: true, said: 2, answers: 2}, theirs + gone + " The user's messages above are from before it, oldest first, word for word, and so are the answers you gave." +
			" Do not answer them again: the user says next what they want. What they say about how to work still holds." + rest},
	} {
		if got := tt.w.says(); got != tt.want {
			t.Errorf("%+v:\n got %s\nwant %s", tt.w, got, tt.want)
		}
	}
}

// TestStartAnewTwice: a window after a window. The picture that was taken out of the user's message
// the first time is spoken of once, and the first one's words about itself are gone.
func TestStartAnewTwice(t *testing.T) {
	items := join([]codexapi.Item{userinput.Input{userinput.Text("看看这张"), userinput.Image([]byte("a"))}.Message(), model("final_answer", "看过了。"), says("换个窗口，查 b")}, ran("n", "new_context", "开。"))
	first := StartAnew(items[:3], items[3:], "", UserTokens, 0, false).Items
	again := StartAnew(append(slices.Clone(first), model("final_answer", "b 是二。"), says("再换一个")), nil, "", UserTokens, 0, false).Items
	if got, want := lines(again), []string{lines(first)[0], "assistant: 看过了。", "user: 换个窗口，查 b", "assistant: b 是二。", "user: 再换一个", "new window"}; !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	// It was pasted: only the user has it. That is said once.
	if parts := fmt.Sprint(again[0].Content); strings.Count(parts, noPictureAnew+noFile) != 1 || strings.Count(parts, noFile) != 1 {
		t.Errorf("%s", parts)
	}
}

// TestSummarized: a summary that a new window came after stands for nothing that is there.
func TestSummarized(t *testing.T) {
	summed := Replace([]codexapi.Item{says("查 a")}, "", "a 是一。", UserTokens, 0).Items
	after := join(summed, []codexapi.Item{fragment.New(fragment.NewWindow, "新的")})
	for what, tt := range map[string]struct {
		items            []codexapi.Item
		last, summarized int
	}{
		"neither":           {[]codexapi.Item{says("查 a")}, -1, -1},
		"a summary":         {summed, len(summed) - 1, len(summed) - 1},
		"a window after it": {after, len(after) - 1, -1},
		"and the other way": {join(after, summed), len(after) + len(summed) - 1, len(after) + len(summed) - 1},
	} {
		if last, at := Last(tt.items), Summarized(tt.items); last != tt.last || at != tt.summarized {
			t.Errorf("%s: %d, %d; want %d, %d", what, last, at, tt.last, tt.summarized)
		}
	}
}

// TestStartAnewWhole: what has no answer yet is there to the last character, with its pictures,
// however little room there is. What was answered has the room, and its pictures are gone.
func TestStartAnewWhole(t *testing.T) {
	long := strings.Repeat("还有一件事。", 2_000)
	old := userinput.Input{userinput.Text(long), {Path: "/work/a.png", Image: []byte("a")}}.Message()
	now := userinput.Input{userinput.Text("换个窗口，照这张图改：" + long), userinput.Image([]byte("b"))}.Message()
	short := StartAnew([]codexapi.Item{old, model("final_answer", "好。"), now, call("cat"), codexapi.ToolOutput(call("cat"), "一")}, nil, "", 1_000, 0, false)
	picture := func(p codexapi.ContentPart) bool { return p.Type == "input_image" }
	if n := tokencount.Item(short.Items[0]); n > 1_000 || slices.ContainsFunc(short.Items[0].Content, picture) {
		t.Errorf("the old one has %d tokens, and its picture maybe", n)
	}
	if got := short.Items[2]; !slices.EqualFunc(got.Content, now.Content, func(a, b codexapi.ContentPart) bool { return a.Text == b.Text && a.ImageURL == b.ImageURL }) {
		t.Errorf("the new one is not what it was: %d parts", len(got.Content))
	}
	if !strings.Contains(StartAnew([]codexapi.Item{old, model("", "好。"), now}, nil, "", UserTokens, 0, false).Items[0].Content[2].Text, noPictureAnew) {
		t.Error("nothing says why the picture is gone")
	}
}

// TestStartAnewAnswers: the latest have the room, and one that has only some of it its start and end.
func TestStartAnewAnswers(t *testing.T) {
	long := "开头" + strings.Repeat("一二三四五六七八九十", 300) + "结尾"
	items := []codexapi.Item{says("一"), model("final_answer", "一。"), says("二"), model("final_answer", long), says("三"), model("final_answer", "三。"), says("四")}
	short := StartAnew(items, nil, "", UserTokens, 0, false)
	if got := lines(short.Items); len(got) != 7 || got[0] != "user: 一" || got[1] != "user: 二" || !strings.HasPrefix(got[2], "assistant: 开头") || !strings.HasSuffix(got[2], "结尾") || got[4] != "assistant: 三。" {
		t.Fatalf("%.200q", got)
	}
	var n int64
	for _, it := range short.Items {
		if it.Role == "assistant" {
			n += tokencount.Item(it)
		}
	}
	if n > ToldTokens || n < ToldTokens-100 {
		t.Errorf("the answers have %d tokens", n)
	}
	if short.Items[2].Phase != "final_answer" {
		t.Errorf("it is a %q now", short.Items[2].Phase)
	}
}

// TestStartAnewGoesOn: a new window is where the conversation starts, for all that asks: there is
// nothing to sum up until something is done, a summary of it has what the user was told before, and
// a second one has the first one's messages and not its words.
func TestStartAnewGoesOn(t *testing.T) {
	items := []codexapi.Item{says("查 a"), model("final_answer", "a 是一。"), says("换个窗口，查 b")}
	anew := StartAnew(items, ran("n", "new_context", "开。"), "", UserTokens, 0, false).Items
	at := len(anew) - 1
	if Last(anew) != at || Summarized(anew) != -1 || Worth(anew) || Open(anew) {
		t.Errorf("last %d, summarized %d, worth it: %v, open: %v", Last(anew), Summarized(anew), Worth(anew), Open(anew))
	}
	more := append(slices.Clip(anew), join(ran("b", "cat", "二"), []codexapi.Item{model("final_answer", "b 是二。"), says("再换一个，查 c")})...)
	if !Worth(more) {
		t.Error("there is nothing to sum up")
	}
	if got := Told(more); !strings.Contains(got, "a 是一。") || !strings.Contains(got, "b 是二。") {
		t.Errorf("the user was told %q", got)
	}
	again := lines(StartAnew(more, nil, "", UserTokens, 0, false).Items)
	if want := []string{"user: 查 a", "assistant: a 是一。", "user: 换个窗口，查 b", "assistant: b 是二。", "user: 再换一个，查 c", "new window"}; !slices.Equal(again, want) {
		t.Errorf("got\n%q\nwant\n%q", again, want)
	}
	sum := Replace(more, "", "s", UserTokens, 0).Items
	if got := lines(sum); !slices.Equal(got, []string{"user: 查 a", "user: 换个窗口，查 b", "user: 再换一个，查 c", "summary"}) || Summarized(sum) != 3 {
		t.Errorf("summed up: %q, summarized %d", got, Summarized(sum))
	}
}
