package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/websearch"
)

const callInstructions = "你是 kcodex，一个编程助手。回答只用一句话。需要看文件时调用 read_file，要看的文件一次全要齐。"

// runDebugCall walks through one function call: ask, let the model ask for
// tools, run them, send the results back paired by call_id, ask again.
// The loop that keeps going until the model stops calling tools comes later.
func runDebugCall(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug call", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	verbose := fs.Bool("v", false, "also print the full JSON of every request and reply")
	experiment := fs.String("x", "", "break request 2 on purpose: drop-output, orphan-output, drop-reasoning or steer-between")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch *experiment {
	case "", "drop-output", "orphan-output", "drop-reasoning", "steer-between":
	default:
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
	// read_file may only read below the working directory.
	root, err := os.OpenRoot(".")
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer root.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Request 1: the question, plus the description of read_file.
	p := model.Prompt{
		Model:     *name,
		Input:     []codexapi.Item{codexapi.DeveloperMessage(callInstructions), codexapi.UserMessage(prompt)},
		Tools:     []codexapi.Tool{readFileTool},
		Reasoning: &codexapi.Reasoning{Effort: *effort},
	}
	printItems(stdout, fmt.Sprintf("→ request 1: %d input items, tool read_file", len(p.Input)), p.Input)
	first, err := complete(ctx, m, p)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	printItems(stdout, fmt.Sprintf("← reply 1: %d output items", len(first.Output)), first.Output)
	calls := first.FunctionCalls()
	if len(calls) == 0 {
		printAnswer(stdout, first)
		return 0
	}

	// Request 2 = request 1's input
	//           + reply 1's output items, all of them, in the order they came
	//           + one function_call_output per call, with the call's call_id.
	p.Input = append(p.Input, first.Output...)
	for _, c := range calls {
		out := runTool(root, c)
		fmt.Fprintf(stdout, "run %s %s → %s\n", c.Name, c.Arguments, summarize(out))
		p.Input = append(p.Input, codexapi.FunctionCallOutput(c.CallID, out))
	}
	switch *experiment {
	case "drop-output": // a call without its result
		p.Input = withoutOutput(p.Input, calls[0].CallID)
		fmt.Fprintf(stdout, "experiment: left out the result of %s\n", shortID(calls[0].CallID))
	case "orphan-output": // a result without its call
		p.Input = append(p.Input, codexapi.FunctionCallOutput("call_nobody_made_this", "?"))
		fmt.Fprintln(stdout, "experiment: added a result for call_nobody_made_this")
	case "steer-between": // Lesson 12: what the user said, written in as it came
		p.Input = withUserBefore(p.Input, calls[0].CallID, steerBetween)
		fmt.Fprintf(stdout, "experiment: put a user message between %s and its result\n", shortID(calls[0].CallID))
	}
	printItems(stdout, fmt.Sprintf("→ request 2: %d input items", len(p.Input)), p.Input)
	second, err := complete(ctx, m, p)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	printItems(stdout, fmt.Sprintf("← reply 2: %d output items", len(second.Output)), second.Output)
	if len(second.FunctionCalls()) > 0 {
		fmt.Fprintln(stdout, "(the model wants more tools: the loop that keeps going comes later)")
	}
	printAnswer(stdout, first, second)

	if *experiment == "drop-reasoning" {
		// The same request 2 again, minus the reasoning items. Same reply 1,
		// so any difference in input tokens is the reasoning left behind.
		p.Input = withoutReasoning(p.Input)
		printItems(stdout, fmt.Sprintf("→ request 2 without reasoning: %d input items", len(p.Input)), p.Input)
		again, err := complete(ctx, m, p)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		fmt.Fprintf(stdout, "input tokens: %d with reasoning, %d without\n",
			inputTokens(second), inputTokens(again))
	}
	return 0
}

func withoutOutput(items []codexapi.Item, callID string) []codexapi.Item {
	var kept []codexapi.Item
	for _, it := range items {
		if it.IsToolOutput() && it.CallID == callID {
			continue
		}
		kept = append(kept, it)
	}
	return kept
}

// steerBetween is what -x steer-between puts between a call and its result:
// something the user said while the tool ran.
const steerBetween = "插一句：回答不超过 10 个字。"

// withUserBefore puts a user message with text right before the result of
// call callID: between the call and its result, where a message written
// into the history the moment it came would land, while the tool ran.
func withUserBefore(items []codexapi.Item, callID, text string) []codexapi.Item {
	var out []codexapi.Item
	for _, it := range items {
		if it.IsToolOutput() && it.CallID == callID {
			out = append(out, codexapi.UserMessage(text))
		}
		out = append(out, it)
	}
	return out
}

func withoutReasoning(items []codexapi.Item) []codexapi.Item {
	var kept []codexapi.Item
	for _, it := range items {
		if it.Type != "reasoning" {
			kept = append(kept, it)
		}
	}
	return kept
}

// summarize shows an error result in full and a file by its size.
func summarize(out string) string {
	if strings.HasPrefix(out, "error:") {
		return out
	}
	return fmt.Sprintf("%d bytes", len(out))
}

// printItems prints one line per item: what kind it is and what it holds.
func printItems(w io.Writer, title string, items []codexapi.Item) {
	fmt.Fprintln(w, title)
	for i, it := range items {
		fmt.Fprintf(w, "    [%d] %s\n", i, describe(it))
	}
}

func describe(it codexapi.Item) string {
	switch it.Type {
	case "message":
		role := it.Role
		if it.Phase != "" {
			role += " " + it.Phase
		}
		var text string
		if len(it.Content) > 0 {
			text = it.Content[0].Text
		}
		return fmt.Sprintf("%-21s %-25s %q", "message", role, preview(text, 30))
	case "reasoning":
		s := fmt.Sprintf("%-21s encrypted_content %d chars", "reasoning", len(it.EncryptedContent))
		if n := len(it.Summary); n > 0 { // Lesson 24
			s += fmt.Sprintf(", summary %s", plural(n, "part"))
		}
		return s
	case "function_call":
		if what, ok := webRun(it); ok { // Lesson 64
			return fmt.Sprintf("%-21s %-9s %-34s %s", "function_call", it.QualifiedName(), what, shortID(it.CallID))
		}
		return fmt.Sprintf("%-21s %-9s %-34s %s", "function_call", it.Name, it.Arguments, shortID(it.CallID))
	case "function_call_output":
		if it.IsContextOutput() { // Lesson 82
			return fmt.Sprintf("%-21s %-44s %s", "function_call_output", resultSize(it), it.QualifiedName()+", no call")
		}
		return fmt.Sprintf("%-21s %-44s %s", "function_call_output", resultSize(it), shortID(it.CallID))
	case "custom_tool_call": // Lesson 56
		return fmt.Sprintf("%-21s %-9s %-34s %s", "custom_tool_call", it.Name, plural(len(it.Input), "byte"), shortID(it.CallID))
	case "custom_tool_call_output":
		return fmt.Sprintf("%-23s %-42s %s", "custom_tool_call_output", resultSize(it), shortID(it.CallID))
	case "tool_search_call": // Lesson 65
		return fmt.Sprintf("%-21s %-44s %s", "tool_search_call", searchedFor(it), shortID(it.CallID))
	case "tool_search_output":
		return fmt.Sprintf("%-21s %-44s %s", "tool_search_output", it.Result(), shortID(it.CallID))
	case "web_search_call": // Lesson 63
		return fmt.Sprintf("%-21s %s", "web_search_call", websearch.Describe(it))
	}
	return it.Type
}

// resultSize says how big a call's result is, and what the pictures in it
// are (Lesson 59).
func resultSize(it codexapi.Item) string {
	n, pictures := len(it.Output), ""
	for _, p := range it.OutputParts {
		n += len(p.Text)
		if p.Type == "input_image" {
			pictures += ", " + images.Describe(p.ImageURL)
		}
	}
	return fmt.Sprintf("%d bytes%s", n, pictures)
}

// shortID keeps the start of a call_id: enough to see which call and which
// output belong together.
func shortID(id string) string {
	if len(id) <= 13 {
		return id
	}
	return id[:13] + "…"
}

func preview(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func printAnswer(w io.Writer, replies ...*codexapi.Response) {
	last := replies[len(replies)-1]
	fmt.Fprintln(w, "answer:", last.FinalAnswer())
	for i, r := range replies {
		if u := r.Usage; u != nil {
			fmt.Fprintf(w, "usage %d: input %d (cached %d), output %d (reasoning %d)\n", i+1,
				u.InputTokens, u.InputTokensDetails.CachedTokens,
				u.OutputTokens, u.OutputTokensDetails.ReasoningTokens)
		}
	}
}

func inputTokens(r *codexapi.Response) int {
	if r.Usage == nil {
		return 0
	}
	return r.Usage.InputTokens
}
