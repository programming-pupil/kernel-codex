package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 103, on the terminal.

// TestExecUnopened: the session that the server made short is resumed on a model that cannot
// open that. exec says so, what it does about it, and what that reads; the answer is on stdout.
// Then nobody can: exec ends with what each was told, and what to do.
func TestExecUnopened(t *testing.T) {
	configHome(t, "compact_with = \"server\"\n", "")
	long := strings.Repeat("三号桥的端口是 7311。", 60)
	no := modeltest.Fail(&codexapi.APIError{StatusCode: 400, Code: "invalid_value", Message: "no"})
	m := modeltest.New(t, modeltest.Answer(long), modeltest.Items(modeltest.Sealed("gpt-6-luna", 1_234)),
		modeltest.Answer("## Task\n查端口"), modeltest.Answer("7311。"),
		modeltest.Answer(long), modeltest.Items(modeltest.Sealed("gpt-6-luna", 1_234)), no, no)
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "-m", "gpt-6-luna", "三号桥的端口是多少？")
	exec0(t, "exec", "compact", "-m", "gpt-6-luna", id)
	stdout, stderr := exec0(t, "exec", "resume", "-m", "gpt-5.5", id, "再说一遍？")
	for _, want := range []string{
		"\na part of the conversation cannot be opened: the server made it short with gpt-6-luna, for models of its kind. Making it short again before the turn starts, from all that was said, which the session's file has: about ",
		"\nnot made short by the server: not every model that this session goes on with can open what it makes. The model writes a summary instead; the server is not asked again in this session\n",
		"\nwritten of all that was said, which the session's file has: every model can read it\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr:\n%s\nwant in it:\n%s", stderr, want)
		}
	}
	if stdout != "7311。\n" {
		t.Errorf("stdout %q", stdout)
	}

	id, _ = execRun(t, "-m", "gpt-6-luna", "三号桥的端口是多少？")
	exec0(t, "exec", "compact", "-m", "gpt-6-luna", id)
	var out, errs bytes.Buffer
	code := run([]string{"exec", "resume", "-m", "gpt-5.5", id, "再说一遍？"}, &out, &errs)
	stderr = errs.String()
	if want := "gpt-5.5 could not sum it up (HTTP 400 invalid_value: no), nor could gpt-6-luna (HTTP 400 invalid_value: no)"; code == 0 || !strings.Contains(stderr, want) ||
		!strings.Contains(stderr, "gpt-5.5 cannot sum it up (HTTP 400 invalid_value: no): gpt-6-luna does, from what the server made of it\n") {
		t.Errorf("exit %d, stderr:\n%s\nwant in it:\n%s", code, stderr, want)
	}
}

// TestExecUnopenedElsewhere: the session goes on with another provider, whose server is not known
// to make conversations short, and so not to know what one that does has made: it is not sent it.
func TestExecUnopenedElsewhere(t *testing.T) {
	configHome(t, "compact_with = \"server\"\n[model_providers.corp]\nname = \"Corp\"\nbase_url = \"https://api.corp.test/v1\"\n", "")
	long := strings.Repeat("三号桥的端口是 7311。", 60)
	m := modeltest.New(t, modeltest.Answer(long), modeltest.Items(modeltest.Sealed("gpt-6-luna", 1_234)), modeltest.Answer("## Task\n查端口"), modeltest.Answer("7311。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "-m", "gpt-6-luna", "三号桥的端口是多少？")
	exec0(t, "exec", "compact", "-m", "gpt-6-luna", id)
	_, stderr := exec0(t, "exec", "resume", "-m", "gpt-6-luna", "-c", `model_provider="corp"`, id, "再说一遍？")
	for _, p := range m.Prompts()[2:] {
		for _, it := range p.Input {
			if it.IsSealed() {
				t.Errorf("it is sent what OpenAI made; stderr:\n%s", stderr)
			}
		}
	}
	if len(m.Prompts()) != 4 || !strings.Contains(stderr, "\na part of the conversation cannot be opened: ") {
		t.Errorf("%d requests, stderr:\n%s", len(m.Prompts()), stderr)
	}
}

// TestExecThoughtsLeftOut: the server does not open what the model thought in the turn before.
func TestExecThoughtsLeftOut(t *testing.T) {
	configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Items(modeltest.Thought("another server"), modeltest.Message("final_answer", "7311。")),
		modeltest.Answer("还是 7311。"))) // it opens no thought that another server had
	workDir(t)
	id, _ := execRun(t, "-m", "gpt-6-luna", "三号桥的端口是多少？")
	stdout, stderr := exec0(t, "exec", "resume", "-m", "gpt-6-luna", id, "再说一遍？")
	if want := "\nthe server cannot open what the model thought before (HTTP 400 invalid_encrypted_content: "; stdout != "还是 7311。\n" || !strings.Contains(stderr, want) {
		t.Errorf("stdout %q, stderr:\n%s", stdout, stderr)
	}
}

