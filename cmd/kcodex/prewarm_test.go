package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 33.

// TestExecTypedPrewarm: kcodex exec -, at a terminal. While the user is
// still typing, the session opens the WebSocket and sends the warmup; the
// turn carries on from it, with the user's words alone.
func TestExecTypedPrewarm(t *testing.T) {
	api := apitest.New(t, modeltest.Answer("好。"))
	configHome(t, "include_permissions_instructions = false\n"+wsUser(api), "")
	for _, v := range []string{"OPENAI_BASE_URL", "OPENAI_API_KEY", "OPENAI_ORGANIZATION", "OPENAI_PROJECT"} {
		t.Setenv(v, "")
	}
	workDir(t)
	useTerminal(t, true)
	keys, typing := io.Pipe()
	saved := stdin
	stdin = keys
	t.Cleanup(func() { stdin = saved })

	var stdout, stderr bytes.Buffer
	exit := make(chan int, 1)
	go func() {
		exit <- run([]string{"exec", "-color", "never", "-c", "include_environment_context=false", "-"}, &stdout, &stderr)
	}()
	// The user has not pressed Ctrl+D yet: the warmup goes ahead.
	deadline := time.Now().Add(5 * time.Second)
	for !warmed(api.Requests()) {
		if time.Now().After(deadline) {
			_ = typing.Close()
			t.Fatalf("no warmup while the user types: %+v", api.Requests())
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, _ = io.WriteString(typing, "说好\n")
	_ = typing.Close()
	if code := <-exit; code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	reqs := api.Requests()
	if len(reqs) != 3 || !reqs[0].Handshake || !reqs[1].Warmup {
		t.Fatalf("requests %+v: want a handshake, a warmup, the turn's", reqs)
	}
	// The tools (Responses Lite) and the developer message; no user's.
	if w := reqs[1]; len(w.Input) != 2 || w.Input[1].Role != "developer" {
		t.Fatalf("warmup input %+v: want the tools, then the developer message", w.Input)
	}
	if r := reqs[2]; !strings.HasPrefix(r.PreviousResponseID, "resp_warm_") || len(r.Input) != 1 || r.Input[0].Role != "user" {
		t.Fatalf("turn's request %+v: want it to carry on from the warmup, the user's words alone", r)
	}
	if !strings.Contains(stderr.String(), "user\n说好\n") {
		t.Errorf("stderr does not show the prompt typed: %s", stderr.String())
	}
}

func warmed(reqs []apitest.Request) bool {
	for _, r := range reqs {
		if r.Warmup {
			return true
		}
	}
	return false
}

// TestReadTypedInterrupted: Ctrl+C while the user types ends the wait.
func TestReadTypedInterrupted(t *testing.T) {
	keys, typing := io.Pipe()
	defer typing.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readTyped(ctx, keys); !errors.Is(err, context.Canceled) {
		t.Fatalf("readTyped: %v, want context.Canceled", err)
	}
}
