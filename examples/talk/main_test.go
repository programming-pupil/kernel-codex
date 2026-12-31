package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestRun runs the program on a fake model that looks around, and whose first answer makes the
// conversation too long: with the summary begun as that turn ends, and without.
func TestRun(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for ahead, want := range map[bool][]string{
		true:  {"a summary is begun, and nobody waits\n", ": the summary took ", "s for it\n"},
		false: {"too long, and the user waits\n", " now\n"},
	} {
		m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
			last := p.Input[len(p.Input)-1]
			r, total := modeltest.Answer("看过了。"), 1_000
			switch {
			case last.IsToolOutput():
				total = 6_500
			case strings.Contains(last.Content[0].Text, "都看一遍"):
				r = modeltest.Calls(modeltest.Call("call_1", "list_dir", `{"path":"."}`))
			case strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>"):
				r = modeltest.Answer("## Task\n看文件")
			}
			return r.Completing(func(c *codexapi.Completed) {
				c.Usage = &codexapi.Usage{InputTokens: total - 10, OutputTokens: 10, TotalTokens: total}
			})
		})
		cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Features: map[string]bool{"async_compaction": ahead}}
		cfg.ModelOverrides.AutoCompactTokenLimit = 6_000
		var out bytes.Buffer
		if code := run(t.Context(), cfg, root, &out, 0, []string{"把文件都看一遍", "哪一份最旧？"}); code != 0 {
			t.Fatalf("exit status %d:\n%s", code, out.String())
		}
		for _, w := range want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("ahead %v: no %q in\n%s", ahead, w, out.String())
			}
		}
	}
}
