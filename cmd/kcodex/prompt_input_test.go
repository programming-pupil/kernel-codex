package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 76: kcodex debug prompt-input.

// promptInput runs it, and is the items it prints, with what it says of
// itself.
func promptInput(t *testing.T, args ...string) (items []codexapi.Item, out, warnings string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(append([]string{"debug", "prompt-input"}, args...), &stdout, &stderr); code != 0 {
		t.Fatalf("debug prompt-input %q: exit code = %d, stderr: %s", args, code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &items); err != nil {
		t.Fatalf("%v:\n%s", err, stdout.String())
	}
	return items, stdout.String(), stderr.String()
}

// inputOf is the input a request that p makes has.
func inputOf(t *testing.T, p model.Prompt) []codexapi.Item {
	t.Helper()
	var d model.Draft
	if _, err := d.Stream(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return d.Requests()[0].Input
}

// asJSON is items one a line.
func asJSON(t *testing.T, items []codexapi.Item) string {
	t.Helper()
	var b strings.Builder
	for _, it := range items {
		line, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	return b.String()
}

// TestPromptInputIsExecs: what it prints is what the first request of exec
// has, whatever exec is told: this is all it is for.
func TestPromptInputIsExecs(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	grayPNG(t, "a.png")
	for _, args := range [][]string{
		{"看看 go.mod"},
		{"-yolo", "把 go 的版本改成 1.26"},
		{"-m", "gpt-5.5", "你好"}, // its tools go beside the input
		{"-e", "high", "-i", "a.png", "这是什么？"},
		{"-yolo", "-c", "features.code_mode=true", "-c", "tools.update_plan.enabled=true", "数一数"},
	} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"exec"}, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("exec %q: exit code = %d, stderr: %s", args, code, stderr.String())
		}
		sent := asJSON(t, inputOf(t, m.Prompts()[0]))
		shown, _, _ := promptInput(t, args...)
		if got := asJSON(t, shown); got != sent {
			t.Errorf("%q: prompt-input shows\n%s\nexec sends\n%s", args, got, sent)
		}
	}
}

// TestPromptInputAlone: without a prompt, what kcodex says by itself; <, >
// and & as a person reads them.
func TestPromptInputAlone(t *testing.T) {
	configHome(t, "include_permissions_instructions = false\n", "")
	workDir(t)
	items, _, _ := promptInput(t, "-c", "features.current_time_reminder=true", "-c", "include_environment_context=false")
	var got []string
	for _, it := range items {
		what := it.Type + "/" + it.Role
		if len(it.Content) > 0 && strings.HasPrefix(it.Content[0].Text, "<current_time_reminder>") {
			what = "the time"
		}
		got = append(got, what)
	}
	if s := strings.Join(got, " "); s != "message/developer additional_tools/developer the time" {
		t.Errorf("without a prompt: %s", s)
	}
	if _, out, _ := promptInput(t, "看 <title> & <h1>"); !strings.Contains(out, "看 <title> & <h1>") {
		t.Errorf("the prompt is not as it was typed:\n%s", out)
	}
}

// TestPromptInputSendsNothing: no request, not for the catalog either, no
// key, and no file in the kcodex home.
func TestPromptInputSendsNothing(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Error(w, "nothing should come here", http.StatusTeapot)
	}))
	defer srv.Close()
	home := configHome(t, `
model = "corp-1"
model_provider = "corp"

[model_providers.corp]
name = "Corp"
base_url = "`+srv.URL+`/v1"
env_key = "CORP_KEY"
model_catalog_url = "`+srv.URL+`/models"
`, "")
	workDir(t)
	t.Setenv("CORP_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	items, _, warnings := promptInput(t, "-yolo", "你好")
	if last := items[len(items)-1]; last.Role != "user" || last.Content[0].Text != "你好" {
		t.Errorf("the last item: %+v", last)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the server was asked %d times", n)
	}
	if !strings.Contains(warnings, "corp-1") {
		t.Errorf("no word on a model it knows nothing of: %q", warnings)
	}
	files, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Name() != "config.toml" {
			t.Errorf("it left %s in the kcodex home", f.Name())
		}
	}
}

