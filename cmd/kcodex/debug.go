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
	"github.com/programming-pupil/kernel-codex/httpclient"
	"github.com/programming-pupil/kernel-codex/model"
)

const (
	defaultModel        = "gpt-6-luna"
	defaultInstructions = "你是 kcodex，一个编程助手。回答只用一句话。"
)

const debugUsage = `Usage:
  kcodex debug responses [-m model] [-d instructions] PROMPT
      call the model once; print the request sent and the reply received
  kcodex debug call [-m model] [-e effort] [-v] [-x experiment] PROMPT
      one function call: the model asks for files, kcodex reads them and
      sends the results back paired by call_id, then the model answers;
      -x drop-output | orphan-output | drop-reasoning breaks request 2;
      -x steer-between puts a user message between a call and its result
  kcodex debug chat [-m model] [-e effort] [-c context] [-v] [-x experiments] TURN...
      a conversation, one argument per turn: the history only grows at the
      end and every request sends all of it; -c sets reasoning.context;
      -x again,current-turn,edit-output,… (or all) sends the last request
      again, changed, and compares
  kcodex debug events [-m model] [-e effort] [-s summary] [-lite] [-raw file] PROMPT
      one request through the model interface: print each event the moment
      it arrives, the text and arguments of the deltas as they come;
      -s asks for a summary of the reasoning; -lite sends it the Responses
      Lite way (the tool in the input, the Lite header);
      -raw saves the request and the raw reply (server-sent events)
  kcodex debug turn [-m model] [-e effort] [-v] [-x reverse-tools] PROMPT
      one turn of the agent loop: send, run the tools the model calls, send
      the results back, and again, until the model asks for nothing more;
      -x reverse-tools then sends the last request three times more: as it
      was, with the tools reversed, reversed again; compare the cached tokens
  kcodex debug pipeline [-m model] [-e effort] [-mode streaming|after-complete] [-serial] [-delay d] PROMPT
      one turn on a timeline: when each call starts and ends, against when
      the reply comes in; -mode after-complete starts calls once the reply
      is whole; -serial runs every call alone; -delay makes every call slow
  kcodex debug preempt [-m model] [-e effort] [-mode streaming|after-complete] [-instant=false] [-after d] PROMPT STEER
      one turn on a timeline, with STEER steered into it -after the turn
      starts (2s), while the model is still writing: the turn stops waiting
      for the reply on its way, keeps what came in (-mode streaming) or
      nothing (after-complete), and the next request carries STEER at once;
      -instant=false lets STEER wait for the reply instead
  kcodex debug queue [-m model] [-e effort] [-with] [-allow models] [-x busy|interrupt|steer|beside] PROMPT...
      a session seen from the client's side, one turn per argument: what
      goes into the submission queue, what the loop answers, and each event
      with the id it carries; an argument that starts with ! is a command
      the user runs, without the model, as with Codex's !: what it did goes
      into the history, for the model to read in the next turn; one that
      starts with / changes a setting for the turns after it: "/model M",
      "/effort E" ("/effort": none), "/approval A", "/cwd DIR" ("/cwd": the
      process's), those in a row in one change, or, with -with, with the
      prompt after them; -allow m1,m2 refuses a change to any other model;
      each request then says what it asked for; -x busy submits each
      prompt, not command, again while its turn is running;
      -x interrupt interrupts the first prompt or command once it has
      started: its first request is out, or the command is running;
      -x steer steers the prompts after the first into its turn, once its
      first request is out; -x beside submits the ! commands right after
      the first prompt then: they run beside its turn, and what they did
      goes into its next request
  kcodex debug retry [-m model] [-e effort] [-mode streaming|after-complete] [-fault list] [-idle d] [-max n] [-after d] PROMPT [STEER]
      one turn on a timeline, its requests spoiled on purpose on the way
      to the server, one fault per request, in order: ok passes it, cut:K
      ends the reply after K items (cut:call after the first call), stall:K
      stops it there until the idle timeout (-idle), eof hangs up before
      the reply, 429 is rate limited (429:30s with a Retry-After), 500 a
      server error, offline the server not reachable; what failed is sent
      again (-max times, the network waited for without counting), built
      afresh from the history; STEER is steered in -after the turn starts
      (2s), and cuts a wait short
  kcodex debug capture [-addr host:port] [-o dir]
      pretend to be the Responses API; print every request that comes in
  kcodex debug config [-p profile] [-c key=value]...
      the config layers, lowest precedence first, and each value in force
      with the layer it comes from
  kcodex debug models [-json] [-p profile] [-c key=value]... [MODEL]
      the model catalog in force, one model a line; with MODEL, the entry
      it finds for MODEL, the config's overrides applied
  kcodex debug providers [-p profile] [-c key=value]...
      the providers exec may send its requests to, the one model_provider
      picks marked *: where each sends, the variable its key is read from;
      no key, nor any header's or query parameter's value
  kcodex debug http [-p profile] [-c key=value]... [URL]...
      how requests go out: the proxy variables set, the certificates a
      server's must chain to, and for each URL (else each provider's
      address) the proxy a request goes through, or direct, and why;
      nothing is sent
  kcodex debug env [-p profile] [-c key=value]...
      the variables a command the model runs sees, where each comes from,
      and those of this shell it does not see, and why: what
      shell_environment_policy comes to; names only, no value
  kcodex debug asked [-f FILE] [-p profile] [-c key=value]... [-resume SESSION] COMMAND...
      whether you are asked before the model's COMMAND runs here, and what
      in it is not known to only look; with -resume, also what of it you never
      said in SESSION, and where the model read it; it does not run
  kcodex debug access [-list | -f FILE] [-permission-profile NAME] [-p profile] [-c key=value]... [PATH]...
      what may be read and written here, by the permissions that hold, or the
      table in FILE: each line, and who wrote it where; for each PATH, and by
      which line; -list: the profiles there are
  kcodex debug sandbox [-as look|agreed|whole] [-rules] [-f FILE] [-permission-profile NAME] [-p profile] [-c key=value]... [--] [COMMAND...]
      run a command of yours in the sandbox the model's run in here, and say
      what it was kept from; -rules: what the system is told, and why
  kcodex debug tools [-json] [-yolo] [-p profile] [-c key=value]... [MODEL]
      the tools kcodex exec gives MODEL, as its requests describe them,
      with the bytes each takes; nothing is sent
  kcodex debug prompt-input [-blocks] [-resume SESSION] [-i file]... [-m model] [-yolo] [-p profile] [-c key=value]... [PROMPT]
      what the model would read if kcodex exec ran here with PROMPT: the
      input of its first request, as JSON; -blocks: as a table, with who
      put each item there and its size; nothing is sent
  kcodex debug cache [-dry] [-yolo] [-m model] [-e effort] [-p profile] [-c key=value]... PROMPT|/SETTING...
      a session, a turn for each PROMPT: what the server reads of each
      request from its prompt cache, what the input is billed as, and where
      a request stops being what the one before it was; -dry: nothing is sent;
      a SETTING is one of debug queue's, or "/permissions NAME"
  kcodex debug tokens [-dry] [-yolo] [-m model] [-e effort] [-p profile] [-c key=value]... PROMPT|/SETTING...
      a session, a turn for each PROMPT: how many tokens each request is said
      to have before it goes, and how many it had; -dry: nothing is sent
  kcodex debug compare [-send N] [-v] [-keep DIR] [-requests] [-yolo] [-m model] [-e effort] [-p profile] [-c key=value]... FILE
      whether other words for what kcodex tells the model do better, on the
      tasks in FILE, or whether it could as well be luck; without -send it
      says how many requests that takes, and sends none; -need FROM,TO: how
      many it takes to see a gain that big
  kcodex debug tool-search [-n limit] [-v] FILE [QUERY]...
      what the model finds with tool_search among the tools in FILE, for
      each QUERY; without one, what it is told of them; nothing is sent
  kcodex debug schema [-budget n] [-v] FILE
      what a tool's schema written elsewhere (FILE, or each tool's in an
      MCP tools/list) becomes before it is sent: its size as written,
      normalized, after each pass of compacting it, and the schema sent
      (-v: what each step changed)

The debug commands that talk to the model read the key from OPENAI_API_KEY,
and send to OPENAI_BASE_URL if it is set (everything up to and including
/v1), otherwise to the OpenAI API. Only exec goes by model_provider.
`

