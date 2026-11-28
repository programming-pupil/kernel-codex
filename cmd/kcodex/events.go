package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// runDebugEvents sends one prompt through the model interface and prints
// every event the moment Recv returns it, with the time since the request
// went out. It runs no tools: it shows what the engine gets from a model.
func runDebugEvents(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug events", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	client, err := clientFromEnv()
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	m := model.Responses{Client: client}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	p := model.Prompt{
		Model:     *name,
		Input:     []codexapi.Item{codexapi.DeveloperMessage(chatInstructions), codexapi.UserMessage(prompt)},
		Tools:     []codexapi.Tool{readFileTool},
		Reasoning: &codexapi.Reasoning{Effort: *effort},
	}
	fmt.Fprintf(stdout, "→ prompt: %s, %d input items, tool read_file\n", p.Model, len(p.Input))
	start := time.Now()
	s, err := m.Stream(ctx, p)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer s.Close()
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return 0
		}
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		fmt.Fprintf(stdout, "[%5.2fs] ← %s\n", time.Since(start).Seconds(), describeEvent(ev))
	}
}

// describeEvent prints one event on one line.
func describeEvent(ev codexapi.Event) string {
	switch ev := ev.(type) {
	case codexapi.Created:
		return fmt.Sprintf("%-17s %s", "created", shortID(ev.ResponseID))
	case codexapi.OutputItemDone:
		return fmt.Sprintf("%-17s %s", "output_item.done", describe(ev.Item))
	case codexapi.Completed:
		s := fmt.Sprintf("%-17s %s", "completed", shortID(ev.ResponseID))
		if u := ev.Usage; u != nil {
			s += fmt.Sprintf(", usage: input %d (cached %d), output %d (reasoning %d)",
				u.InputTokens, u.InputTokensDetails.CachedTokens,
				u.OutputTokens, u.OutputTokensDetails.ReasoningTokens)
		}
		return s
	}
	return fmt.Sprintf("%T", ev)
}
