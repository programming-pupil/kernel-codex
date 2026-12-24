package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecCodeMode: with the feature on, the model writes a script, and the
// person sees it, a line for each call it makes, and what it shows; one
// that is wrong is said to have failed, and where. Without the feature
// there is no exec. Lesson 70.
func TestExecCodeMode(t *testing.T) {
	const script = `
const names = (await tools.list_dir({path: "."})).split("\n").filter(n => n.endsWith(".json"));
let sum = 0;
for (const name of [...names, "gone.json"]) {
  try { sum += JSON.parse(await tools.read_file({path: name})).total } catch (e) { text("skipped " + name) }
}
text(names.length + " orders, " + sum);`
	s := apitest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "exec", script)), modeltest.Answer("三单，60。"),
		modeltest.Calls(modeltest.CustomCall("call_2", "exec", "text('a');\ntext(b);")), modeltest.Answer("写错了。"), modeltest.Answer("没有。"))
	configHome(t, "model = \"gpt-5.5\"\nopenai_base_url = \""+s.URL()+"\"\n", "")
	t.Setenv("OPENAI_API_KEY", "test-key")
	workDir(t)
	for n := 1; n <= 3; n++ {
		if err := os.WriteFile(fmt.Sprintf("%d.json", n), fmt.Appendf(nil, `{"total":%d}`, n*10), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plain := func(s string) string { return regexp.MustCompile(`in \d+ms`).ReplaceAllString(s, "in T") }

	_, on := execOut(t, "exec", "-enable", "code_mode", "加一加")
	_, wrong := execOut(t, "exec", "-enable", "code_mode", "再来")
	_, off := execOut(t, "exec", "你有 exec 吗")
	for _, want := range []string{", exec\n", `
script
exec
const names = (await tools.list_dir({path: "."})).split("\n").filter(n => n.endsWith(".json"));
let sum = 0;
for (const name of [...names, "gone.json"]) {
`, `
text(names.length + " orders, " + sum);
  list_dir {"path":"."}
  read_file {"path":"1.json"}
  read_file {"path":"2.json"}
  read_file {"path":"3.json"}
  read_file {"path":"gone.json"}
  read_file failed in T:
  error: openat gone.json: no such file or directory
exec
 succeeded in T:
skipped gone.json
3 orders, 60
`} {
		if !strings.Contains(plain(on), want) {
			t.Errorf("exec does not say %q:\n%s", want, on)
		}
	}
	if want := "\ntext(b);\n failed in T:\na\nScript error:\nReferenceError: b is not defined\n    at line 2, column 6\n"; !strings.Contains(plain(wrong), want) {
		t.Errorf("exec does not say %q:\n%s", want, wrong)
	}
	if strings.Contains(off, ", exec\n") {
		t.Errorf("without the feature:\n%s", off)
	}
}

// TestPrintMade: a call of a script's that took a while says so, one that
// was stopped too, and a picture where it is.
func TestPrintMade(t *testing.T) {
	var b strings.Builder
	p := &execPrinter{w: &b}
	yes := true
	start := func(id, name, args string) engine.ToolStarted {
		return engine.ToolStarted{Call: modeltest.Call(id, name, args), Parent: "call_1"}
	}
	for i, ev := range []engine.ToolStarted{start("call_1-1", "exec_command", `{"cmd":"make"}`), start("call_1-2", "fetch", `{"url":"`+strings.Repeat("x", 200)+`"}`),
		start("call_1-3", "update_plan", `{}`), start("call_1-4", "imagegen", `{"prompt":"a mug"}`)} {
		p.print(ev)
		p.started[ev.Call.CallID] = time.Now().Add(-time.Duration(i+1) * time.Minute)
		if i == 3 {
			p.drawn = map[string]string{ev.Call.CallID: "saved to\n" + filepath.Join("pictures", "a.png")}
		}
		p.print(engine.ToolDone{Call: ev.Call, Parent: ev.Parent, Output: "ok", Success: &yes, Aborted: i == 1})
	}
	got := regexp.MustCompile(`(\d+)\.\ds`).ReplaceAllString(b.String(), "${1}s")
	if want := "  exec_command {\"cmd\":\"make\"}\n  exec_command succeeded in 60s\n" +
		"  fetch {\"url\":\"" + strings.Repeat("x", 100-len(`fetch {"url":"`)) + "…\n" +
		"  fetch aborted after 120s\n" +
		"  imagegen {\"prompt\":\"a mug\"}\n  saved to\n  " + filepath.Join("pictures", "a.png") + "\n"; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestExecToolModes: which tools the model gets with the features set one
// way and another: with neither, all of them by themselves; with code_mode,
// as the catalog says of the model; with code_mode_only set, as it says.
// kcodex debug tools has the same. Lesson 71.
func TestExecToolModes(t *testing.T) {
	configHome(t, "", "")
	const beside, alone, without = "read_file and exec", "exec alone", "read_file and no exec"
	for _, tc := range []struct {
		args []string
		want map[string]string // by model
	}{
		{nil, map[string]string{"gpt-5.5": without, "gpt-6-luna": without}},
		{[]string{"-enable", "code_mode"}, map[string]string{"gpt-5.5": beside, "gpt-6-luna": alone, "unheard-of": beside}},
		{[]string{"-enable", "code_mode_only"}, map[string]string{"gpt-5.5": alone, "gpt-6-luna": alone, "unheard-of": alone}},
		{[]string{"-enable", "code_mode", "-disable", "code_mode_only"}, map[string]string{"gpt-5.5": beside, "gpt-6-luna": beside}},
		{[]string{"-disable", "code_mode", "-enable", "code_mode_only"}, map[string]string{"gpt-6-luna": without}},
	} {
		for model, want := range tc.want {
			var out, errs strings.Builder
			if code := runDebug(append(append([]string{"tools", "-json"}, tc.args...), model), &out, &errs); code != 0 {
				t.Fatalf("%q: %s", tc.args, errs.String())
			}
			var ts []struct{ Name, Description string }
			if err := json.Unmarshal([]byte(out.String()), &ts); err != nil {
				t.Fatal(err)
			}
			ts = slices.DeleteFunc(ts, func(t struct{ Name, Description string }) bool { return t.Name == "wait" }) // it comes with exec, since lesson 72
			got := without
			switch last := ts[len(ts)-1].Name; {
			case last == "exec" && len(ts) == 1:
				got = alone
			case last == "exec" && ts[0].Name == "read_file":
				got = beside
			}
			if got != want {
				t.Errorf("%q, %s: %s; want %s", tc.args, model, got, want)
			}
			if got == alone && !strings.Contains(ts[0].Description, "\ntools.read_file(args: { ") {
				t.Errorf("%s: exec does not tell of read_file:\n%s", model, ts[0].Description)
			}
		}
	}
}
