package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/images"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 76: what the model is given to read, before a request is paid for.

const debugPromptInputUsage = `Usage: kcodex debug prompt-input [-i file]... [-m model] [-e effort] [-dangerously-bypass-approvals-and-sandbox] [-p profile] [-c key=value]... [PROMPT]

What the model would read if kcodex exec ran here with PROMPT: the input of
the first request, as JSON, item by item. Without PROMPT, what kcodex says
before you say anything. It is made by a real session, whose request is
printed and not sent: no key is needed, and the session is kept nowhere.
-i, or -image, attaches a picture to the prompt, as exec's does.
-dangerously-bypass-approvals-and-sandbox, or -yolo, as exec's: with the
tools that run commands and change files.
`

func runDebugPromptInput(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug prompt-input", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugPromptInputUsage) }
	fs.String("m", "", "model (config key: model)")
	fs.String("e", "", "reasoning effort (config key: model_reasoning_effort)")
	shell := fs.Bool("dangerously-bypass-approvals-and-sandbox", false, "with the tools that run commands and change files")
	fs.BoolVar(shell, "yolo", false, "the same as -dangerously-bypass-approvals-and-sandbox")
	var files imageFlags
	fs.Var(&files, "i", "attach a picture to the prompt: a PNG, JPEG or GIF file")
	fs.Var(&files, "image", "same as -i")
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.overrides = append(c.overrides, flagOverrides(fs, map[string]string{"m": "model", "e": "model_reasoning_effort"})...)
	in, err := attach(files, images.Original)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	if prompt := strings.Join(fs.Args(), " "); prompt != "" {
		in = append(in, kc.InputText(prompt)) // after the pictures, as exec's
	}
	req, err := firstRequest(c, in, *shell, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false) // a person reads it: <stdin>, not \u003cstdin\u003e
	enc.SetIndent("", "  ")
	if err := enc.Encode(req.Input); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// firstRequest is the request a session that exec starts sends first, with
// in for what the user says. A session makes it, and a turn, the same as any;
// only the Model is a Draft, which sends nothing. The provider's server is
// not asked for its catalog either: the one in the cache will do.
func firstRequest(c configFlags, in kc.Input, shell bool, stderr io.Writer) (codexapi.ResponsesRequest, error) {
	draft := &model.Draft{}
	agent, _, err := lookAtExec(c, "", shell, models.Offline, func(ac *kc.Config, cfg config.Values) {
		draft.As, ac.Model = ac.Model, draft
		ac.Instructions = execInstructions
		if features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.CurrentTimeReminder) {
			ac.TimeReminder = kc.DefaultTimeReminder // Lesson 68
		}
	}, stderr)
	if err != nil {
		return codexapi.ResponsesRequest{}, err
	}
	ctx := context.Background()
	s := agent.Start(ctx)
	defer func() { _ = s.Close() }()
	if _, err := s.RunInput(ctx, in, kc.SettingsUpdate{}, nil); err != nil {
		return codexapi.ResponsesRequest{}, err
	}
	return draft.Requests()[0], nil
}
