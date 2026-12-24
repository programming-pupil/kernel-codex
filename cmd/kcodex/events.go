package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// runDebugEvents sends one prompt through the model interface and prints
// every event the moment Recv returns it, with the time since the request
// went out. The deltas print their text as it comes, under the item they
// belong to. It runs no tools: it shows what the engine gets from a model.
//
// Lesson 24: -s asks for a summary of the reasoning; its pieces print as
// the text's do, under the reasoning item they belong to.
//
// Lesson 25: -lite sends the request the Responses Lite way, as the
// catalog has it for most models: the tool in an additional_tools item at
// the head of the input, parallel_tool_calls false, reasoning.context
// all_turns, and the Lite header, which -raw shows on its first line.
func runDebugEvents(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug events", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	summary := fs.String("s", "", "reasoning summary: auto, concise, detailed; none if empty")
	lite := fs.Bool("lite", false, "send the request the Responses Lite way")
	raw := fs.String("raw", "", "also save the request and the raw reply to this file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	var trace io.Writer
	if *raw != "" {
		f, err := os.Create(*raw)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		defer f.Close()
		trace = f
	}
	m, err := connect(trace)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	p := model.Prompt{
		Model:         *name,
		Input:         []codexapi.Item{codexapi.DeveloperMessage(chatInstructions), codexapi.UserMessage(prompt)},
		Tools:         []codexapi.Tool{readFileTool},
		Reasoning:     &codexapi.Reasoning{Effort: *effort, Summary: *summary},
		ResponsesLite: *lite,
	}
	way := ""
	if *lite {
		way = ", responses lite"
	}
	fmt.Fprintf(stdout, "→ prompt: %s, %d input items, tool read_file%s\n", p.Model, len(p.Input), way)
	start := time.Now()
	s, err := m.Stream(ctx, p)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer s.Close()
	d := &deltaPrinter{w: stdout}
	completed := false
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) && completed {
			return 0
		}
		if errors.Is(err, io.EOF) {
			err = model.ErrStreamClosed
		}
		if err != nil {
			d.endLine()
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		at := time.Since(start).Seconds()
		switch ev := ev.(type) {
		case codexapi.OutputTextDelta:
			d.add(ev.ItemID, ev.Delta, at)
			continue
		case codexapi.FunctionCallArgumentsDelta:
			d.add(ev.ItemID, ev.Delta, at)
			continue
		case codexapi.CustomToolCallInputDelta: // Lesson 56
			d.add(ev.ItemID, ev.Delta, at)
			continue
		case codexapi.ReasoningSummaryTextDelta:
			d.add(ev.ItemID, ev.Delta, at)
			continue
		case codexapi.ReasoningTextDelta:
			d.add(ev.ItemID, ev.Delta, at)
			continue
		case codexapi.Completed:
			completed = true
		}
		d.endLine()
		line := fmt.Sprintf("[%5.2fs] ← %s", at, describeEvent(ev))
		if done, ok := ev.(codexapi.OutputItemDone); ok {
			line += d.summary(done.Item.ID)
		}
		fmt.Fprintln(stdout, line)
	}
}

// deltaPrinter prints the deltas of an item on one line, as they come,
// and counts them.
type deltaPrinter struct {
	w      io.Writer
	open   bool // a line of deltas is being printed
	counts map[string]*deltaCount
}

type deltaCount struct {
	n           int
	first, last float64
}

func (d *deltaPrinter) add(itemID, delta string, at float64) {
	if !d.open {
		fmt.Fprint(d.w, "          ") // under the event, past its time
		d.open = true
	}
	fmt.Fprint(d.w, strings.ReplaceAll(delta, "\n", "↵"))
	if d.counts == nil {
		d.counts = map[string]*deltaCount{}
	}
	c := d.counts[itemID]
	if c == nil {
		c = &deltaCount{first: at}
		d.counts[itemID] = c
	}
	c.n++
	c.last = at
}

// endLine ends a line of deltas, if one is open.
func (d *deltaPrinter) endLine() {
	if d.open {
		fmt.Fprintln(d.w)
		d.open = false
	}
}

// summary says how many deltas built the item, and when they came.
func (d *deltaPrinter) summary(itemID string) string {
	c := d.counts[itemID]
	if c == nil {
		return ""
	}
	return fmt.Sprintf("  (%d deltas, %.2fs–%.2fs)", c.n, c.first, c.last)
}

// describeEvent prints one event on one line.
func describeEvent(ev codexapi.Event) string {
	switch ev := ev.(type) {
	case codexapi.ModelsETag: // Lesson 34
		return fmt.Sprintf("%-17s %s", "models etag", ev.ETag)
	case codexapi.ServerModel: // Lesson 36
		return fmt.Sprintf("%-17s %s", "server model", ev.Model)
	case codexapi.Created:
		return fmt.Sprintf("%-17s %s", "created", shortID(ev.ResponseID))
	case codexapi.OutputItemAdded:
		return fmt.Sprintf("%-17s %s", "output_item.added", describe(ev.Item))
	case codexapi.OutputItemDone:
		return fmt.Sprintf("%-17s %s", "output_item.done", describe(ev.Item))
	case codexapi.ReasoningSummaryPartAdded:
		return fmt.Sprintf("reasoning_summary_part.added %s, part %d", shortID(ev.ItemID), ev.SummaryIndex)
	case codexapi.ReasoningSummaryTextDone:
		return fmt.Sprintf("reasoning_summary_text.done %s, part %d, %d chars", shortID(ev.ItemID), ev.SummaryIndex, len([]rune(ev.Text)))
	case codexapi.Completed:
		s := fmt.Sprintf("%-17s %s", "completed", shortID(ev.ResponseID))
		if u := ev.Usage; u != nil {
			s += fmt.Sprintf(", usage: input %d (cached %d), output %d (reasoning %d)",
				u.InputTokens, u.InputTokensDetails.CachedTokens,
				u.OutputTokens, u.OutputTokensDetails.ReasoningTokens)
		}
		if ev.EndTurn != nil {
			s += fmt.Sprintf(", end_turn %v", *ev.EndTurn)
		}
		return s
	}
	return fmt.Sprintf("%T", ev)
}
