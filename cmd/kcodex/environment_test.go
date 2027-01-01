package main

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecEnvironment: kcodex exec tells the model where it works, before
// the prompt, unless the config says not to; resumed at once, it says no more
// of it. Lesson 80.
func TestExecEnvironment(t *testing.T) {
	day := regexp.MustCompile(`^  <current_date>\d{4}-\d\d-\d\d</current_date>$`)
	zone := regexp.MustCompile(`^  <timezone>.+</timezone>$`)
	for _, tt := range []struct {
		name, config string
		lines        int // without the marks
	}{
		{"as it is", "", 5},
		{"no time", "include_environment_context_time = false\n", 3},
		{"nothing", "include_environment_context = false\ninclude_environment_context_time = true\n", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configHome(t, tt.config, "")
			m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("在。") })
			useModel(t, m)
			workDir(t)
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			id, _ := execRun(t, "在吗")
			in := inputOf(t, m.Prompts()[0])
			told := in[len(in)-2]
			if tt.lines == 0 {
				if told.Role == "user" {
					t.Errorf("told %q", told.Content[0].Text)
				}
				return
			}
			lines := strings.Split(told.Content[0].Text, "\n")
			if len(lines) != tt.lines+2 || told.Role != "user" || lines[1] != "  <cwd>"+cwd+"</cwd>" || lines[2] != "  <shell>sh</shell>" {
				t.Fatalf("told, as %s:\n%s", told.Role, told.Content[0].Text)
			}
			if tt.lines == 5 && (!day.MatchString(lines[4]) || !zone.MatchString(lines[5])) {
				t.Errorf("the day and the zone: %q", lines[4:6])
			}
			execRun(t, "resume", id, "还在吗")
			if next := inputOf(t, m.Prompts()[1]); len(next) != len(in)+2 { // the answer, and the prompt
				t.Errorf("resumed, the input is %d items, after %d", len(next), len(in))
			}
		})
	}
}

// TestPromptInputEnvironment: debug prompt-input shows all of it, and whose
// words they are.
func TestPromptInputEnvironment(t *testing.T) {
	configHome(t, "include_permissions_instructions = false\n", "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "prompt-input", "-blocks", "你好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := regexp.MustCompile(`(?s)\n02  user       kcodex: environment_context +\d+ bytes(?: +~\d+ tokens)?\n` +
		`    \| user: <environment_context>\n    \|   <cwd>[^\n]+</cwd>\n    \|   <shell>sh</shell>\n    \|   <os>[^\n]+</os>\n` +
		`    \|   <current_date>[-\d]+</current_date>\n    \|   <timezone>[^\n]+</timezone>\n    \| </environment_context>\n\n03  user       you `)
	if !want.MatchString(stdout.String()) {
		t.Errorf("it prints\n%s", stdout.String())
	}
}

// TestDebugCompareEnvironment: a trial is the same here as anywhere: the
// model is told nothing of this computer, only what the file says, if it does.
func TestDebugCompareEnvironment(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	const made = "[environment]\ncwd = \"/work/shop\"\ncurrent_date = \"2031-05-06\"\n"
	for _, tt := range []struct{ name, toml, want string }{
		{"none", "", ""},
		{"made", made, "<environment_context>\n  <cwd>/work/shop</cwd>\n  <current_date>2031-05-06</current_date>\n</environment_context>"},
	} {
		if err := os.WriteFile(tt.name+".toml", []byte(strings.Replace(compareTOML, "[a]", tt.toml+"[a]", 1)), 0o666); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"debug", "compare", "-requests", tt.name + ".toml"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		b, err := os.ReadFile(tt.name + ".replies/hi-b.request.json")
		if err != nil {
			t.Fatal(err)
		}
		var body struct{ Input []codexapi.Item }
		if err := json.Unmarshal(b, &body); err != nil {
			t.Fatal(err)
		}
		var told []string
		for _, it := range body.Input {
			if it.Role == "user" {
				told = append(told, it.Content[0].Text)
			}
		}
		if want := slices.DeleteFunc([]string{tt.want, "在吗"}, func(s string) bool { return s == "" }); !slices.Equal(told, want) {
			t.Errorf("%s: told %q, want %q", tt.name, told, want)
		}
	}
}
