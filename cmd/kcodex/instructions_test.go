package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 78: the instructions of kcodex exec.

// toldFirst is the text of the first developer message of input: the
// instructions.
func toldFirst(t *testing.T, input []codexapi.Item) string {
	t.Helper()
	for _, it := range input {
		if it.Type == "message" && it.Role == "developer" {
			return it.Content[0].Text
		}
	}
	t.Fatalf("no instructions in %+v", input)
	return ""
}

// TestExecInstructions: exec starts a session with kcodex's own
// instructions, and kcodex debug prompt-input shows the same: what the
// tools of the run can do is said, and what they cannot is not.
func TestExecInstructions(t *testing.T) {
	configHome(t, "", "")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	execRun(t, "你好")
	told := toldFirst(t, m.Prompts()[0].Input)
	items, _, _ := promptInput(t, "你好")
	if shown := toldFirst(t, items); shown != told {
		t.Errorf("exec says\n%s\nprompt-input shows\n%s", told, shown)
	}
	const none, looks = "你跑不了命令", "你只跑得了看东西的命令"
	if !strings.HasPrefix(told, "你是 kcodex") || !strings.Contains(told, looks) || strings.Contains(told, none) || !strings.Contains(told, "`rg`") {
		t.Errorf("where only what looks runs, exec says\n%s", told)
	}
	items, _, _ = promptInput(t, "-disable", "read_only_commands", "你好")
	if told := toldFirst(t, items); !strings.Contains(told, none) || strings.Contains(told, looks) || strings.Contains(told, "`rg`") {
		t.Errorf("without a tool that runs commands, exec says\n%s", told)
	}
	items, _, _ = promptInput(t, "-yolo", "你好")
	if told := toldFirst(t, items); strings.Contains(told, none) || strings.Contains(told, looks) || !strings.Contains(told, "`rg`") {
		t.Errorf("with one, exec says\n%s", told)
	}
}

// TestInstructionsNameNoTool: kcodex's instructions call no tool by its
// name. How each is used is in its description, which is there when the tool
// is; a name in the instructions would be there without it.
func TestInstructionsNameNoTool(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	items, _, _ := promptInput(t, "-yolo", "-c", "tools.update_plan.enabled=true", "-c", "web_search=live", "你好")
	told, named := toldFirst(t, items), 0
	var look func(ts []codexapi.Tool)
	look = func(ts []codexapi.Tool) {
		for _, tool := range ts {
			look(tool.Tools)
			if named++; strings.Contains(told, tool.Name) && tool.Name != "" {
				t.Errorf("the instructions speak of %s", tool.Name)
			}
		}
	}
	for _, it := range items {
		if it.Type != "additional_tools" {
			continue
		}
		var ts []codexapi.Tool
		if err := json.Unmarshal(it.Tools, &ts); err != nil {
			t.Fatal(err)
		}
		look(ts)
	}
	if named < 10 {
		t.Errorf("only %d tools were looked for", named)
	}
}

