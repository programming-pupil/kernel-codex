package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model"
)

// chatInstructions asks for a note before tool calls, the way Codex's base
// instructions ask for a "preamble": that note comes back as a message with
// phase commentary.
const chatInstructions = "你是 kcodex，一个编程助手。回答只用一句话。需要看文件时调用 read_file，" +
	"要看的文件一次全要齐。调用工具之前，先用一句话告诉用户你要看什么。"

// runDebugChat holds a conversation of several turns, one per argument. A
// turn starts with the user's message and ends with the model's answer; in
// between, the model may call tools once (the loop that keeps going comes
// later). Every item goes into one history, which only grows at the end,
// and every request sends all of it.
func runDebugChat(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug chat", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	reasoningContext := fs.String("c", "", "reasoning.context: current_turn or all_turns (empty: the model's default)")
	verbose := fs.Bool("v", false, "also print the full JSON of every request and reply")
	x := fs.String("x", "", "after the last turn, send its request again, changed: "+experimentNames()+", or all")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	experiments, err := pickExperiments(*x)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	turns := fs.Args()
	if len(turns) == 0 {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	var trace io.Writer
	if *verbose {
		trace = stdout
	}
	m, err := connect(trace)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	root, err := os.OpenRoot(".") // read_file may only read below the working directory
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer root.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	c := &chat{m: m, out: stdout, name: *name,
		reasoning: codexapi.Reasoning{Effort: *effort, Context: *reasoningContext}}
	var h history.History
	h.Record(codexapi.DeveloperMessage(chatInstructions))
	for i, prompt := range turns {
		fmt.Fprintf(stdout, "── turn %d ──\n", i+1)
		h.Record(codexapi.UserMessage(prompt)) // a user message starts a turn
		reply, err := c.ask(ctx, &h)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		if calls := reply.FunctionCalls(); len(calls) > 0 {
			for _, call := range calls {
				out := runTool(root, call)
				fmt.Fprintf(stdout, "run %s %s → %s\n", call.Name, call.Arguments, summarize(out))
				h.Record(codexapi.FunctionCallOutput(call.CallID, out))
			}
			if reply, err = c.ask(ctx, &h); err != nil {
				fmt.Fprintln(stderr, "kcodex:", err)
				return 1
			}
			if len(reply.FunctionCalls()) > 0 {
				// These calls have no results yet; the next turn's request
				// would be rejected. Keeping on is the agent loop's job.
				fmt.Fprintln(stdout, "(the model wants more tools: the loop that keeps going comes later)")
				return 1
			}
		}
		fmt.Fprintln(stdout, "answer:", reply.FinalAnswer())
	}
	for _, e := range experiments {
		if err := c.try(ctx, e); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
	}
	return 0
}

// chat sends the requests of one conversation.
type chat struct {
	m         model.Model
	out       io.Writer
	name      string // the model's
	reasoning codexapi.Reasoning
	requests  int             // requests sent so far
	seen      int             // items the server has seen: the last request's input and its reply
	last      []codexapi.Item // the input of the last request
}

// ask sends the whole history as the next request and records every item
// of the reply, in the order it came.
func (c *chat) ask(ctx context.Context, h *history.History) (*codexapi.Response, error) {
	input := h.ForPrompt()
	c.requests++
	c.printRequest(input)
	reply, err := c.send(ctx, input, c.reasoning)
	if err != nil {
		return nil, err
	}
	printItems(c.out, fmt.Sprintf("← reply %d: %d items", c.requests, len(reply.Output)), reply.Output)
	printUsage(c.out, "", reply)
	h.Record(reply.Output...)
	c.seen = len(input) + len(reply.Output)
	c.last = input
	return reply, nil
}

func (c *chat) send(ctx context.Context, input []codexapi.Item, reasoning codexapi.Reasoning) (*codexapi.Response, error) {
	return complete(ctx, c.m, model.Prompt{
		Model:     c.name,
		Input:     input,
		Tools:     []codexapi.Tool{readFileTool},
		Reasoning: &reasoning,
	})
}

// printRequest lists the input of a request and marks with + the items the
// server has not seen yet. Everything else is the last request and its
// reply, as they were.
func (c *chat) printRequest(input []codexapi.Item) {
	fmt.Fprintf(c.out, "→ request %d: %d items, %d new\n", c.requests, len(input), len(input)-c.seen)
	for i, it := range input {
		mark := " "
		if i >= c.seen {
			mark = "+"
		}
		fmt.Fprintf(c.out, "  %s %-4s %s\n", mark, fmt.Sprintf("[%d]", i), describe(it))
	}
}

// printUsage prints what a request cost, which reasoning.context the model
// used, and the items the server dropped before the model saw the input.
func printUsage(w io.Writer, indent string, r *codexapi.Response) {
	if u := r.Usage; u != nil {
		fmt.Fprintf(w, "%susage: input %d (cached %d), output %d (reasoning %d)", indent,
			u.InputTokens, u.InputTokensDetails.CachedTokens,
			u.OutputTokens, u.OutputTokensDetails.ReasoningTokens)
	}
	if r.Reasoning != nil {
		fmt.Fprintf(w, ", reasoning.context %s", r.Reasoning.Context)
	}
	fmt.Fprintln(w)
	if len(r.InputTransformations) > 0 {
		var removed []string
		for _, tr := range r.InputTransformations {
			removed = append(removed, fmt.Sprintf("%s %s (%s)", tr.Type, shortID(tr.ID), tr.Reason))
		}
		fmt.Fprintf(w, "%sdropped by the server: %s\n", indent, strings.Join(removed, ", "))
	}
}

// An experiment changes a copy of the last request and sends it again. The
// history stays as it was, so each experiment starts from the same request.
type experiment struct {
	name, about string
	// change edits input and reasoning in place, or returns ok false when
	// the conversation has nothing to change.
	change func(input []codexapi.Item, reasoning *codexapi.Reasoning) (_ []codexapi.Item, ok bool)
}

var chatExperiments = []experiment{
	{"again", "the same request again", func(in []codexapi.Item, _ *codexapi.Reasoning) ([]codexapi.Item, bool) {
		return in, true
	}},
	{"current-turn", "reasoning.context current_turn", func(in []codexapi.Item, r *codexapi.Reasoning) ([]codexapi.Item, bool) {
		r.Context = "current_turn"
		return in, true
	}},
	{"edit-output", "one line added to the first tool result", func(in []codexapi.Item, _ *codexapi.Reasoning) ([]codexapi.Item, bool) {
		for i := range in {
			if in[i].Type == "function_call_output" {
				in[i].Output += "\n// edited after it was sent\n"
				return in, true
			}
		}
		return in, false
	}},
	{"swap-phase", "the commentary sent as final_answer", func(in []codexapi.Item, _ *codexapi.Reasoning) ([]codexapi.Item, bool) {
		ok := false
		for i := range in {
			if in[i].Phase == "commentary" {
				in[i].Phase, ok = "final_answer", true
			}
		}
		return in, ok
	}},
	{"drop-phase", "no phase on any message", func(in []codexapi.Item, _ *codexapi.Reasoning) ([]codexapi.Item, bool) {
		for i := range in {
			in[i].Phase = ""
		}
		return in, true
	}},
	{"qa-only", "only the questions and the answers", func(in []codexapi.Item, _ *codexapi.Reasoning) ([]codexapi.Item, bool) {
		var kept []codexapi.Item
		for _, it := range in {
			if it.Type == "message" && (it.Role != "assistant" || it.IsFinalAnswer()) {
				kept = append(kept, it)
			}
		}
		return kept, len(kept) < len(in)
	}},
	{"no-history", "only the instructions and the last question", func(in []codexapi.Item, _ *codexapi.Reasoning) ([]codexapi.Item, bool) {
		return []codexapi.Item{in[0], in[len(in)-1]}, true
	}},
}

func experimentNames() string {
	var names []string
	for _, e := range chatExperiments {
		names = append(names, e.name)
	}
	return strings.Join(names, ", ")
}

// pickExperiments turns "again,edit-output" or "all" into experiments.
func pickExperiments(list string) ([]experiment, error) {
	if list == "" {
		return nil, nil
	}
	if list == "all" {
		return chatExperiments, nil
	}
	var picked []experiment
next:
	for _, name := range strings.Split(list, ",") {
		for _, e := range chatExperiments {
			if e.name == name {
				picked = append(picked, e)
				continue next
			}
		}
		return nil, fmt.Errorf("unknown experiment %q (have %s)", name, experimentNames())
	}
	return picked, nil
}

// try sends the last request again, changed by e, and prints what the
// server made of it: tokens, cached tokens, dropped items, and what the
// model did.
func (c *chat) try(ctx context.Context, e experiment) error {
	reasoning := c.reasoning
	input := slices.Clone(c.last) // the history's copy: changing it changes nothing else
	input, ok := e.change(input, &reasoning)
	if !ok {
		fmt.Fprintf(c.out, "experiment %s: nothing to change\n", e.name)
		return nil
	}
	reply, err := c.send(ctx, input, reasoning)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "experiment %s: %s, %d items\n", e.name, e.about, len(input))
	printUsage(c.out, "    ", reply)
	if calls := reply.FunctionCalls(); len(calls) > 0 {
		fmt.Fprintf(c.out, "    the model calls %d tools again instead of answering\n", len(calls))
	} else {
		fmt.Fprintf(c.out, "    answer: %s\n", preview(reply.FinalAnswer(), 40))
	}
	return nil
}
