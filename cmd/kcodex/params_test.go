package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 24: what exec and debug queue send, model by model.

// TestExecParams: the summary, the verbosity and the tier set in
// config.toml go into the request as the model takes them, "fast" as
// priority. The header says what is sent.
func TestExecParams(t *testing.T) {
	configHome(t, "model = \"gpt-6.2-sol\"\nmodel_reasoning_summary = \"auto\"\nmodel_verbosity = \"high\"\nservice_tier = \"fast\"\n", "")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	code, _, stderr := execIn(t)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	p := m.Prompts()[0]
	if r := p.Reasoning; r == nil || r.Summary != "auto" {
		t.Errorf("reasoning %+v, want summary auto", p.Reasoning)
	}
	if p.Text == nil || p.Text.Verbosity != "high" || p.ServiceTier != "priority" {
		t.Errorf("text %+v, service tier %q; want high, priority", p.Text, p.ServiceTier)
	}
	for _, want := range []string{"reasoning summaries: auto\n", "service tier: priority\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("header is missing %q:\n%s", want, stderr)
		}
	}
}

// TestExecTierWarning: a tier the model does not list is left out of the
// request, with a warning; so is the summary set to none, without one.
func TestExecTierWarning(t *testing.T) {
	configHome(t, "model = \"gpt-daybreak-blue-latest\"\nservice_tier = \"priority\"\nmodel_reasoning_summary = \"none\"\n", "")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	code, _, stderr := execIn(t)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	want := "kcodex: warning: Configured service tier `priority` is not advertised as supported for model `gpt-daybreak-blue-latest` and will be omitted from requests.\n"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr is missing\n%s\nin\n%s", want, stderr)
	}
	p := m.Prompts()[0]
	if p.ServiceTier != "" || p.Reasoning == nil || p.Reasoning.Summary != "" {
		t.Errorf("service tier %q, reasoning %+v: want neither tier nor summary", p.ServiceTier, p.Reasoning)
	}
	if strings.Contains(stderr, "service tier:") || strings.Contains(stderr, "reasoning summaries:") {
		t.Errorf("the header says what is not sent:\n%s", stderr)
	}
}

// reasoned is an answer after a reasoning item with a summary.
func reasoned(summary, answer string) modeltest.Reply {
	return modeltest.Items(
		codexapi.Item{Type: "reasoning", ID: "rs_1", Summary: []codexapi.ContentPart{{Type: "summary_text", Text: summary}}},
		modeltest.Message("final_answer", answer))
}

// TestExecHideReasoning: exec prints the summary that comes back, unless
// hide_agent_reasoning says not to.
func TestExecHideReasoning(t *testing.T) {
	for _, hide := range []bool{false, true} {
		config := ""
		if hide {
			config = "hide_agent_reasoning = true\n"
		}
		configHome(t, config, "")
		useModel(t, modeltest.New(t, reasoned("**先看问题**", "好。")))
		workDir(t)
		code, _, stderr := execIn(t)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr)
		}
		if got := strings.Contains(stderr, "**先看问题**"); got == hide {
			t.Errorf("hide_agent_reasoning = %t, summary printed: %t\n%s", hide, got, stderr)
		}
	}
}

// withUsage is r with a usage: input tokens, cached of them, reasoning
// tokens.
func withUsage(r modeltest.Reply, input, cached, reasoning int) modeltest.Reply {
	last := len(r.Events) - 1
	done := r.Events[last].(codexapi.Completed)
	done.Usage = &codexapi.Usage{InputTokens: input}
	done.Usage.InputTokensDetails.CachedTokens = cached
	done.Usage.OutputTokensDetails.ReasoningTokens = reasoning
	r.Events = append(slices.Clone(r.Events[:last]), done)
	return r
}