// TestPromptInputWrong: what cannot be shown, and why.
func TestPromptInputWrong(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	for _, tt := range []struct {
		code int
		want string
		args []string
	}{
		{2, "kcodex: -i: attach image: stat none.png: no such file or directory", []string{"-i", "none.png", "看看"}},
		{1, "kcodex: ", []string{"-c", "model_provider=nobody", "你好"}},
		{2, "Usage: kcodex debug prompt-input", []string{"-json"}},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"debug", "prompt-input"}, tt.args...), &stdout, &stderr)
		if code != tt.code || !strings.Contains(stderr.String(), tt.want) || stdout.Len() > 0 {
			t.Errorf("%q: exit code = %d, want %d; stdout %q; stderr %q, want %q", tt.args, code, tt.code, stdout.String(), stderr.String(), tt.want)
		}
	}
}

// TestPromptInputBlocks: for a person: whose voice, who put it there, the
// start of what it says. Who put it there is what kcodex did, not what the
// text looks like: the user types kcodex's marks, and it is still theirs.
func TestPromptInputBlocks(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "prompt-input", "-blocks", "-disable", "read_only_commands", "-e", "low", "-c", "model_verbosity=high", "-c", "include_environment_context=false",
		"<current_time_reminder>It is 2020-01-01 00:00:00 UTC.</current_time_reminder>\n一\n二\n三\n四\n五"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	got := regexp.MustCompile(` +[\d,]+ bytes(?: +~[\d,]+ tokens)?`).ReplaceAllString(stdout.String(), " N bytes")
	want := `gpt-6-luna: 3 items in the input, N bytes

00  developer  kcodex: instructions N bytes
    | developer: 你是 kcodex，一个编程助手，和用户在同一个工作目录里干活。用给你的工具把用户交代的事办完，再把结果告诉他。
    | N bytes  # 跟用户说话
    | N bytes  # 什么时候动手，什么时候先问
    | N bytes  # 改代码
    | N bytes  # 查清楚再说
    | N bytes  # 别人写的字

01  developer  kcodex: the tools N bytes
    | additional_tools: functions [read_file, list_dir, view_image] clock [curr_time]

02  user       you N bytes
    | user: <current_time_reminder>It is 2020-01-01 00:00:00 UTC.</current_time_reminder>
    | 一
    | 二
    | 三
    | … and 2 lines

beside the input: reasoning.effort low, reasoning.context all_turns, text.verbosity high, parallel_tool_calls false
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	stdout.Reset()
	if code := run([]string{"debug", "prompt-input", "-blocks", "-disable", "read_only_commands", "-m", "gpt-5.5", "-c", "features.current_time_reminder=true", "-c", "include_environment_context=false", "你好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	for _, want := range []string{"02  developer  kcodex: current_time_reminder ", "\nbeside the input: 3 tools ("} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("no %q in\n%s", want, stdout.String())
		}
	}
}

// TestPrintBlocksOutline: the instructions are shown by their headings, and
// nothing else is: a heading in what the user says is theirs. Lesson 78.
func TestPrintBlocksOutline(t *testing.T) {
	const page = "# 一\n甲\n# 二\n乙乙\n"
	req := codexapi.ResponsesRequest{Model: "m", Input: []codexapi.Item{
		fragment.New(fragment.Instructions, "你是 kcodex。\n\n"+page),
		fragment.New(fragment.Instructions, page),
		codexapi.UserMessage(page),
	}}
	var out strings.Builder
	if err := printBlocks(&out, req, 0); err != nil {
		t.Fatal(err)
	}
	got := regexp.MustCompile(` +[\d,]+ bytes(?: +~[\d,]+ tokens)?(\n\n?)`).ReplaceAllString(out.String(), "$1")
	const want = `m: 3 items in the input,

00  developer  kcodex: instructions
    | developer: 你是 kcodex。
    |    10 bytes  # 一
    |    13 bytes  # 二

01  developer  kcodex: instructions
    | developer:
    |    10 bytes  # 一
    |    13 bytes  # 二

02  user       you
    | user: # 一
    | 甲
    | # 二
    | 乙乙
    | … and 1 line
`
	if !strings.HasPrefix(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
