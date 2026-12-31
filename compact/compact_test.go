package compact

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

func model(phase, text string) codexapi.Item {
	return codexapi.Item{Type: "message", Role: "assistant", Phase: phase, Content: []codexapi.ContentPart{{Type: "output_text", Text: text}}}
}

func call(name string) codexapi.Item {
	return codexapi.Item{Type: "function_call", CallID: "c1", Name: name, Arguments: "{}"}
}

// says is a message of the user's, noted as one.
func says(text string) codexapi.Item {
	it := codexapi.UserMessage(text)
	it.Notes = []codexapi.Note{{Kind: codexapi.UserText, By: codexapi.Author{Type: codexapi.ByUser}}}
	return it
}

// TestSummary: what is a summary, and what is not though it came whole.
func TestSummary(t *testing.T) {
	good := "## Task\n改名"
	no := false
	thought := codexapi.Item{Type: "reasoning", ID: "rs_1"}
	refusal := codexapi.Item{Type: "message", Role: "assistant", Content: []codexapi.ContentPart{{Type: "refusal"}}}
	for _, tt := range []struct {
		name  string
		reply codexapi.Response
		want  string // the summary; or
		why   string
		own   string // the same, asked with a prompt of the user's
	}{
		{"a summary", codexapi.Response{Output: []codexapi.Item{thought, model("final_answer", "\n"+good+"\n")}}, good, "", good},
		{"with a word before it", codexapi.Response{Output: []codexapi.Item{model("commentary", "我来写"), model("final_answer", good)}}, good, "", good},
		{"from a model that names no phase", codexapi.Response{Output: []codexapi.Item{model("", good)}}, good, "", good},
		{"nothing at all", codexapi.Response{}, "", "it wrote nothing", ""},
		{"thought only", codexapi.Response{Output: []codexapi.Item{thought}}, "", "it wrote nothing", ""},
		{"blanks", codexapi.Response{Output: []codexapi.Item{model("final_answer", " \n\n")}}, "", "it wrote nothing", ""},
		{"a refusal", codexapi.Response{Output: []codexapi.Item{refusal}}, "", "it refused", ""},
		{"on with the task", codexapi.Response{Output: []codexapi.Item{model("commentary", good), call("exec_command"), call("exec_command"), call("apply_patch")}},
			"", "it called apply_patch, exec_command", ""},
		{"not done", codexapi.Response{Output: []codexapi.Item{model("commentary", good)}, EndTurn: &no}, "", "it said it was not done", ""},
		{"a call written out", codexapi.Response{Output: []codexapi.Item{model("", "<|tool▁calls▁begin|>exec_command {\"cmd\":\"cat a.go\"}")}},
			"", "none of the headings is in what it wrote (\"<|tool▁calls▁begin|>exec_command {\\\"cmd\\\":\\\"cat a.go\\\"}\")", "<|tool▁calls▁begin|>exec_command {\"cmd\":\"cat a.go\"}"},
		{"a heading, and nothing under it", codexapi.Response{Output: []codexapi.Item{model("", "好的。\n## Task\n")}}, "", "none of the headings is in what it wrote (\"好的。\")", "好的。\n## Task"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, none := Request{}.Summary(&tt.reply)
			if got != tt.want || (none != nil) != (tt.why != "") || none != nil && none.Why != tt.why {
				t.Errorf("Summary = %q, %v; want %q, %q", got, none, tt.want, tt.why)
			}
			if got, _ := (Request{Prompt: "写三行"}).Summary(&tt.reply); got != tt.own {
				t.Errorf("asked with the user's prompt: %q, want %q", got, tt.own)
			}
		})
	}
	if s := start(strings.Repeat("长", 80)); s != strings.Repeat("长", 60)+"…" {
		t.Errorf("start = %q", s)
	}
}