// TestPromptInputUnopened: debug prompt-input shows the first request there would be, and says
// what it is for; the session is as it was.
func TestPromptInputUnopened(t *testing.T) {
	configHome(t, "compact_with = \"server\"\n", "")
	long := strings.Repeat("三号桥的端口是 7311。", 60)
	m := modeltest.New(t, modeltest.Answer(long), modeltest.Items(modeltest.Sealed("gpt-6-luna", 1_234)))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "-m", "gpt-6-luna", "三号桥的端口是多少？")
	exec0(t, "exec", "compact", "-m", "gpt-6-luna", id)
	stdout, stderr := exec0(t, "debug", "prompt-input", "-resume", id, "-m", "gpt-6-luna", "四号桥呢？")
	if !strings.Contains(stdout, `"compaction"`) || stderr != "" {
		t.Errorf("for the same model, stderr %q", stderr)
	}
	for range 2 {
		stdout, stderr = exec0(t, "debug", "prompt-input", "-resume", id, "-m", "gpt-5.5", "四号桥呢？")
		if !strings.Contains(stdout, long) || !strings.Contains(stdout, "<compaction_prompt>") || strings.Contains(stdout, `"compaction"`) || strings.Contains(stdout, "四号桥呢？") {
			t.Error("for another, it is not the request for the summary")
		}
		if !strings.HasPrefix(stderr, "kcodex: a part of the conversation cannot be opened: the server made it short with gpt-6-luna") || !strings.HasSuffix(stderr, "read as new. This is the request for that\n") {
			t.Errorf("stderr %q", stderr)
		}
	}
	stdout, _ = exec0(t, "debug", "prompt-input", "-blocks", "-resume", id, "-m", "gpt-5.5", "四号桥呢？")
	if !strings.Contains(stdout, "compaction_prompt") {
		t.Errorf("-blocks:\n%s", stdout)
	}
}

// TestUnopenedWords: the lines there are, one of each.
func TestUnopenedWords(t *testing.T) {
	said := errors.New("HTTP 400 invalid_encrypted_content: no")
	of := kc.Unopened{SealedFor: kc.SealedFor{Model: "gpt-6-luna", CompHash: "3000", Chars: 9_000}, Provider: "openai"}
	sent := of
	sent.Said = said
	for want, got := range map[string]string{
		"a part of the conversation cannot be opened: the server made it short with gpt-6-luna, and says (HTTP 400 invalid_encrypted_content: no). Making it short again, then the turn goes on, from the last summary and all that was said since, which the session's file has: about 12,345 tokens, read as new": compacting(kc.Compacting{Phase: engine.WithinTurn, Why: engine.Sealed, Unopened: &sent, From: engine.FromSummary, Reads: 12_345}),
		"a part of the conversation cannot be opened: the server made it short with gpt-6-luna, for models of its kind. Making it short again: gpt-6-luna sums it up, from what the server made of it":                                                                                                              compacting(kc.Compacting{Phase: engine.Asked, Why: engine.Sealed, By: "gpt-6-luna", Unopened: &of, Size: tokencount.Size{}}),
		"a cannot sum it up (no): b does, from as much of it as fits":                                                                                                                                               handedOn(kc.HandedOn{From: "a", To: "b", Err: errors.New("no")}),
		"a cannot sum it up (no): b does, from what the server made of it":                                                                                                                                          handedOn(kc.HandedOn{From: "a", To: "b", Err: errors.New("no"), Sealed: true}),
		"a cannot sum it up (no): b does, from all that was said, which the session's file has, as much as fits":                                                                                                    handedOn(kc.HandedOn{From: "a", To: "b", Err: errors.New("no"), Of: engine.FromSaid}),
		"the server cannot open what the model thought before (no): asked again without that, 1 item. What was said and done is all there":                                                                          thoughtsLeftOut(kc.ThoughtsLeftOut{N: 1, Err: errors.New("no")}),
		"the server cannot open what the model thought before (no): asked again without that, 3 items. What was said and done is all there. It is the second time in this turn: the session sends none from now on": thoughtsLeftOut(kc.ThoughtsLeftOut{N: 3, Err: errors.New("no"), All: true}),
	} {
		if got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}
}
