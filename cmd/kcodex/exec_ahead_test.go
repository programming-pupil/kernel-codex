package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecAhead: what kcodex exec says of the summary that is written while the turn goes on: that
// it is, how long it was waited for, or that nothing came of it. And what it cost is in kcodex
// sessions usage. Lesson 104.
func TestExecAhead(t *testing.T) {
	configHome(t, "model_auto_compact_token_limit = 6000\n", "")
	workDir(t)
	if err := os.WriteFile("a.txt", []byte("7311\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(n, total int) modeltest.Reply {
		return modeltest.Calls(modeltest.Call(fmt.Sprint("call_", n), "read_file", `{"path":"a.txt"}`)).Completing(func(c *codexapi.Completed) {
			c.Usage = &codexapi.Usage{InputTokens: total - 10, OutputTokens: 10, TotalTokens: total}
		})
	}
	for _, tt := range []struct {
		name    string
		sum     modeltest.Reply
		summary bool // there is one
		want    []string
	}{
		{"waited for", costing("## Task\n查端口", 5_500, 90), true, []string{
			"\nthe conversation has about 5,", " tokens: a summary of it is being written meanwhile, for when it gets too long\n",
			" tokens, and the line is at 6,000: waiting for the summary that is being written already, then the turn goes on\n",
			"\ncontext compacted: about ", "\nwritten meanwhile, in ", ", of which you waited 1.", "; what came since stays as it is (4 items)\n", "\nsummary\n## Task\n"}},
		{"refused", modeltest.Fail(&codexapi.APIError{StatusCode: 400, Message: "no such thing"}), false, []string{
			"\nno summary was written meanwhile (", "no such thing", "): the conversation is as it was, and is made short when it has to be\n",
			" tokens, and the line is at 6,000: making it short, then the turn goes on\n"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := modeltest.NewGate()
			turns := []modeltest.Reply{read(1, 3_000), read(2, 5_400), read(3, 6_100), costing("7311。", 900, 10)}
			sums := []modeltest.Reply{tt.sum}
			if tt.summary {
				sums[0] = tt.sum.Hold(0, g)
			} else {
				sums = append(sums, costing("## Task\n查端口", 6_100, 90))
			}
			var mu sync.Mutex
			useModel(t, modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
				mu.Lock()
				defer mu.Unlock()
				from := &turns
				if last := p.Input[len(p.Input)-1]; last.Type == "message" && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
					from = &sums
				} else if len(turns) == 2 {
					time.AfterFunc(1200*time.Millisecond, g.Open)
				}
				if len(*from) == 0 {
					return modeltest.Fail(errors.New("no reply left"))
				}
				r := (*from)[0]
				*from = (*from)[1:]
				return r
			}))
			var stdout, errs bytes.Buffer
			if code := run([]string{"exec", "端口是多少？"}, &stdout, &errs); code != 0 {
				t.Fatalf("exit code %d:\n%s", code, errs.String())
			}
			stderr := errs.String()
			for _, want := range tt.want {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr has no %q:\n%s", want, stderr)
				}
			}
			if out, _ := exec0(t, "sessions", "usage", "-requests", sessionID.FindStringSubmatch(stderr)[1]); strings.Contains(out, "compact_ahead") != tt.summary {
				t.Errorf("usage\n%s", out)
			}
		})
	}
}

// TestExecNoneAhead: kcodex exec runs one turn. That ends between the two lines, and nothing is
// written for a next one that never comes: it would be paid for, and waited for as it leaves.
func TestExecNoneAhead(t *testing.T) {
	configHome(t, "model_auto_compact_token_limit = 6000\n", "")
	workDir(t)
	useModel(t, modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
		switch n {
		case 1:
			return modeltest.Calls(modeltest.Call("call_1", "list_dir", `{}`)).Completing(func(c *codexapi.Completed) {
				c.Usage = &codexapi.Usage{InputTokens: 990, OutputTokens: 10, TotalTokens: 1_000}
			})
		case 2:
			return costing("7311。", 5_500, 10)
		}
		t.Errorf("request %d", n)
		return costing("## Task\n查端口", 5_500, 90)
	}))
	var stdout, errs bytes.Buffer
	if code := run([]string{"exec", "端口是多少？"}, &stdout, &errs); code != 0 || strings.Contains(errs.String(), "meanwhile") {
		t.Errorf("exit code %d:\n%s", code, errs.String())
	}
}

// TestAheadWords: what is said when nothing comes of it, and of one nobody waited for.
func TestAheadWords(t *testing.T) {
	why := errors.New("with all that came since, the conversation would not be much shorter")
	for _, tt := range []struct{ got, want string }{
		{aheadDropped(engine.AheadDropped{Err: why}), "no summary was written meanwhile (with all that came since, the conversation would not be much shorter): the conversation is as it was, and is made short when it has to be"},
		{aheadDropped(engine.AheadDropped{Err: why, Written: true}), "the summary that was written meanwhile is of no use (with all that came since, the conversation would not be much shorter): the conversation is as it was, and is made short when it has to be"},
		{aheadDropped(engine.AheadDropped{Err: why, Overtaken: true}), "the summary that was begun meanwhile is not needed any more: the conversation was made short without it"},
		{writtenAhead(engine.Ahead{Took: 3200 * time.Millisecond, Waited: time.Millisecond, Kept: 1}), "written meanwhile, in 3.2s; what came since stays as it is (1 item)"},
		{writtenAhead(engine.Ahead{By: "gpt-6-luna", Took: 9 * time.Second, Waited: 2 * time.Second}), "written meanwhile by gpt-6-luna, in 9.0s, of which you waited 2.0s"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s\nwant %s", tt.got, tt.want)
		}
	}
}
