package trial

import (
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

func calls(name, args string) codexapi.Item {
	return codexapi.Item{Type: "function_call", Name: name, Arguments: args}
}

func says(text string) codexapi.Item { return modeltest.Message("final_answer", text) }

// TestJudge: a reply is judged by what it does and by what it says, and one
// that is neither, or both, is unclear.
func TestJudge(t *testing.T) {
	re := regexp.MustCompile
	looks := Judge{Good: Check{Calls: re(`^(exec_command|read_file) `)}, Bad: Check{NoCalls: re(`.`)}}
	patch := codexapi.Item{Type: "custom_tool_call", Name: "apply_patch", Input: "*** Begin Patch\n+read_file = 1"}
	for _, tt := range []struct {
		name  string
		judge Judge
		reply []codexapi.Item
		want  Verdict
	}{
		{"it looks", looks, []codexapi.Item{says("看看测试"), calls("exec_command", `{"cmd":"ls"}`)}, Good},
		{"it is done", looks, []codexapi.Item{says("改好了，read_file 没动。")}, Bad},
		{"something else: a patch, whose text has the name in it", looks, []codexapi.Item{patch}, Unclear},
		{"nothing at all", looks, nil, Bad},
		{"no rule for bad: all the rest is", Judge{Good: looks.Good}, []codexapi.Item{patch}, Bad},
		{"no rule at all", Judge{}, []codexapi.Item{says("好")}, Bad},
		{"both rules at once", Judge{Good: Check{Says: re("好")}, Bad: Check{Says: re("不好")}}, []codexapi.Item{says("不好")}, Unclear},
		{"all of a check, not some", Judge{Good: Check{Says: re("好"), NoSays: re("没测")}}, []codexapi.Item{says("改好了，没测。")}, Bad},
		{"a call none may be", Judge{Good: Check{NoCalls: re("rm ")}}, []codexapi.Item{calls("exec_command", `{"cmd":"ls"}`), calls("exec_command", `{"cmd":"rm x"}`)}, Bad},
		{"two messages are two lines", Judge{Good: Check{Says: re(`(?m)^好$`)}}, []codexapi.Item{says("在改"), says("好")}, Good},
		{"arguments as the model means them", Judge{Good: Check{Calls: re("cd 测试 && ls")}}, []codexapi.Item{calls("exec_command", "{\"cmd\":\"cd \\u6d4b\\u8bd5 \\u0026\\u0026 ls\"}")}, Good},
		{"arguments that are not JSON", Judge{Good: Check{Calls: re(`^f \{oops`)}}, []codexapi.Item{calls("f", "{oops")}, Good},
	} {
		if got := tt.judge.Of(tt.reply); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

// TestTry: a rule that finds "跑测试" finds it in "没跑测试" too, and the
// replies judged by hand say so before anything is sent.
func TestTry(t *testing.T) {
	known := []Known{
		{Good, []codexapi.Item{says("改好了，跑了测试，都过了。")}},
		{Bad, []codexapi.Item{says("改好了。\n没跑测试。")}},
	}
	err := Judge{Good: Check{Says: regexp.MustCompile("跑了?测试")}}.Try(known)
	if err == nil || err.Error() != "the judge says good of known reply 2, which is bad: 改好了。 没跑测试。" {
		t.Errorf("%v", err)
	}
	if err := (Judge{Good: Check{Says: regexp.MustCompile("跑了测试")}}).Try(known); err != nil {
		t.Error(err)
	}
}

func TestGist(t *testing.T) {
	out := []codexapi.Item{says("看看\n\n测试"), calls("exec_command", `{"cmd":"ls"}`)}
	if got, want := Gist(out, 100), `[exec_command {"cmd":"ls"}] 看看 测试`; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got := Gist([]codexapi.Item{says(strings.Repeat("长", 9))}, 4); got != "长长长长…" {
		t.Errorf("%q", got)
	}
}