// TestMessage: what the model is asked, and whose words that is.
func TestMessage(t *testing.T) {
	for _, tt := range []struct {
		r     Request
		again *NoSummary
		want  []string
		not   string
	}{
		{Request{}, nil, []string{DefaultPrompt}, "The user said what matters"},
		{Request{Prompt: "写三行"}, nil, []string{"写三行"}, "## Task"},
		{Request{Keep: "端口号"}, nil, []string{DefaultPrompt, "\n端口号"}, "too long to be read whole"},
		{Request{Prompt: "写三行", Keep: "端口号"}, &NoSummary{"it called exec_command"},
			[]string{"写三行", "\n端口号", "wrote no summary: it called exec_command. Write it now"}, "## Task"},
		{Request{Left: LeftOut{Steps: 5, Calls: 1, Outputs: 1, Pictures: 2, Messages: 1, Tokens: 4518}}, nil, []string{DefaultPrompt,
			"left out is the first 5 replies, with 1 call and what they returned; the middle of 1 tool output; 2 pictures; the middle of 1 message of the user's.", "Do not guess"}, "4518"},
	} {
		it := tt.r.Message(tt.again)
		if k, _ := fragment.KindOf(it); k != fragment.CompactionPrompt || it.Role != fragment.Developer {
			t.Errorf("%+v: a message of the %s's, noted %+v", tt.r, it.Role, it.Notes)
		}
		text := it.Content[0].Text
		at := 0
		for _, w := range tt.want {
			i := strings.Index(text[at:], w)
			if i < 0 {
				t.Errorf("%+v: %q is not in it, after the rest:\n%s", tt.r, w, text)
				break
			}
			at += i
		}
		if strings.Contains(text, tt.not) {
			t.Errorf("%+v: %q is in it:\n%s", tt.r, tt.not, text)
		}
	}
}

