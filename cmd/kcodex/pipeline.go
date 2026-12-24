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
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 13: debug pipeline shows when each call of a turn starts and
// ends, against when the reply comes in.

// pipelineInstructions asks for the files at once when they do not depend
// on each other: the calls of one reply are what the pipeline runs.
const pipelineInstructions = "你是 kcodex，一个编程助手。回答只用一句话。需要看文件时调用 read_file。" +
	"几个文件互不相关时，在同一封回信里一起调用。"

// runDebugPipeline runs one turn and prints a timeline: when each request
// goes out, each item comes in, each call starts and ends, each reply is
// whole. -mode picks when calls start, -serial makes every call run alone,
// -delay makes every call slow.
func runDebugPipeline(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug pipeline", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	mode := fs.String("mode", "streaming", "streaming: a call starts as it comes in; after-complete: once the reply is whole")
	serial := fs.Bool("serial", false, "run every call alone, those that only read too")
	delay := fs.Duration("delay", 0, "make every call take at least this long, a stand-in for a slow tool")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	process, ok := processMode(*mode)
	if !ok {
		fmt.Fprintf(stderr, "kcodex: unknown mode %q\n", *mode)
		return 2
	}
	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	m, err := connect(nil)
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

	reg := builtinTools(root)
	cfg := engine.Config{
		Model:     m,
		ModelName: *name,
		Reasoning: &codexapi.Reasoning{Effort: *effort},
		Tools:     reg.Specs(),
		Process:   process,
		RunTool: func(ctx context.Context, call codexapi.Item) string {
			select {
			case <-time.After(*delay):
			case <-ctx.Done():
			}
			return reg.Run(ctx, call)
		},
	}
	if !*serial {
		cfg.Parallel = reg.Parallel
	}
	p := &pipelinePrinter{w: stdout, start: time.Now(), started: map[string]time.Time{}}
	cfg.Notify = p.print
	calls := "read_file and list_dir together"
	if *serial {
		calls = "one at a time"
	}
	fmt.Fprintf(stdout, "mode: %s, calls: %s, delay: %s\n", process, calls, *delay)
	var h history.History
	h.Record(codexapi.DeveloperMessage(pipelineInstructions))
	res, err := engine.RunTurn(ctx, cfg, &h, prompt)
	if err != nil {
		fmt.Fprintf(stderr, "kcodex: request %d: %v\n", res.Requests, err)
		return 1
	}
	fmt.Fprintf(stdout, "%s answer: %s\n", p.stamp(), res.LastMessage)
	return 0
}

// pipelinePrinter prints a turn's events, each with the time since the
// turn started.
type pipelinePrinter struct {
	w       io.Writer
	start   time.Time
	started map[string]time.Time // when each call started, by call_id
}

func (p *pipelinePrinter) stamp() string {
	return fmt.Sprintf("%6.2fs", time.Since(p.start).Seconds())
}

func (p *pipelinePrinter) print(ev engine.Event) {
	switch ev := ev.(type) {
	case engine.RequestSent:
		fmt.Fprintf(p.w, "%s request %d sent\n", p.stamp(), ev.N)
	case engine.ItemReceived:
		fmt.Fprintf(p.w, "%s   item  %s\n", p.stamp(), describeItem(ev.Item))
	case engine.ReplyReceived:
		fmt.Fprintf(p.w, "%s reply %d whole: %d items\n", p.stamp(), ev.N, len(ev.Reply.Output))
	case engine.ToolStarted:
		p.started[ev.Call.CallID] = time.Now()
		fmt.Fprintf(p.w, "%s   start %s\n", p.stamp(), describeItem(ev.Call))
	case engine.ToolDone:
		fmt.Fprintf(p.w, "%s   done  %s in %.2fs\n", p.stamp(), describeItem(ev.Call),
			time.Since(p.started[ev.Call.CallID]).Seconds())
	}
}

// describeItem says what an item is in a few words: a call by its tool
// and arguments.
func describeItem(it codexapi.Item) string {
	switch it.Type {
	case "tool_search_call": // Lesson 65
		return "tool_search " + searchedFor(it)
	case "function_call", "custom_tool_call":
		if what, ok := webRun(it); ok { // Lesson 64
			return it.QualifiedName() + " " + what
		}
		return it.Name + " " + arguments(it)
	case "message":
		return "message (" + it.Phase + ")"
	case "web_search_call": // Lesson 63
		return "web_search_call " + websearch.Describe(it)
	}
	return it.Type
}
