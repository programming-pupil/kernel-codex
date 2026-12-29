package trial

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
)

// inDir writes files to a directory of their own, and returns the path of
// the first of them.
func inDir(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < len(files); i += 2 {
		if err := os.WriteFile(filepath.Join(dir, files[i]), []byte(files[i+1]), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, files[0])
}

const versions = `
runs = 2
[a]
[b]
name = "shorter"
find = "多"
put = "少"
`

const oneTask = `
[[task]]
name = "one"
say = "在吗"
good = { says = "在" }
`

// TestReadMistakes: a trial with a mistake in it is not run: each says
// where it is.
func TestReadMistakes(t *testing.T) {
	for _, tt := range []struct{ toml, want string }{
		{versions + oneTask, ""},
		{versions + oneTask + "guards = true", "no such key: task.guards"},
		{versions, "no task to see a gain in"},
		{versions + oneTask + "guard = true", "no task to see a gain in"},
		{versions + oneTask + oneTask, "two tasks are named one"},
		{strings.Replace(versions, "runs = 2", "", 1) + oneTask, "task 1 (one): runs"},
		{versions + strings.Replace(oneTask, `"one"`, `"../one"`, 1), "task 1 (../one): a name is letters"},
		{versions + strings.Replace(oneTask, `say = "在吗"`, "", 1), "one of say and history"},
		{versions + oneTask + `history = "h.json"`, "one of say and history"},
		{versions + strings.Replace(oneTask, `says = "在"`, "", 1), "good: what is a good reply?"},
		{versions + strings.Replace(oneTask, `says = "在"`, `says = "("`, 1), "good: error parsing regexp"},
		{versions + oneTask + `bad = { calls = "[" }`, "bad: error parsing regexp"},
		{versions + oneTask + `known = [{ is = "fine", says = "在" }]`, `known 1: is: "fine" is none of`},
		{versions + oneTask + `known = [{ is = "good", says = "在" }, { is = "bad", says = "不在" }]`, "the judge says good of known reply 2, which is bad: 不在"},
		{versions + oneTask + `known = [{ is = "good", reply = "cut.json" }]`, `cut.json is not a whole reply: status "incomplete"`},
		{versions + oneTask + `known = [{ is = "good", reply = "none.json" }]`, "none.json: no such file"},
		{strings.Replace(versions, `find = "多"`, "", 1) + oneTask, "b: put needs a find"},
		{"[environment]\nday = \"x\"\n" + strings.Replace(versions, "runs = 2", "", 1) + oneTask, "no such key: environment.day"},
		{strings.Replace(versions, "[b]", "[b]\ninstructions = \"p.md\"", 1) + oneTask, "b: instructions are all of it"},
	} {
		path := inDir(t, "t.toml", tt.toml, "cut.json", `{"status": "incomplete", "output": []}`)
		_, err := Read(path)
		if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s\n%v, want %q", tt.toml, err, tt.want)
		}
	}
}

// base is what kcodex says before anyone says anything: its instructions,
// another message, a tool.
func base() model.Prompt {
	return model.Prompt{
		Model: "m",
		Input: []codexapi.Item{fragment.New(fragment.Instructions, "话要多。\n别多嘴。"), codexapi.UserMessage("旧的")},
		Tools: []codexapi.Tool{{Type: "function", Name: "f", Description: "找文件。"}},
	}
}

// TestApply: the words of one place are changed, in the instructions or in
// a tool's description, and base is left as it was for the other version.
func TestApply(t *testing.T) {
	all := "全换了。"
	for _, tt := range []struct {
		v            Version
		told, tool   string
		errHas       string
		otherMessage string
	}{
		{Version{}, "话要多。\n别多嘴。", "找文件。", "", "旧的"},
		{Version{Find: "话要多", Put: "话要少"}, "话要少。\n别多嘴。", "找文件。", "", "旧的"},
		{Version{Find: "话要多。\n"}, "别多嘴。", "找文件。", "", "旧的"},
		{Version{Find: "找文件", Put: "找字"}, "话要多。\n别多嘴。", "找字。", "", "旧的"},
		{Version{Instructions: &all}, all, "找文件。", "", "旧的"},
		{Version{Find: "多"}, "", "", `says "多" 2 times`, ""},
		{Version{Find: "没这句"}, "", "", `does not say "没这句"`, ""},
	} {
		p := base()
		got, err := tt.v.apply(p)
		if tt.errHas != "" {
			if err == nil || !strings.Contains(err.Error(), tt.errHas) {
				t.Errorf("%+v: %v", tt.v, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%+v: %v", tt.v, err)
			continue
		}
		if got.Input[0].Content[0].Text != tt.told || got.Tools[0].Description != tt.tool || got.Input[1].Content[0].Text != tt.otherMessage {
			t.Errorf("%+v: %+v %+v", tt.v, got.Input, got.Tools)
		}
		if !same(p, base()) {
			t.Errorf("%+v: base is changed: %+v", tt.v, p)
		}
	}
}

// TestOrder: the versions take turns, and going first takes turns; a task
// with fewer runs drops out.
func TestOrder(t *testing.T) {
	tr, err := Read(inDir(t, "t.toml", versions+oneTask+`
[[task]]
name = "two"
say = "二"
runs = 1
guard = true
good = { says = "." }
`))
	if err != nil {
		t.Fatal(err)
	}
	p := base()
	p.Input[0].Content[0].Text = "话要多。"
	reqs, err := tr.Requests(p)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range reqs {
		got = append(got, tr.name(r))
		in := r.Prompt.Input
		if said, asked := in[0].Content[0].Text, in[2].Content[0].Text; said != map[string]string{"a": "话要多。", "b": "话要少。"}[r.Version] || asked != map[int]string{0: "在吗", 1: "二"}[r.Task] {
			t.Errorf("%s: %q, %q", tr.name(r), said, asked)
		}
	}
	if s, want := strings.Join(got, " "), "one-a-01 one-b-01 two-b-01 two-a-01 one-b-02 one-a-02"; s != want {
		t.Errorf("sent %s, want %s", s, want)
	}
	tr.B = Version{Name: "b"}
	if _, err := tr.Requests(p); err == nil || !strings.Contains(err.Error(), "say the same") {
		t.Errorf("two versions that say the same: %v", err)
	}
}

// TestAgentsMD: the rules of the file are what kcodex says, too: b may be
// without one of them. Lesson 81.
func TestAgentsMD(t *testing.T) {
	const rule = "- 提交说明末尾写工单号。\n"
	tr := &Trial{AgentsMD: "- 用中文回答。\n" + rule, B: Version{Find: strings.TrimSpace(rule)}, Tasks: []Task{{Name: "x", Runs: 1}}}
	reqs, err := tr.Requests(model.Prompt{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reqs {
		text := r.Prompt.Input[0].Content[0].Text
		if !strings.HasPrefix(text, "# AGENTS.md instructions\n\n<INSTRUCTIONS>\n- 用中文回答。\n") || strings.Contains(text, rule[:len(rule)-1]) != (r.Version == "a") {
			t.Errorf("%s: %q", r.Version, text)
		}
	}
}
