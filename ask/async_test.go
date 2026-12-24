package ask

import (
	"reflect"
	"strings"
	"testing"
)

func TestCheckAsync(t *testing.T) {
	for _, tt := range []struct {
		name string
		qs   []AsyncQuestion
		want string
	}{
		{"no question", nil, "questions must not be empty"},
		{"a blank title", []AsyncQuestion{{Title: "删哪几条？"}, {Title: " \n"}}, "question titles must not be empty"},
		{"options, and none in them", []AsyncQuestion{{Title: "删哪几条？", Options: []string{}}}, "options must contain at least one non-empty answer"},
		{"a blank option", []AsyncQuestion{{Title: "删哪几条？", Options: []string{"1 和 3", " "}}}, "options must contain at least one non-empty answer"},
		{"no options", []AsyncQuestion{{Title: "删哪几条？"}}, ""},
		{"one option", []AsyncQuestion{{Title: "删哪几条？", Options: []string{"1 和 3"}}}, ""},
	} {
		got := ""
		if err := CheckAsync(tt.qs); err != nil {
			got = err.Error()
		}
		if got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestMessage: byte for byte what Codex sends (answered_question_tests.rs
// has the same shape), "<" and all.
func TestMessage(t *testing.T) {
	qs := Post("call_1", []AsyncQuestion{{Title: "删哪几条？", Options: []string{"1 和 3", "只删 1"}}, {Title: "以后\r\n留几天？"}})
	want := `<send_user_message_question_reply>
[{"answer":"只删 1","question":"删哪几条？","questionItemId":"[\"request_user_input_async\",\"call_1\",0]"},{"answer":"<30 天","question":"以后  留几天？","questionItemId":"[\"request_user_input_async\",\"call_1\",1]"}]
</send_user_message_question_reply>`
	rs := []Reply{qs[0].Reply("只删 1"), qs[1].Reply("<30 天")}
	got := Message(rs...)
	if got != want {
		t.Errorf("Message:\n%s\nwant\n%s", got, want)
	}
	if back, ok := ParseMessage(" " + got + "\n"); !ok || !reflect.DeepEqual(back, rs) {
		t.Errorf("read back: %+v, %v; want %+v", back, ok, rs)
	}
	if s := Quote(rs); s != "> 删哪几条？\n\n只删 1\n\n> 以后  留几天？\n\n<30 天" {
		t.Errorf("Quote: %q", s)
	}
}

// TestReplyLong: a long question is cut at the end of a character, and
// the answer never is.
func TestReplyLong(t *testing.T) {
	long := strings.Repeat("删", 1000)
	r := Posted{ID: "x", Title: "a" + long}.Reply(long)
	if r.Question != "a"+strings.Repeat("删", 170) || r.Answer != long { // 1 + 170*3 = 511; the 171st would end at 514
		t.Errorf("question of %d bytes, answer of %d", len(r.Question), len(r.Answer))
	}
	if r := (Posted{Title: strings.Repeat("a", 512)}).Reply(""); len(r.Question) != 512 {
		t.Errorf("a question of 512 bytes is cut to %d", len(r.Question))
	}
}

// TestParseMessageOther: what is not replies from end to end is a message
// like any other. An answer may have the marks in it.
func TestParseMessageOther(t *testing.T) {
	m := Message(Posted{ID: "x", Title: "删吗？"}.Reply("好 " + repliesClose + "\n" + repliesOpen))
	if rs, ok := ParseMessage(m); !ok || len(rs) != 1 || rs[0].Answer != "好 "+repliesClose+"\n"+repliesOpen {
		t.Errorf("an answer with the marks in it: %+v, %v", rs, ok)
	}
	for _, s := range []string{
		"", "好", m + " 顺便把 README 也改了", "回答：" + m, strings.TrimSuffix(m, repliesClose), strings.TrimPrefix(m, repliesOpen),
		repliesOpen + "\n[]\n" + repliesClose,
		repliesOpen + "\n好\n" + repliesClose,
		repliesOpen + "\n" + `[{"answer":"好","question":"删吗？"}]` + "\n" + repliesClose, // for which question?
	} {
		if rs, ok := ParseMessage(s); ok {
			t.Errorf("%q is taken for replies: %+v", s, rs)
		}
	}
}
