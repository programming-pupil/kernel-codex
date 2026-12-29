package main

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestEditor: each message has with it what of the screen has changed since the
// last one: a file, other lines of it, none.
func TestEditor(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, text := range map[string]string{"AGENTS.md": "金额按分存。\n", "orders.js": "const a = 1\nconst b = 2\nconst c = 3\n"} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
	var out bytes.Buffer
	const typed = ":open orders.js 2-9\n这几行干什么？\n还有呢？\n\n:open no.js\n:open orders.js x\n:open orders.js\n整个文件呢？\n:close\n现在开着哪个？\n"
	if code := run(t.Context(), kcodex.Config{Model: m, ModelName: "gpt-6-luna"}, strings.NewReader(typed), &out); code != 0 {
		t.Fatalf("exit code %d\n%s", code, out.String())
	}
	if s := out.String(); strings.Count(s, "好。\n\n") != 4 || !strings.Contains(s, "no.js") || !strings.Contains(s, `editor: "x": want lines as 10-20`) {
		t.Errorf("it prints\n%s", s)
	}
	ps := m.Prompts()
	var got []string
	for _, it := range ps[len(ps)-1].Input[2:] { // after the instructions, and that there are no tools
		got = append(got, brief(it))
	}
	gone := func(key string) string {
		return `developer <additional_context> The previously provided "` + key + `" context no longer applies. </additional_context>`
	}
	want := []string{
		"user # AGENTS.md instructions for DIR <INSTRUCTIONS> " + rule + " --- project-doc --- 金额按分存。 </INSTRUCTIONS>",
		"agent.open_file orders.js", "agent.selection const b = 2 const c = 3", "developer <panel>" + panel + "</panel>", "user 这几行干什么？", "assistant 好。",
		"user 还有呢？", "assistant 好。",
		gone("selection"), "user 整个文件呢？", "assistant 好。",
		gone("open_file"), "user 现在开着哪个？",
	}
	if !slices.Equal(got, want) {
		t.Errorf("the last request has\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// brief is it on one line, the directory left out.
func brief(it codexapi.Item) string {
	who, text := it.Role, ""
	if it.Role == "" {
		who, text = it.QualifiedName(), it.Output
	}
	for _, p := range it.Content {
		text += p.Text
	}
	if head, rest, ok := strings.Cut(text, "instructions for "); ok {
		_, rest, _ = strings.Cut(rest, "\n")
		text = head + "instructions for DIR\n" + rest
	}
	return who + " " + strings.Join(strings.Fields(text), " ")
}
