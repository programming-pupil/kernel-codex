package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/history"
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
	model := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	reasoningContext := fs.String("c", "", "reasoning.context: current_turn or all_turns (empty: the model's default)")
	verbose := fs.Bool("v", false, "also print the full JSON of every request and reply")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	turns := fs.Args()
	if len(turns) == 0 {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	client, err := clientFromEnv()
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if *verbose {
		client.Trace = stdout
	}
	root, err := os.OpenRoot(".") // read_file may only read below the working directory
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer root.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	c := &chat{client: client, out: stdout, model: *model,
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
	return 0
}

// chat sends the requests of one conversation.
type chat struct {
	client    *codexapi.Client
	out       io.Writer
	model     string
	reasoning codexapi.Reasoning
	requests  int // requests sent so far
	seen      int // items the server has seen: the last request's input and its reply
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
	printUsage(c.out, reply)
	h.Record(reply.Output...)
	c.seen = len(input) + len(reply.Output)
	return reply, nil
}

func (c *chat) send(ctx context.Context, input []codexapi.Item, reasoning codexapi.Reasoning) (*codexapi.Response, error) {
	return c.client.Create(ctx, codexapi.ResponsesRequest{
		Model:     c.model,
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
func printUsage(w io.Writer, r *codexapi.Response) {
	if u := r.Usage; u != nil {
		fmt.Fprintf(w, "usage: input %d (cached %d), output %d (reasoning %d)",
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
		fmt.Fprintln(w, "dropped by the server:", strings.Join(removed, ", "))
	}
}
