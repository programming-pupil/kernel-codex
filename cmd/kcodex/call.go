package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

const callInstructions = "你是 kcodex，一个编程助手。回答只用一句话。需要看文件时调用 read_file，要看的文件一次全要齐。"

// readFileTool is the one tool of lesson 2. The model only sees this
// description; the program does the reading (runTool).
var readFileTool = codexapi.FunctionTool("read_file", "读取工作目录里的一个文本文件，返回全文。",
	json.RawMessage(`{"type":"object","properties":{"path":{"type":"string",`+
		`"description":"相对工作目录的路径，比如 go.mod"}},"required":["path"],"additionalProperties":false}`))

// runDebugCall walks through one function call: ask, let the model ask for
// tools, run them, send the results back paired by call_id, ask again.
// The loop that keeps going until the model stops calling tools comes later.
func runDebugCall(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug call", flag.ContinueOnError)
	fs.SetOutput(stderr)
	model := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "high", "reasoning effort")
	verbose := fs.Bool("v", false, "also print the full JSON of every request and reply")
	experiment := fs.String("x", "", "break request 2 on purpose: drop-output, orphan-output or drop-reasoning")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch *experiment {
	case "", "drop-output", "orphan-output", "drop-reasoning":
	default:
		fmt.Fprintf(stderr, "kcodex: unknown experiment %q\n", *experiment)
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
	if *verbose {
		client.Trace = stdout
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
	req := codexapi.ResponsesRequest{
		Model:     *model,
		Input:     []codexapi.Item{codexapi.DeveloperMessage(callInstructions), codexapi.UserMessage(prompt)},
		Tools:     []codexapi.Tool{readFileTool},
		Reasoning: &codexapi.Reasoning{Effort: *effort},
	}
	printItems(stdout, fmt.Sprintf("→ request 1: %d input items, tool read_file", len(req.Input)), req.Input)
	first, err := client.Create(ctx, req)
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
	req.Input = append(req.Input, first.Output...)
	for _, c := range calls {
		out := runTool(root, c)
		fmt.Fprintf(stdout, "run %s %s → %s\n", c.Name, c.Arguments, summarize(out))
		req.Input = append(req.Input, codexapi.FunctionCallOutput(c.CallID, out))
	}
	switch *experiment {
	case "drop-output": // a call without its result
		req.Input = withoutOutput(req.Input, calls[0].CallID)
		fmt.Fprintf(stdout, "experiment: left out the result of %s\n", shortID(calls[0].CallID))
	case "orphan-output": // a result without its call
		req.Input = append(req.Input, codexapi.FunctionCallOutput("call_nobody_made_this", "?"))
		fmt.Fprintln(stdout, "experiment: added a result for call_nobody_made_this")
	}
	printItems(stdout, fmt.Sprintf("→ request 2: %d input items", len(req.Input)), req.Input)
	second, err := client.Create(ctx, req)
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
		req.Input = withoutReasoning(req.Input)
		printItems(stdout, fmt.Sprintf("→ request 2 without reasoning: %d input items", len(req.Input)), req.Input)
		again, err := client.Create(ctx, req)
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
		if it.Type == "function_call_output" && it.CallID == callID {
			continue
		}
		kept = append(kept, it)
	}
	return kept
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

// runTool runs one function call. It always returns a result, errors
// included, because every call needs exactly one function_call_output: a
// missing one makes the next request fail with 400.
func runTool(root *os.Root, call codexapi.Item) string {
	switch call.Name {
	case "read_file":
		var args struct {
			Path string `json:"path"`
		}
		// Arguments is JSON inside a string, written by the model.
		if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
			return "error: arguments are not valid JSON: " + err.Error()
		}
		data, err := root.ReadFile(args.Path) // refuses paths that leave the root
		if err != nil {
			return "error: " + err.Error()
		}
		return string(data)
	}
	return "error: unknown tool " + call.Name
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
		return fmt.Sprintf("%-21s encrypted_content %d chars", "reasoning", len(it.EncryptedContent))
	case "function_call":
		return fmt.Sprintf("%-21s %-9s %-34s %s", "function_call", it.Name, it.Arguments, shortID(it.CallID))
	case "function_call_output":
		return fmt.Sprintf("%-21s %-44s %s", "function_call_output", fmt.Sprintf("%d bytes", len(it.Output)), shortID(it.CallID))
	}
	return it.Type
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
