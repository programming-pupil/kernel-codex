package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 35: debug queue says what the server left out of each request's
// input when the model changes.

// reasoningModel answers each prompt with reasoning its model wrote and
// an answer, and leaves out of the input what the server would: the
// reasoning another model wrote that this one may not read
// (modeltest.Dropped).
func reasoningModel(t *testing.T, answers ...string) *modeltest.Model {
	return modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		r := modeltest.Items(modeltest.Reasoning(p.Model), modeltest.Message("final_answer", answers[n-1]))
		return r.Completing(func(c *codexapi.Completed) { c.InputTransformations = modeltest.Dropped(p) })
	})
}

// TestDebugQueueDropped: the first turn on gpt-5.6-luna sends the
// reasoning gpt-6-luna wrote, and the server drops it; back on
// gpt-6-luna, the server keeps that reasoning and drops what gpt-5.6-luna
// wrote. kcodex sends the history whole each time.
func TestDebugQueueDropped(t *testing.T) {
	m := reasoningModel(t, "一。", "二。", "三。")
	useModel(t, m)
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	args := []string{"debug", "queue", "-catalog", "第一问", "/model gpt-5.6-luna", "第二问", "/model gpt-6-luna", "第三问"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	var got []string
	for line := range strings.Lines(stdout.String()) {
		if strings.Contains(line, "ReplyReceived") {
			got = append(got, strings.TrimSpace(line[strings.Index(line, "ReplyReceived"):]))
		}
	}
	want := []string{
		"ReplyReceived: reply 1, 2 items, done",
		"ReplyReceived: reply 1, 2 items, done, the server dropped 1 reasoning item (model_mismatch)",
		"ReplyReceived: reply 1, 2 items, done, the server dropped 1 reasoning item (model_mismatch)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("replies:\n%s\nwant:\n%s\nall:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), stdout.String())
	}
	// Each request carried every reasoning item written before it.
	for i, p := range m.Prompts() {
		var n int
		for _, it := range p.Input {
			if it.Type == "reasoning" {
				n++
			}
		}
		if n != i {
			t.Errorf("request %d carried %d reasoning items, want %d", i+1, n, i)
		}
	}
}

// TestDroppedLine: several reasons, each with its count.
func TestDroppedLine(t *testing.T) {
	r := &codexapi.Response{InputTransformations: []codexapi.InputTransformation{
		{Type: "reasoning", Action: "removed", Reason: "turn_boundary"},
		{Type: "reasoning", Action: "removed", Reason: "model_mismatch"},
		{Type: "reasoning", Action: "removed", Reason: "model_mismatch"},
	}}
	if got, want := dropped(r), ", the server dropped 3 reasoning items (model_mismatch 2, turn_boundary 1)"; got != want {
		t.Errorf("dropped = %q, want %q", got, want)
	}
	if got := dropped(&codexapi.Response{}); got != "" {
		t.Errorf("nothing dropped: %q", got)
	}
}

// TestDebugQueueTooLarge: the turn on a model whose window the
// conversation does not fit sends nothing, and says so; back on the model
// it came from, the next turn goes out.
func TestDebugQueueTooLarge(t *testing.T) {
	big := modeltest.Answer("一。").Completing(func(c *codexapi.Completed) { c.Usage = &codexapi.Usage{TotalTokens: 300_000} })
	m := modeltest.New(t, big, modeltest.Answer("三。"))
	useModel(t, m)
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	args := []string{"debug", "queue", "-catalog", "-m", "gpt-6.1-sol", "第一问", "/model gpt-6-luna", "第二问", "/model gpt-6.1-sol", "第三问"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	var got []string
	for line := range strings.Lines(stdout.String()) {
		if strings.Contains(line, "TurnComplete") {
			line = strings.TrimSpace(line[strings.Index(line, "TurnComplete"):])
			got = append(got, regexp.MustCompile(`about 3000\d\d tokens`).ReplaceAllString(line, "about 3000NN tokens")) // an estimate
		}
	}
	want := []string{
		`TurnComplete: 1 request, last message "一。"`,
		"TurnComplete: 0 requests, error: the conversation holds about 3000NN tokens, more than gpt-6-luna takes (258400): switch back to gpt-6.1-sol, which holds it",
		`TurnComplete: 1 request, last message "三。"`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("turns:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