// runDebug handles "kcodex debug …", tools for looking inside kcodex.
// Codex has a "codex debug" command too (cli/src/main.rs).
func runDebug(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) > 0 && args[0] == "responses":
		return runDebugResponses(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "call":
		return runDebugCall(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "chat":
		return runDebugChat(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "events":
		return runDebugEvents(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "turn":
		return runDebugTurn(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "pipeline":
		return runDebugPipeline(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "preempt":
		return runDebugPreempt(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "queue":
		return runDebugQueue(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "retry":
		return runDebugRetry(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "capture":
		return runDebugCapture(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "config":
		return runDebugConfig(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "models":
		return runDebugModels(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "providers":
		return runDebugProviders(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "http":
		return runDebugHTTP(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "env":
		return runDebugEnv(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "asked":
		return runDebugAsked(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "access":
		return runDebugAccess(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "sandbox":
		return runDebugSandbox(args[1:], os.Stdin, stdout, stderr)
	case len(args) > 0 && args[0] == "tools":
		return runDebugTools(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "prompt-input":
		return runDebugPromptInput(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "cache":
		return runDebugCache(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "tokens":
		return runDebugTokens(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "compare":
		return runDebugCompare(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "tool-search":
		return runDebugToolSearch(args[1:], stdout, stderr)
	case len(args) > 0 && args[0] == "schema":
		return runDebugSchema(args[1:], stdout, stderr)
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
	client, err := clientFromEnv()
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	client.Trace = stdout

	// One request: the program's rules first, then what the user typed.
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

// connect makes the model the debug commands talk to: the Responses API,
// streamed, with the key and the address from the environment. trace, if
// not nil, gets the JSON of every request and the raw reply. Tests swap
// connect for a fake model (modeltest), so they need no network and no key.
var connect = func(trace io.Writer) (model.Model, error) {
	client, err := clientFromEnv()
	if err != nil {
		return nil, err
	}
	client.Trace = trace
	return model.Streaming{Client: client}, nil
}

// complete sends a prompt and reads the whole reply. The engine sees the
// model only through m: it does not know whether a server or a test
// script is answering.
func complete(ctx context.Context, m model.Model, p model.Prompt) (*codexapi.Response, error) {
	s, err := m.Stream(ctx, p)
	if err != nil {
		return nil, err
	}
	return model.Collect(s)
}

// clientFromEnv builds a client from OPENAI_API_KEY and OPENAI_BASE_URL,
// on a client from httpClients (Lesson 29).
func clientFromEnv() (*codexapi.Client, error) {
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		return nil, errors.New("OPENAI_API_KEY is not set")
	}
	baseURL := os.Getenv("OPENAI_BASE_URL")
	if baseURL == "" {
		baseURL = codexapi.DefaultBaseURL
	}
	f, err := httpClients(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	return &codexapi.Client{BaseURL: baseURL, APIKey: key, HTTP: f.Client(httpclient.Options{})}, nil
}