// TestDebugQueueCatalog: with -catalog and no -e, the first turn asks for
// the model's default; on a model that reads configuration_update items,
// it is recorded, and a change of effort is too, after the user's input,
// while the request goes on asking for the first. Each reply says how
// much of its input was cached, and how many tokens went to reasoning.
func TestDebugQueueCatalog(t *testing.T) {
	m := modeltest.New(t, withUsage(modeltest.Answer("一。"), 1200, 0, 20), withUsage(modeltest.Answer("二。"), 1300, 1152, 300))
	useModel(t, m)
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	args := []string{"debug", "queue", "-catalog", "-m", "gpt-6.1-terra", "第一问", "/effort high", "/summary auto", "第二问"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `  0.000s ← id=""  SessionConfigured: model gpt-6.1-terra, tools read_file, list_dir
  0.000s → StartTurn "第一问"
  0.000s ← reply: started turn 1
  0.000s ← id="1" TurnStarted
  0.000s ← id="1" InputRecorded: configuration_update, effort low
  0.000s ← id="1" RequestSent: request 1, 3 items, asks for gpt-6.1-terra low
  0.000s ← id="1" Spent: 1200 in, 0 out
  0.000s ← id="1" ReplyReceived: reply 1, 1 item, done, cached 0 of 1200 input tokens, 20 reasoning tokens
  0.000s ← id="1" TurnComplete: 1 request, last message "一。"
  0.000s → UpdateSettings effort=high summary=auto
  0.000s ← reply: in force
  0.000s ← id="2" SettingsApplied: gpt-6.1-terra high, approval on-request, cwd (the process's), summary auto
  0.000s → StartTurn "第二问"
  0.000s ← reply: started turn 3
  0.000s ← id="3" TurnStarted
  0.000s ← id="3" InputRecorded: configuration_update, effort high
  0.000s ← id="3" RequestSent: request 1, 6 items, asks for gpt-6.1-terra low, summary auto
  0.000s ← id="3" Spent: 1300 in, 0 out
  0.000s ← id="3" ReplyReceived: reply 1, 1 item, done, cached 1152 of 1300 input tokens, 300 reasoning tokens
  0.000s ← id="3" TurnComplete: 1 request, last message "二。"
  0.000s → Shutdown, id 4
  0.000s ← id="4" ShutdownComplete
  0.000s ← NextEvent: session closed
`
	if got := stdout.String(); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

// TestDebugQueueSummaryTier: /summary and /tier set and clear; /tier with
// no value is no tier.
func TestDebugQueueSummaryTier(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	useModel(t, m)
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	args := []string{"debug", "queue", "-catalog", "/summary concise", "/tier fast", "第一问", "/summary", "/tier", "第二问"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	var got []string
	for _, p := range m.Prompts() {
		got = append(got, p.Reasoning.Effort+"/"+p.Reasoning.Summary+"/"+p.ServiceTier)
	}
	if want := []string{"medium/concise/priority", "medium//"}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q\n%s", got, want, stdout.String())
	}
	if code := run([]string{"debug", "queue", "/verbosity high", "问"}, &stdout, &stderr); code != 2 {
		t.Errorf("/verbosity: exit code %d, want 2", code)
	}
}

// TestExecEffortFollowsModel: with no effort set anywhere, each model gets
// its own default, and the header says which: low for gpt-6.2-sol,
// medium for gpt-6-luna. An effort set is sent to any model.
func TestExecEffortFollowsModel(t *testing.T) {
	for _, tt := range []struct {
		name   string
		args   []string
		effort string
	}{
		{"gpt-6.2-sol", []string{"-c", "model=gpt-6.2-sol"}, "low"},
		{"gpt-6-luna", nil, "medium"},
		{"-e", []string{"-c", "model=gpt-6.2-sol", "-e", "high"}, "high"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configHome(t, "", "")
			m := modeltest.New(t, modeltest.Answer("好。"))
			useModel(t, m)
			workDir(t)
			code, _, stderr := execIn(t, tt.args...)
			if code != 0 {
				t.Fatalf("exit code = %d, stderr: %s", code, stderr)
			}
			if p := m.Prompts()[0]; p.Reasoning == nil || p.Reasoning.Effort != tt.effort {
				t.Errorf("reasoning %+v, want %s", p.Reasoning, tt.effort)
			}
			if want := "reasoning effort: " + tt.effort + "\n"; !strings.Contains(stderr, want) {
				t.Errorf("header is missing %q:\n%s", want, stderr)
			}
		})
	}
}

// TestDebugEventsSummary: with -s, debug events asks for a summary, and
// prints its pieces as they come, under the reasoning item: each part
// opens with reasoning_summary_part.added and closes with
// reasoning_summary_text.done; output_item.done brings the item whole.
func TestDebugEventsSummary(t *testing.T) {
	s := apitest.New(t, modeltest.Summarized([]string{"**先看问题**", "**再答**"}, modeltest.Message("final_answer", "好。")))
	t.Setenv("OPENAI_BASE_URL", s.URL())
	t.Setenv("OPENAI_API_KEY", "test-key")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "events", "-s", "auto", "说好"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if p := s.Prompts()[0]; p.Reasoning == nil || p.Reasoning.Summary != "auto" {
		t.Errorf("reasoning %+v, want summary auto", p.Reasoning)
	}
	out := stdout.String()
	for _, want := range []string{
		"← reasoning_summary_part.added rs_fake_",
		", part 0\n          **先看问题**\n",
		"← reasoning_summary_text.done rs_fake_",
		", part 1, 6 chars",
		"← output_item.done  reasoning             encrypted_content 0 chars, summary 2 parts  (4 deltas,",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout is missing %q:\n%s", want, out)
		}
	}
}
