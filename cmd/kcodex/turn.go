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
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model"
)

// turnInstructions lets the model look at files as it goes. Unlike debug
// call's, it does not ask for every file at once: what to read next may
// depend on what the last file said, and the loop gives it as many rounds
// as it needs.
const turnInstructions = "你是 kcodex，一个编程助手。回答只用一句话。需要看文件时调用 read_file。" +
	"调用工具之前，先用一句话告诉用户你要看什么。"

// runDebugTurn runs one turn of the agent loop: kcodex sends the question,
// runs the tools the model calls, sends the results back, and again, until
// the model asks for nothing more. Each step is printed as it happens.
func runDebugTurn(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug turn", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	verbose := fs.Bool("v", false, "also print the full JSON of every request and reply")
	experiment := fs.String("x", "", "reverse-tools: after the turn, send its last request three times more: as it was, with the tools reversed, and reversed again")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *experiment != "" && *experiment != "reverse-tools" {
		fmt.Fprintf(stderr, "kcodex: unknown experiment %q\n", *experiment)
		return 2
	}
	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" {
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

	// The engine sets no cap on the rounds; this command stops a turn
	// that runs too long.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// One registry gives the engine both halves of every tool: the
	// descriptions to send and the code to run the calls.
	reg := builtinTools(root)
	var h history.History
	h.Record(codexapi.DeveloperMessage(turnInstructions))
	p := &turnPrinter{w: stdout}
	var last []codexapi.Item // the input of the last request
	reasoning := &codexapi.Reasoning{Effort: *effort}
	res, err := engine.RunTurn(ctx, engine.Config{
		Model:            m,
		ModelName:        *name,
		Reasoning:        reasoning,
		Tools:            reg.Specs(),
		RunCall:          reg.RunCall,
		FinishesOnCancel: reg.FinishesOnCancel, // Lesson 49
		Notify: func(ev engine.Event) {
			if sent, ok := ev.(engine.RequestSent); ok {
				last = sent.Input
			}
			p.print(ev)
		},
	}, &h, prompt)
	if err != nil {
		fmt.Fprintf(stderr, "kcodex: request %d: %v\n", res.Requests, err)
		return 1
	}
	fmt.Fprintln(stdout, "answer:", res.LastMessage)
	if *experiment == "reverse-tools" {
		if err := tryToolOrder(ctx, m, *name, reasoning, last, reg.Specs(), stdout); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
	}
	return 0
}

// tryToolOrder sends the turn's last request again, three times: as it
// was, with the list of tools reversed, and reversed once more. The input
// is the same every time; only the order of the tools changes, so a
// difference in cached tokens comes from that order alone. The third time
// shows the cache still works: it is the changed prefix that missed. A
// registry that ranged over a map would shuffle the tools like this on
// every request.
func tryToolOrder(ctx context.Context, m model.Model, name string, reasoning *codexapi.Reasoning,
	input []codexapi.Item, specs []codexapi.Tool, w io.Writer) error {
	reversed := slices.Clone(specs)
	slices.Reverse(reversed)
	for _, try := range []struct {
		label string
		tools []codexapi.Tool
	}{{"same order", specs}, {"tools reversed", reversed}, {"reversed again", reversed}} {
		reply, err := complete(ctx, m, model.Prompt{Model: name, Input: input, Tools: try.tools, Reasoning: reasoning})
		if err != nil {
			return err
		}
		var names []string
		for _, t := range try.tools {
			names = append(names, t.QualifiedNames()...)
		}
		var in, cached int
		if u := reply.Usage; u != nil {
			in, cached = u.InputTokens, u.InputTokensDetails.CachedTokens
		}
		fmt.Fprintf(w, "again, %s [%s]: input %d (cached %d)\n", try.label, strings.Join(names, " "), in, cached)
	}
	return nil
}

// turnPrinter prints a turn as the engine reports it. Items are numbered
// as the history numbers them, so you can see where each one lands: a
// reply and the results of its calls go at the end, and the next request
// sends everything up to there.
type turnPrinter struct {
	w    io.Writer
	next int // the number the next item gets
}

func (p *turnPrinter) print(ev engine.Event) {
	switch ev := ev.(type) {
	case engine.RequestSent:
		if ev.N == 1 {
			fmt.Fprintf(p.w, "→ request 1: [0]–[%d]\n", len(ev.Input)-1)
			for i, it := range ev.Input {
				fmt.Fprintf(p.w, "    [%d] %s\n", i, describe(it))
			}
		} else {
			fmt.Fprintf(p.w, "→ request %d: [0]–[%d], the history so far\n", ev.N, len(ev.Input)-1)
		}
		p.next = len(ev.Input)
	case engine.ReplyReceived:
		out := ev.Reply.Output
		fmt.Fprintf(p.w, "← reply %d: %s → %s\n", ev.N, p.span(len(out)), decision(ev))
		for _, it := range out {
			fmt.Fprintf(p.w, "    [%d] %s\n", p.next, describe(it))
			p.next++
		}
		if u := ev.Reply.Usage; u != nil {
			fmt.Fprintf(p.w, "    usage: input %d (cached %d), output %d (reasoning %d)\n",
				u.InputTokens, u.InputTokensDetails.CachedTokens,
				u.OutputTokens, u.OutputTokensDetails.ReasoningTokens)
		}
	case engine.ToolDone:
		fmt.Fprintf(p.w, "    [%d] run %s %s → %s\n", p.next, ev.Call.QualifiedName(), ev.Call.Arguments, summarize(ev.Output))
		p.next++
	}
}

// span names the numbers the next n items get.
func (p *turnPrinter) span(n int) string {
	switch n {
	case 0:
		return "no items"
	case 1:
		return fmt.Sprintf("[%d]", p.next)
	}
	return fmt.Sprintf("[%d]–[%d]", p.next, p.next+n-1)
}

// decision says what the turn does after a reply, and why.
func decision(ev engine.ReplyReceived) string {
	calls := len(ev.Reply.FunctionCalls())
	switch {
	case calls == 1:
		return fmt.Sprintf("1 tool call: run it, then send request %d", ev.N+1)
	case calls > 1:
		return fmt.Sprintf("%d tool calls: run them, then send request %d", calls, ev.N+1)
	case ev.FollowUp:
		return fmt.Sprintf("no tool call, but end_turn false: send request %d", ev.N+1)
	}
	return "no tool call: the turn is over"
}