// TestCatalogOfOnesOwn: what debug models -json prints can be edited and
// named by model_catalog_json: the model then has the prompt written there.
// Without one the file is not read, and exec does not start.
func TestCatalogOfOnesOwn(t *testing.T) {
	home := configHome(t, "", "")
	workDir(t)
	catalog := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "models", "-json"}, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("exit code %d: %s", code, stderr.String())
		}
		return stdout.String()
	}
	const mark = "你是 kcodex，"
	file := catalog("-bundled")
	if n := strings.Count(file, mark); n != 14 {
		t.Fatalf("%d of the 14 entries have kcodex's prompt", n)
	}
	path := filepath.Join(home, "models.json")
	flag := "model_catalog_json=" + path
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(file, mark, "你是小卡，")), 0o600); err != nil {
		t.Fatal(err)
	}
	items, _, _ := promptInput(t, "-c", flag, "你好")
	if told := toldFirst(t, items); !strings.HasPrefix(told, "你是小卡，") {
		t.Errorf("the model is told\n%s", told)
	}
	if one := catalog("-c", flag, "gpt-6-luna"); !strings.Contains(one, "你是小卡，") {
		t.Errorf("the entry is\n%s", one)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(file, `"instructions_template"`, `"instructions"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	useModel(t, modeltest.New(t))
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-c", flag, "你好"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "is missing both `base_instructions`") {
		t.Errorf("exit code %d, stderr: %s", code, stderr.String())
	}
}

// TestModelInstructionsFile: the text of the file is all the model is told,
// whatever the catalog has for it; a path in a config file is from that
// file's folder. A file that is not there, or is empty, stops exec before it
// asks anything.
func TestModelInstructionsFile(t *testing.T) {
	home := configHome(t, `model_instructions_file = "mine.md"`+"\n", "")
	workDir(t)
	file := filepath.Join(home, "mine.md")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("\n你是收银台。\n\n只收现金。\n")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	execRun(t, "你好")
	const want = "你是收银台。\n\n只收现金。"
	if told := toldFirst(t, m.Prompts()[0].Input); told != want {
		t.Errorf("the model is told %q, want %q", told, want)
	}
	items, _, _ := promptInput(t, "你好")
	if told := toldFirst(t, items); told != want {
		t.Errorf("prompt-input shows %q, want %q", told, want)
	}
	wrong := func(want string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		for _, args := range [][]string{{"exec", "你好"}, {"debug", "prompt-input", "你好"}} {
			stderr.Reset()
			if code := run(args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), want) {
				t.Errorf("%q: exit code %d, stderr %q, want 1, %q", args, code, stderr.String(), want)
			}
		}
	}
	write(" \n")
	wrong("kcodex: model instructions file is empty: ")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	wrong("kcodex: failed to read model instructions file ")
}

// TestInstructionsFileLater: a session resumed, or forked, with a file it did
// not start with is told what the file says, once, and that it takes the place
// of what it started with; without the file, it goes by that again. Its
// requests start as they did.
func TestInstructionsFileLater(t *testing.T) {
	home := configHome(t, "", "")
	workDir(t)
	file := filepath.Join(home, "mine.md")
	if err := os.WriteFile(file, []byte("你是收银台。"), 0o600); err != nil {
		t.Fatal(err)
	}
	flag := "model_instructions_file=" + file
	m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
	useModel(t, m)
	exec := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"exec"}, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("exec %q: exit code %d, stderr: %s", args, code, stderr.String())
		}
		return sessionID.FindStringSubmatch(stderr.String())[1]
	}
	check := func(when, first string, later ...string) {
		t.Helper()
		in := m.Prompts()[len(m.Prompts())-1].Input
		if told := toldFirst(t, in); !strings.HasPrefix(told, first) {
			t.Errorf("%s: the request starts with %q, want %q", when, told, first)
		}
		var got []string
		for body := range fragment.Said(in, fragment.ModelInstructions) {
			_, text, _ := strings.Cut(strings.TrimSpace(body), "replace the previous base instructions:\n\n")
			text, _, _ = strings.Cut(text, "，一个")
			got = append(got, text)
		}
		if !slices.Equal(got, later) {
			t.Errorf("%s: later the model is told %q, want %q", when, got, later)
		}
	}
	id := exec("一")
	check("started without", "你是 kcodex")
	exec("resume", "-c", flag, id, "二")
	check("resumed with the file", "你是 kcodex", "你是收银台。")
	exec("fork", "-c", flag, id, "三")
	check("forked with it", "你是 kcodex", "你是收银台。")
	exec("resume", id, "四")
	check("resumed without it", "你是 kcodex", "你是收银台。", "你是 kcodex")
	id = exec("-c", flag, "五")
	check("started with it", "你是收银台。")
	exec("resume", "-c", flag, id, "六")
	check("resumed with it", "你是收银台。")
	exec("resume", "-m", "gpt-6-sol", id, "七")
	check("resumed without it, on another model", "你是收银台。")
	exec("fork", "-ephemeral", "-c", flag, id, "八")
	check("forked with it, kept nowhere", "你是收银台。")
}
