package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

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

// TestAway: the user is away for an hour, and what they say then is said to go on from the
// summary written meanwhile, or, without -idle, from all of the conversation. Lesson 105.
func TestAway(t *testing.T) {
	for idle, want := range map[bool][]string{
		true: {"(1h0m0s later)", "meanwhile: 25m0s after the last request, 5m0s before the cache may be gone, a summary costs as much as 13888 new tokens, and saves 72595 if the user is back too late: it pays if they are, 19 times in 100", "meanwhile: a summary was begun, of about 59990", "meanwhile: it was there after 0.0s, for 60290 tokens, 59990 of them from the cache, and 10 written",
			": the server had them 35m0s ago, and the summary that was written meanwhile takes their place"},
		false: {"(1h0m0s later)", "request 1 of the turn, about 60"},
	} {
		synctest.Test(t, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
				last := p.Input[len(p.Input)-1]
				r, total, found := modeltest.Answer("看过了。"), 60_000, 0
				switch {
				case last.IsToolOutput():
				case strings.Contains(last.Content[0].Text, "都看一遍"):
					r = modeltest.Calls(modeltest.Call("call_1", "list_dir", `{"path":"."}`))
				case strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>"):
					r, total, found = modeltest.Answer("## Task\n看文件"), 60_300, 59_990
				}
				return r.Completing(func(c *codexapi.Completed) {
					c.Usage = &codexapi.Usage{InputTokens: total - 10, OutputTokens: 10, TotalTokens: total}
					c.Usage.InputTokensDetails.CachedTokens = found
					c.Usage.InputTokensDetails.CacheWriteTokens = total - 10 - found
				})
			})
			cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", Features: map[string]bool{"idle_compaction": idle}}
			var out bytes.Buffer
			if code := run(t.Context(), cfg, root, &out, time.Second, []string{"把文件都看一遍", "+60m", "哪一份最旧？"}); code != 0 {
				t.Fatalf("exit code %d:\n%s", code, out.String())
			}
			for _, w := range want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("idle %v: no %q in\n%s", idle, w, out.String())
				}
			}
			if !idle && strings.Contains(out.String(), "meanwhile") {
				t.Errorf("it is off:\n%s", out.String())
			}
		})
	}
}
