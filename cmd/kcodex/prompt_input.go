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
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/inputview"
	"github.com/programming-pupil/kernel-codex/instructions"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 76: what the model is given to read, before a request is paid for.

const debugPromptInputUsage = `Usage: kcodex debug prompt-input [-blocks] [-i file]... [-m model] [-e effort] [-dangerously-bypass-approvals-and-sandbox] [-p profile] [-c key=value]... [PROMPT]

What the model would read if kcodex exec ran here with PROMPT: the input of
the first request, as JSON, item by item. Without PROMPT, what kcodex says
before you say anything. It is made by a real session, whose request is
printed and not sent: no key is needed, and the session is kept nowhere.
-blocks prints it for a person instead: a table of the items, in whose voice
each speaks, who put it there and how many bytes of the request it takes, with
the start of what it says, and of the instructions the headings, each with the
bytes under it; then what goes beside the input.
-i, or -image, attaches a picture to the prompt, as exec's does.
-dangerously-bypass-approvals-and-sandbox, or -yolo, as exec's: with the
tools that run commands and change files.
`

func runDebugPromptInput(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug prompt-input", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugPromptInputUsage) }
	asBlocks := fs.Bool("blocks", false, "print a table for a person, not the JSON")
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
	if *asBlocks {
		if err := printBlocks(stdout, req); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		return 0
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
	agent, _, err := lookAtExec(c, lookAt{shell: shell, catalog: models.Offline, change: func(ac *kc.Config, cfg config.Values) error {
		draft.As, ac.Model = ac.Model, draft
		return sayAsExec(ac, cfg)
	}}, stderr)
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

// sayAsExec has a session say of itself what exec's does: it starts with the
// text of model_instructions_file, or else the instructions for its model
// (Lesson 78), and tells the time if the feature is on (Lesson 68).
func sayAsExec(ac *kc.Config, cfg config.Values) error {
	ac.ModelInstructions = true
	if file := cfg.ModelInstructionsFile; file != "" {
		var err error
		if ac.Instructions, err = instructions.ReadFile(file); err != nil {
			return err
		}
	}
	if features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.CurrentTimeReminder) {
		ac.TimeReminder = kc.DefaultTimeReminder
	}
	return nil
}

// How much of what an item says printBlocks shows.
const (
	blockLines = 4
	blockWidth = 100
)

// printBlocks prints req as a table, for a person.
func printBlocks(w io.Writer, req codexapi.ResponsesRequest) error {
	all := 0
	sizes := make([]int, len(req.Input))
	for i, it := range req.Input {
		b, err := json.Marshal(it)
		if err != nil {
			return err
		}
		sizes[i] = len(b)
		all += len(b)
	}
	fmt.Fprintf(w, "%s: %s in the input, %s bytes\n", req.Model, plural(len(req.Input), "item"), thousands(all))
	calls := map[string]int{}
	for i, it := range req.Input {
		fmt.Fprintf(w, "\n%02d  %-10s %-32s %8s bytes\n", i, it.Role, writtenBy(it), thousands(sizes[i]))
		text := inputview.Item(it, calls)
		var rest []instructions.Section
		if it.From == string(fragment.Instructions) { // Lesson 78: by its headings
			text, rest = outline(it.Role+":", strings.TrimPrefix(text, it.Role+": "))
		}
		lines := strings.Split(text, "\n")
		for _, l := range lines[:min(blockLines, len(lines))] {
			fmt.Fprintf(w, "    | %s\n", inputview.Clip(l, blockWidth))
		}
		if more := len(lines) - blockLines; more > 0 {
			fmt.Fprintf(w, "    | … and %s\n", plural(more, "line"))
		}
		for _, s := range rest {
			fmt.Fprintf(w, "    | %5s bytes  %s\n", thousands(len(s.Text)), inputview.Clip(s.Title, blockWidth))
		}
	}
	fmt.Fprintf(w, "\nbeside the input: %s\n", strings.Join(beside(req), ", "))
	return nil
}

// outline is what p, the instructions, says before its first heading, after
// who, and the parts under its headings.
func outline(who, p string) (string, []instructions.Section) {
	parts := instructions.Sections(p)
	if len(parts) > 0 && parts[0].Title == "" {
		return who + " " + strings.TrimSpace(parts[0].Text), parts[1:]
	}
	return who, parts
}

// writtenBy says who put it in the input of a first request. It goes by the
// note kcodex made as it did so, not by the marks in the text: the user may
// type them too.
func writtenBy(it codexapi.Item) string {
	switch {
	case it.From != "":
		return "kcodex: " + it.From
	case it.Type == "additional_tools":
		return "kcodex: the tools"
	case it.Role == fragment.User:
		return "you"
	}
	return it.Type
}

// beside is what req asks for outside its input.
func beside(req codexapi.ResponsesRequest) []string {
	var out []string
	if len(req.Tools) > 0 {
		size := 0
		for _, t := range req.Tools {
			size += toolSize(t)
		}
		out = append(out, fmt.Sprintf("%s (%s bytes)", plural(len(req.Tools), "tool"), thousands(size)))
	}
	if r := req.Reasoning; r != nil {
		for _, kv := range [][2]string{{"effort", r.Effort}, {"summary", r.Summary}, {"context", r.Context}} {
			if kv[1] != "" {
				out = append(out, "reasoning."+kv[0]+" "+kv[1])
			}
		}
	}
	if req.Text != nil && req.Text.Verbosity != "" {
		out = append(out, "text.verbosity "+req.Text.Verbosity)
	}
	if req.ServiceTier != "" {
		out = append(out, "service_tier "+req.ServiceTier)
	}
	if req.ParallelToolCalls != nil {
		out = append(out, fmt.Sprintf("parallel_tool_calls %t", *req.ParallelToolCalls))
	}
	if len(out) == 0 {
		return []string{"nothing but the model's name"}
	}
	return out
}
