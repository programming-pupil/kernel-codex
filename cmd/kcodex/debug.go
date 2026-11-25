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
)

const (
	defaultModel        = "gpt-6-luna"
	defaultInstructions = "你是 kcodex，一个编程助手。回答只用一句话。"
)

const debugUsage = `Usage:
  kcodex debug responses [-m model] [-d instructions] PROMPT
      call the model once; print the request sent and the reply received
  kcodex debug capture [-addr host:port] [-o dir]
      pretend to be the Responses API; print every request that comes in

The key is read from OPENAI_API_KEY. Requests go to OPENAI_BASE_URL if it is
set (everything up to and including /v1), otherwise to the OpenAI API.
`

// runDebug handles "kcodex debug …", tools for looking inside kcodex.
// Codex has a "codex debug" command too (cli/src/main.rs).
func runDebug(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) > 0 && args[0] == "responses":
		return runDebugResponses(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "capture":
		return runDebugCapture(args[1:], stdout, stderr)
	}
	fmt.Fprint(stderr, debugUsage)
	return 2
}

// runDebugResponses makes one call to the model and shows both sides of it.
func runDebugResponses(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug responses", flag.ContinueOnError)
	fs.SetOutput(stderr)
	model := fs.String("m", defaultModel, "model")
	instructions := fs.String("d", defaultInstructions, "developer instructions")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		fmt.Fprintln(stderr, "kcodex: OPENAI_API_KEY is not set")
		return 1
	}
	baseURL := os.Getenv("OPENAI_BASE_URL")
	if baseURL == "" {
		baseURL = codexapi.DefaultBaseURL
	}

	// One request: the program's rules first, then what the user typed.
	client := &codexapi.Client{BaseURL: baseURL, APIKey: key, Trace: stdout}
	req := codexapi.ResponsesRequest{
		Model: *model,
		Input: []codexapi.Item{
			codexapi.DeveloperMessage(*instructions),
			codexapi.UserMessage(prompt),
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	resp, err := client.Create(ctx, req)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}

	fmt.Fprintln(stdout, "answer:", resp.OutputText())
	if u := resp.Usage; u != nil {
		fmt.Fprintf(stdout, "usage: input %d (cached %d), output %d (reasoning %d)\n",
			u.InputTokens, u.InputTokensDetails.CachedTokens,
			u.OutputTokens, u.OutputTokensDetails.ReasoningTokens)
	}
	return 0
}
