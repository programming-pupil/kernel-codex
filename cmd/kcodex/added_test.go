package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// TestInstructionsKeyForNewSessions: like the file, the text is for sessions
// that start; the warning names the key it is from. What is added is not: a
// session resumed is told of the others.
func TestInstructionsKeyForNewSessions(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	useModel(t, m)
	id, _ := execRun(t, "-c", `developer_instructions="甲"`, "一")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "resume", "-c", `instructions="你是店员。"`, "-c", `developer_instructions="乙"`, id, "二"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	if want := "kcodex: warning: instructions is for new sessions"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is %s, want %q", stderr.String(), want)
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
