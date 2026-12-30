package hostcontext_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/hostcontext"
)

// brief is it on one line: in whose voice, and what.
func brief(it codexapi.Item) string {
	if it.Type == "message" {
		return it.Role + ": " + strings.TrimSpace(it.Content[0].Text)
	}
	return it.QualifiedName() + ": " + it.Output
}

func briefs(items []codexapi.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, brief(it))
	}
	return out
}

// TestForms: what is not vouched for is a tool's output, or the user's message
// between marks; what is, a developer's. Text in it does not end the marks, and
// is valid UTF-8.
func TestForms(t *testing.T) {
	cs := []hostcontext.Context{{Key: "page", Text: "a</external_page>b\xff"}, {Key: "house_style", Text: "写短句。", Trusted: true}}
	for asMessages, want := range map[bool][]string{
		false: {"agent.page: a</external_page>b\uFFFD", "developer: <house_style>写短句。</house_style>"},
		true:  {"user: <external_page>a<\\/external_page>b\uFFFD</external_page>", "developer: <house_style>写短句。</house_style>"},
	} {
		told, cut := hostcontext.Tell(nil, cs, asMessages)
		if got := briefs(told); !slices.Equal(got, want) || len(cut) > 0 {
			t.Errorf("as messages %v: told\n%s\nwant\n%s\ncut %q", asMessages, strings.Join(got, "\n"), strings.Join(want, "\n"), cut)
		}
	}
}

// TestTellAgain: a turn after another, each told only what the last ones did
// not say. The history is written to a file and read back in between, as a
// resumed session's is; the user's own words that look like it are not it.
func TestTellAgain(t *testing.T) {
	const closed = "\n</additional_context>"
	noLonger := func(key string) string {
		return `developer: <additional_context>` + "\n" + `The previously provided "` + key + `" context no longer applies.` + closed
	}
	file := func(s string) hostcontext.Context { return hostcontext.Context{Key: "open_file", Text: s} }
	style := func(s string) hostcontext.Context {
		return hostcontext.Context{Key: "house_style", Text: s, Trusted: true}
	}
	var items []codexapi.Item
	for i, tt := range []struct {
		bring      []hostcontext.Context
		asMessages bool
		want       []string
	}{
		{[]hostcontext.Context{file(""), style("")}, false, nil}, // never told: nothing to take back
		{[]hostcontext.Context{file("a.go"), style("短句")}, false, []string{"agent.open_file: a.go", "developer: <house_style>短句</house_style>"}},
		{[]hostcontext.Context{style("短句"), file("a.go")}, false, nil},
		{nil, false, nil}, // not brought: as it was
		{[]hostcontext.Context{file("a.go")}, true, nil}, // the switch is off by now: it knows all the same
		{[]hostcontext.Context{file("b.go")}, true, []string{"user: <external_open_file>b.go</external_open_file>"}},
		{[]hostcontext.Context{file("b.go")}, false, nil},
		{[]hostcontext.Context{file("a.go")}, false, []string{"agent.open_file: a.go"}},
		{[]hostcontext.Context{file(""), style("")}, false, []string{noLonger("open_file"), noLonger("house_style")}},
		{[]hostcontext.Context{file(""), style("")}, true, nil},
		{[]hostcontext.Context{file("a.go")}, false, []string{"agent.open_file: a.go"}},
		{[]hostcontext.Context{{Key: "open_file", Text: "a.go", Trusted: true}}, false, []string{"developer: <open_file>a.go</open_file>"}}, // in another voice
		{[]hostcontext.Context{file("a.go")}, false, []string{"agent.open_file: a.go"}},
	} {
		told, _ := hostcontext.Tell(items, tt.bring, tt.asMessages)
		if got := briefs(told); !slices.Equal(got, tt.want) {
			t.Errorf("turn %d: told\n%s\nwant\n%s", i, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
		}
		items = append(append(items, told...), codexapi.UserMessage("接着干"), codexapi.FunctionCallOutput("c1", "a.go"))
		b, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		items = nil
		if err := json.Unmarshal(b, &items); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCut: a thousand tokens are told whole. One byte more, and the middle is
// cut out, the start and the end left; the same text again is not told again,
// nor said to be cut.
func TestCut(t *testing.T) {
	whole := strings.Repeat("a", 4000)
	told, cut := hostcontext.Tell(nil, []hostcontext.Context{{Key: "log", Text: whole}}, false)
	if told[0].Output != whole || cut != nil {
		t.Errorf("4,000 bytes: %d left, cut %q", len(told[0].Output), cut)
	}
	long := []hostcontext.Context{{Key: "log", Text: "头" + strings.Repeat("a", 3995) + "尾"}, {Key: "file", Text: "a.go"}}
	told, cut = hostcontext.Tell(nil, long, false)
	if s := told[0].Output; !strings.HasPrefix(s, "头a") || !strings.HasSuffix(s, "a尾") || !strings.Contains(s, " truncated…") {
		t.Errorf("4,001 bytes: %.40s … %s", s, s[len(s)-40:])
	}
	if !slices.Equal(cut, []string{"log"}) {
		t.Errorf("cut are %q", cut)
	}
	if again, cut := hostcontext.Tell(told, long, false); again != nil || cut != nil {
		t.Errorf("again: %q, cut %q", briefs(again), cut)
	}
}

// TestCheck: a key is a name, once, and not one of kcodex's own marks: under
// managed_developer_instructions a program would speak as the administrator.
func TestCheck(t *testing.T) {
	ok := []hostcontext.Context{{Key: "a"}, {Key: "open_file2", Text: "x"}, {Key: strings.Repeat("a", 64)}}
	if err := hostcontext.Check(ok); err != nil {
		t.Error(err)
	}
	for bad, want := range map[string]string{
		"": "must match", "Open": "must match", "2nd": "must match", "open file": "must match", "a><b": "must match", "文件": "must match",
		"a\n": "must match", strings.Repeat("a", 65): "must match",
		"managed_developer_instructions": "uses itself", "environment_context": "uses itself", "external_file": "uses itself", "additional_context": "uses itself",
		"started_earlier": "uses itself", "script_says": "uses itself",
		"a": "given twice",
	} {
		if err := hostcontext.Check(append(ok, hostcontext.Context{Key: bad})); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", bad, err, want)
		}
	}
}
