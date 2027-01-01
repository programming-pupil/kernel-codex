package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 82: the keys that put something into the prompt.

// TestExecAddedInstructions: developer_instructions adds to the system prompt,
// instructions takes its place, and the file goes before instructions.
func TestExecAddedInstructions(t *testing.T) {
	home := configHome(t, "", "")
	workDir(t)
	if err := os.WriteFile(filepath.Join(home, "mine.md"), []byte("你是收银台。"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ toml, first, added string }{
		{"", "你是 kcodex，", ""},
		{`developer_instructions = "注释用英文写。"`, "你是 kcodex，", "注释用英文写。"},
		{`instructions = " 你是店员。\n"`, "你是店员。", ""},
		{`instructions = " \n"`, "你是 kcodex，", ""},
		{"instructions = \"你是店员。\"\nmodel_instructions_file = \"mine.md\"\ndeveloper_instructions = \"只收现金。\"", "你是收银台。", "只收现金。"},
	} {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(tt.toml+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		execRun(t, "你好")
		shown, _, _ := promptInput(t, "你好")
		for who, items := range map[string][]string{"exec": nil, "debug prompt-input": nil} {
			in := shown
			if who == "exec" {
				in = m.Prompts()[0].Input
			}
			for body := range fragment.Said(in, fragment.DeveloperInstructions) {
				items = append(items, strings.TrimSpace(body))
			}
			if told := toldFirst(t, in); !strings.HasPrefix(told, tt.first) {
				t.Errorf("%s: %s starts with %q", tt.toml, who, told)
			}
			if got := strings.Join(items, "|"); got != tt.added {
				t.Errorf("%s: %s adds %q, want %q", tt.toml, who, got, tt.added)
			}
		}
	}
}

// TestInstructionsKeyLater: like the file, the text takes the place of what the
// session started with, and is told right before what the user adds to it.
func TestInstructionsKeyLater(t *testing.T) {
	configHome(t, "include_permissions_instructions = false\n", "")
	workDir(t)
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	useModel(t, m)
	id, _ := execRun(t, "-c", `developer_instructions="甲"`, "一")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "resume", "-c", `instructions="你是店员。"`, "-c", `developer_instructions="乙"`, id, "二"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	if in := m.Prompts()[1].Input; len(in) < 3 || !strings.HasSuffix(in[len(in)-3].Content[0].Text, "\n\n你是店员。\n</model_instructions>") {
		t.Errorf("before what is added, and what the user says, the model is told %+v", in[max(0, len(in)-3)])
	}
	var got []string
	for body := range fragment.Said(m.Prompts()[1].Input, fragment.DeveloperInstructions) {
		got = append(got, strings.TrimSpace(body))
	}
	if len(got) != 2 || got[0] != "甲" || !strings.HasSuffix(got[1], "\n\n乙") {
		t.Errorf("told %q", got)
	}
	items, _, _ := promptInput(t, "-c", `instructions="你是店员。"`, "你好")
	if toldFirst(t, items) != "你是店员。" {
		t.Error("prompt-input does not have the key's")
	}
}

// TestExecManagedInstructions: what the administrator adds is told by exec,
// and shown by debug prompt-input, whatever the user's config says of their
// own; the user's config cannot set it. Too long, and exec does not start; the
// error names the file.
func TestExecManagedInstructions(t *testing.T) {
	configHome(t, "additional_developer_instructions = \"随便改\"\ndeveloper_instructions = \"可以改数据库。\"\n", "")
	req := requirements(t, "additional_developer_instructions = \"\"\"\n不改生产库。\n\"\"\"\n")
	workDir(t)
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	execRun(t, "你好")
	shown, _, warned := promptInput(t, "你好")
	for who, in := range map[string][]codexapi.Item{"exec": m.Prompts()[0].Input, "debug prompt-input": shown} {
		last := in[len(in)-2]
		body, ok := fragment.Body(fragment.ManagedInstructions, last.Content[0].Text)
		if last.Role != "developer" || !ok || body != "\n不改生产库。\n" {
			t.Errorf("%s: before the user speaks: %+v", who, last)
		}
	}
	if !strings.Contains(warned, "additional_developer_instructions") {
		t.Errorf("no warning of a key that does nothing in config.toml: %q", warned)
	}

	requirements(t, "additional_developer_instructions = \""+strings.Repeat("好", 14_000)+"\"\n")
	want := "requirements: additional_developer_instructions (system " + req + ") exceeds the model-context limit of 10000 estimated tokens ("
	for _, args := range [][]string{{"exec", "你好"}, {"debug", "prompt-input", "你好"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%q: exit code %d, stderr %.300s, want 1, %s", args, code, stderr.String(), want)
		}
	}
}

// TestPromptInputWhose: -blocks says of each block whose it is: which key, in
// which file; what a program brought, under its key.
func TestPromptInputWhose(t *testing.T) {
	home, _ := rulesHere(t, "include_permissions_instructions = false\ninstructions = \"你是店员。\"\ndeveloper_instructions = \"注释用英文写。\"\n")
	req := requirements(t, "additional_developer_instructions = \"不改生产库。\"\n")
	shown := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "prompt-input", "-blocks"}, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
		}
		return stdout.String()
	}
	out := shown("-context", "open_file=a.go", "-trusted", "style=写短句。", "-c", "developer_instructions=\"注释用中文写。\"", "你好")
	q := regexp.QuoteMeta
	const size = ` +[\d,]+ bytes(?: +~[\d,]+ tokens)?\n`
	want := regexp.MustCompile(`(?s)\n00  developer  kcodex: instructions` + size + `.*?    \| instructions, user ` + q(filepath.Join(home, "config.toml")) + `\n` +
		`\n01  developer  kcodex: the tools` + size + `.*?` +
		`\n02  developer  kcodex: developer_instructions` + size + `.*?    \| developer_instructions, flags\n` +
		`\n03  user       kcodex: agents_md` + size + `.*?` +
		`\n04  user       kcodex: environment_context` + size + `.*?` +
		`\n05  developer  kcodex: managed_developer_instructions` + size + `.*?    \| additional_developer_instructions, system ` + q(req) + `\n` +
		`\n06  tool       the program: open_file` + size + `    \| function_call_output agent\.open_file, no call: a\.go\n` +
		`\n07  developer  the program: style` + size + `    \| developer: <style>写短句。</style>\n` +
		`\n08  user       you` + size)
	if !want.MatchString(out) {
		t.Errorf("it prints\n%s", out)
	}
	if out := shown("-context", "open_file=a.go", "-disable", "untrusted_as_tool_output", "你好"); !strings.Contains(out, "\n06  user       the program: open_file ") {
		t.Errorf("the feature off, it prints\n%s", out)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "prompt-input", "-context", "open_file"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "want key=text") {
		t.Errorf("no text: exit code %d, stderr %s", code, stderr.String())
	}
}

// TestDebugCompareAdded: a trial has nothing in it of what this user adds, and
// what the administrator does.
func TestDebugCompareAdded(t *testing.T) {
	configHome(t, "developer_instructions = \"注释用英文写。\"\n", "")
	requirements(t, "additional_developer_instructions = \"不改生产库。\"\n")
	workDir(t)
	if err := os.WriteFile("hi.toml", []byte(compareTOML), 0o666); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "compare", "-requests", "hi.toml"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	b, err := os.ReadFile("hi.replies/hi-b.request.json")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("注释用英文写。")) || !bytes.Contains(b, []byte("不改生产库。")) {
		t.Errorf("the request is\n%s", b)
	}
}