// TestReplace: what is left of a conversation with one of each thing in it.
func TestReplace(t *testing.T) {
	picture := codexapi.Item{Type: "message", Role: "user", Content: []codexapi.ContentPart{
		codexapi.TextPart(`<image name=[Image #1] path="/work/a.png">`), {Type: "input_image", ImageURL: "data:image/png;base64,AAAA"},
		codexapi.TextPart("The image was resized from 9x9 to 3x3 pixels."), codexapi.TextPart("</image>"), codexapi.TextPart("这是什么？")}}
	byKcodex := codexapi.Author{Type: codexapi.ByHarness}
	picture.Notes = []codexapi.Note{{Kind: fragment.ImageLabel, By: byKcodex}, {Kind: codexapi.UserImage, By: codexapi.Author{Type: codexapi.ByUser}},
		{Kind: fragment.ImageResized, By: byKcodex}, {Kind: fragment.ImageLabel, By: byKcodex}, {Kind: codexapi.UserText, By: codexapi.Author{Type: codexapi.ByUser}}}
	// kcodex writes none like it; somebody else's file may have it.
	mixed := codexapi.Item{Type: "message", Role: "user", Content: []codexapi.ContentPart{codexapi.TextPart("现在 12 点"), codexapi.TextPart("去吃饭")},
		Notes: []codexapi.Note{{Kind: "clock", By: byKcodex}, {Kind: codexapi.UserText, By: codexapi.Author{Type: codexapi.ByUser}}}}
	items := []codexapi.Item{
		fragment.New(fragment.Instructions, "旧提示词"),
		fragment.New(fragment.EnvironmentContext, "<cwd>/work</cwd>"),
		says("<environment_context>这是我贴的</environment_context>"), // it looks like kcodex's, and is not
		{Type: "reasoning", ID: "rs_1"}, call("exec_command"), {Type: "function_call_output", CallID: "c1", Output: "很长"},
		model("final_answer", "做完了"),
		picture,
		fragment.HostContext("open_file", "menu.txt", false),
		fragment.New(fragment.UserShell, "$ ls"),
		fragment.New(fragment.ConversationSummary, "上一份摘要"),
		codexapi.UserMessage("老会话里的话，没有账"),
		codexapi.ConfigurationUpdate("high"),
		mixed,
	}
	whole := Replace(items, "新提示词", "## Task\n改名", UserTokens, 0)
	got := whole.Items
	if whole.Said != 4 || whole.Left != 0 {
		t.Errorf("%d of the user's messages are in it, %d left out", whole.Said, whole.Left)
	}
	want := []string{
		"developer: 新提示词",
		"user: <environment_context>这是我贴的</environment_context>",
		`user: <image name=[Image #1] path="/work/a.png">|image content omitted because the conversation was summarized|</image>|这是什么？`,
		"user: <external_open_file>menu.txt</external_open_file>", // Lesson 100
		"user: 老会话里的话，没有账",
		"user: 去吃饭",
	}
	var lines []string
	for _, it := range got[:len(got)-1] {
		var parts []string
		for _, p := range it.Content {
			parts = append(parts, p.Text)
		}
		lines = append(lines, it.Role+": "+strings.Join(parts, "|"))
		if it.Notes != nil && len(it.Notes) != len(it.Content) {
			t.Errorf("%d parts, %d notes", len(it.Content), len(it.Notes))
		}
	}
	if !slices.Equal(lines, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	last := got[len(got)-1]
	body, ok := fragment.Body(fragment.ConversationSummary, last.Content[0].Text)
	if k, _ := fragment.KindOf(last); k != fragment.ConversationSummary || !ok || !strings.HasSuffix(body, "\n\n## Task\n改名\n") ||
		!strings.Contains(body, "do not answer them again") || strings.Contains(body, "There were more") || strings.Contains(body, "you wrote") {
		t.Errorf("the summary is %+v", last)
	}
	if items[7].Content[1].Type != "input_image" { // the picture of the caller's
		t.Error("the conversation it was made of has changed")
	}

	// Again, and again: the last summary is the only one there is, and the user's
	// words are there once.
	again := Replace(append(got, says("再来")), "新提示词", "## Task\n二", UserTokens, 0).Items
	if len(again) != len(got)+1 || fragment.Last(again, fragment.ConversationSummary) != len(again)-1 {
		t.Errorf("a second time: %d items", len(again))
	}
	if nobody := Replace([]codexapi.Item{call("a")}, "", "## Task\n一", UserTokens, 0).Items; len(nobody) != 1 || strings.Contains(nobody[0].Content[0].Text, "messages above") {
		t.Errorf("of a conversation without a word of the user's: %+v", nobody)
	}
}

// TestReplaceRoom: the latest of the user's messages, no more than there is room
// for: the one it goes through is cut, and says so; those before are counted.
func TestReplaceRoom(t *testing.T) {
	var items []codexapi.Item
	for i := range 40 {
		items = append(items, says(fmt.Sprintf("第 %d 句，%s完", i, strings.Repeat("改这里，别动那里。", 20))), model("", "好"))
	}
	one := tokencount.Item(items[0])
	for _, room := range []int64{0, leastCut - 1, leastCut, one - 1, one, one + leastCut - 1, 3*one + 60, 20*one + 10, 100 * one} {
		made := Replace(items, "", "## Task\n改名", room, 0)
		short := made.Items
		said, last := short[:len(short)-1], short[len(short)-1].Content[0].Text
		if n := tokencount.Items(said); n > room {
			t.Errorf("room for %d tokens: %d are there", room, n)
		}
		whole, cut := 0, 0
		for i, it := range said {
			text := it.Content[0].Text
			switch {
			case strings.HasSuffix(text, "完") && !strings.Contains(text, "truncated…"):
				whole++
			case i == 0 && strings.HasPrefix(text, "第 ") && strings.HasSuffix(text, "完"):
				cut++
			default:
				t.Errorf("room for %d tokens: message %d is %q", room, i, text)
			}
		}
		if n := min(int(room/one), 40); whole != n && whole != n-1 {
			t.Errorf("room for %d tokens: %d messages, %d of them whole", room, len(said), whole)
		}
		left := fmt.Sprintf("There were more before those (%d)", 40-whole-cut)
		if made.Said != whole+cut || made.Left != 40-made.Said || strings.Contains(last, left) != (made.Left > 0) {
			t.Errorf("room for %d tokens, %d left out: %q", room, 40-whole-cut, last)
		}
	}
}

// TestReplaceDropped: what was left out the time before is not in what is made
// short now, and is still left out.
func TestReplaceDropped(t *testing.T) {
	long := strings.Repeat("改这里，别动那里。", 20)
	var items []codexapi.Item
	for range 6 {
		items = append(items, says(long), model("", "好"))
	}
	one := tokencount.Item(items[0])
	first := Replace(items, "", "## Task\n一", 3*one, 0)
	if first.Said != 3 || first.Left != 3 {
		t.Fatalf("%d kept, %d left out", first.Said, first.Left)
	}
	items = append(first.Items, says(long), model("", "好"))
	for room, want := range map[int64][2]int{100 * one: {4, 3}, 2 * one: {2, 5}} {
		made := Replace(items, "", "## Task\n二", room, first.Left)
		last := made.Items[len(made.Items)-1].Content[0].Text
		if made.Said != want[0] || made.Left != want[1] || !strings.Contains(last, fmt.Sprintf("There were more before those (%d)", want[1])) {
			t.Errorf("room for %d tokens: %d kept, %d left out, want %v: %.400s", room, made.Said, made.Left, want, last)
		}
	}
}

// TestReplaceLongMessage: one that is longer by itself than there is room for:
// a log the user pasted, with what to do about it before and after.
func TestReplaceLongMessage(t *testing.T) {
	log := strings.Repeat("2031-05-06T07:00:00 ERROR 0x3f9a1c\n", 9000)
	it := says("为什么会这样？\n" + log + "别改 legacy/。")
	it.Content = append(it.Content, codexapi.TextPart("就这些"))
	it.Notes = append(it.Notes, it.Notes[0])
	short := Replace([]codexapi.Item{says("更早的一句"), it}, "", "## Task\n查错", UserTokens, 0).Items
	text := short[0].Content[0].Text
	if len(short) != 2 || !strings.HasPrefix(text, "为什么会这样？\n") || !strings.HasSuffix(text, "别改 legacy/。\n就这些") || !strings.Contains(text, "tokens truncated…") {
		t.Errorf("%d items, the first %q … %q", len(short), text[:60], text[len(text)-60:])
	}
	if n := excerpt.Tokens(text); n > UserTokens || n < UserTokens*9/10 {
		t.Errorf("%d tokens of it are there", n)
	}
	if len(short[0].Notes) != 1 || !fragment.ByUser(short[0].Notes[0]) {
		t.Errorf("noted as %+v", short[0].Notes)
	}
}

func TestRoom(t *testing.T) {
	for window, want := range map[int64]int64{0: 20_000, 258_400: 20_000, 80_000: 20_000, 30_400: 7_600} {
		if got := Room(window); got != want {
			t.Errorf("Room(%d) = %d, want %d", window, got, want)
		}
	}
}

// TestWorth: there is something to write down once the model, a tool or a
// command said something; not again before that.
func TestWorth(t *testing.T) {
	summary := fragment.New(fragment.ConversationSummary, "摘要")
	base := []codexapi.Item{fragment.New(fragment.Instructions, "提示词"), fragment.New(fragment.EnvironmentContext, "/work"), says("在吗")}
	for name, tt := range map[string]struct {
		more []codexapi.Item
		want bool
	}{
		"nothing but the user":       {nil, false},
		"an effort, the tools":       {[]codexapi.Item{codexapi.ConfigurationUpdate("high"), {Type: "additional_tools"}}, false},
		"an answer":                  {[]codexapi.Item{model("", "在")}, true},
		"a call":                     {[]codexapi.Item{call("a")}, true},
		"a command of the user's":    {[]codexapi.Item{fragment.New(fragment.UserShell, "$ make")}, true},
		"just summed up":             {[]codexapi.Item{model("", "在"), summary}, false},
		"summed up, and the user on": {[]codexapi.Item{model("", "在"), summary, says("那好")}, false},
		"summed up, and gone on":     {[]codexapi.Item{model("", "在"), summary, says("那好"), model("", "好")}, true},
	} {
		if got := Worth(append(slices.Clip(base), tt.more...)); got != tt.want {
			t.Errorf("%s: %t", name, got)
		}
	}
	if Worth(nil) {
		t.Error("an empty conversation is worth it")
	}
}

// TestSettled: what the user said, and nobody has done anything about, is not to end what a summary
// is asked for of. Lesson 105.
func TestSettled(t *testing.T) {
	out := codexapi.Item{Type: "function_call_output", CallID: "c1"}
	stopped := fragment.New(fragment.TurnAborted, "停了")
	for name, tt := range map[string]struct {
		items []codexapi.Item
		want  int
	}{
		"nothing":            {nil, 0},
		"a question":         {[]codexapi.Item{model("final_answer", "三处。"), says("哪一处？")}, 1},
		"the first question": {[]codexapi.Item{fragment.New(fragment.Instructions, "x"), says("哪一处？")}, 0},
		"it was stopped":     {[]codexapi.Item{model("final_answer", "三处。"), says("哪一处？"), stopped}, 1},
		"two of them":        {[]codexapi.Item{model("final_answer", "三处。"), says("哪一处？"), stopped, says("算了，看 b"), stopped}, 1},
		"a step":             {[]codexapi.Item{says("看 a"), call("lookup"), out}, 3},
		"stopped after it":   {[]codexapi.Item{says("看 a"), call("lookup"), out, stopped}, 4},
		"it was answered":    {[]codexapi.Item{says("哪一处？"), model("final_answer", "第二处。")}, 2},
	} {
		if got := Settled(tt.items); len(got) != tt.want || Open(tt.items) != (tt.want < len(tt.items)) {
			t.Errorf("%s: %d of %d, open: %v", name, len(got), len(tt.items), Open(tt.items))
		}
	}
}
