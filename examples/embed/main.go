// Command embed is a Go program with kcodex inside it, the way any other
// program would have it: of kcodex, it imports package kcodex alone.
// Lesson 16 adds it.
//
// It asks three questions about the repository it runs in, each in a
// session of its own, all at once, with room for two turns at a time. The
// model gets a tool of the program's own, note, which keeps what the model
// writes down in the program's memory. The steps of the three turns go to
// stdout on one timeline as they happen; the answers and the notes follow.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/embed
//
// Codex's counterpart is thread-manager-sample: one turn through
// ThreadManager, with codex-core-api as its only Codex dependency.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

// questions are what the three sessions ask: one reads a file, one lists
// a directory, one needs no file.
var questions = []string{
	"go.mod 里写的 Go 版本是多少？",
	"kcodex 目录下有哪几个不是测试的 .go 文件？",
	"用一句话说说 goroutine 是什么。",
}

const instructions = "你在一个 Go 仓库里回答问题，需要时用工具看目录和文件。" +
	"想好答案后，先用 note 把它记下来，再用一句话回答。"

func main() {
	name := flag.String("m", "gpt-6-luna", "model")
	maxTurns := flag.Int("max", 2, "turns at once, over all sessions")
	flag.Parse()
	// The program, not kcodex, decides where the key comes from.
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "embed: OPENAI_API_KEY is not set")
		os.Exit(2)
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, "embed:", err)
		os.Exit(1)
	}
	cfg := kcodex.Config{
		APIKey:    key,
		BaseURL:   os.Getenv("OPENAI_BASE_URL"),
		ModelName: *name,
		Effort:    "low",
		MaxTurns:  *maxTurns,
	}
	code := run(context.Background(), cfg, root, os.Stdout, questions)
	root.Close() // os.Exit runs no deferred call
	os.Exit(code)
}

// run is main without the environment, so a test can give it a fake
// model. It returns the exit status: 1 if a turn failed.
func run(ctx context.Context, cfg kcodex.Config, root *os.Root, out io.Writer, questions []string) int {
	notes := &notebook{}
	cfg.Instructions = instructions
	cfg.Tools = []kcodex.Tool{kcodex.ReadFile(root), kcodex.ListDir(root), notes.tool()}
	agent, err := kcodex.New(cfg)
	if err != nil {
		fmt.Fprintln(out, "embed:", err)
		return 1
	}
	tl := &timeline{w: out, start: time.Now()}
	answers := make([]string, len(questions))
	var failed atomic.Bool
	var wg sync.WaitGroup
	for i, q := range questions {
		who := string(rune('A' + i))
		wg.Go(func() {
			s := agent.Start(ctx)
			defer s.Close()
			tl.say(who, "asks: %s", q)
			res, err := s.Run(ctx, q, func(ev kcodex.Event) { tl.event(who, ev) })
			if err != nil {
				failed.Store(true)
				tl.say(who, "failed: %v", err)
				return
			}
			answers[i] = res.LastMessage
			tl.say(who, "done, %d requests", res.Requests)
		})
	}
	wg.Wait()

	fmt.Fprintln(out)
	for i, a := range answers {
		fmt.Fprintf(out, "%c: %s\n", 'A'+i, a)
	}
	fmt.Fprintf(out, "\nnotes:\n")
	for _, n := range notes.all() {
		fmt.Fprintf(out, "- %s\n", n)
	}
	if failed.Load() {
		return 1
	}
	return 0
}

// notebook is the program's own state, which the model writes to through
// the note tool. Every session of the Agent shares the tool, and the
// sessions run at once: two calls of note may come at the same time, so
// the notebook guards its notes with a lock.
type notebook struct {
	mu    sync.Mutex
	notes []string
}

func (n *notebook) tool() kcodex.Tool {
	spec := kcodex.FunctionTool("note", "记下一条笔记，最后交给用户。一条一句话。",
		[]byte(`{"type":"object","properties":{"text":{"type":"string","description":"笔记的内容"}},"required":["text"],"additionalProperties":false}`))
	return kcodex.NewTool(spec, func(_ context.Context, a struct {
		Text string `json:"text"`
	}) (string, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.notes = append(n.notes, a.Text)
		return fmt.Sprintf("记下了，第 %d 条", len(n.notes)), nil
	})
}

func (n *notebook) all() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.notes...)
}

// timeline writes what the sessions say, one line at a time, each with
// the session's letter and the time since the program started. The
// sessions call it from their own goroutines.
type timeline struct {
	mu    sync.Mutex
	w     io.Writer
	start time.Time
}

func (t *timeline) say(who, format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	fmt.Fprintf(t.w, "%5.2fs %s  %s\n", time.Since(t.start).Seconds(), who, fmt.Sprintf(format, args...))
}

// event says what one event of a turn means, if anything worth a line.
func (t *timeline) event(who string, ev kcodex.Event) {
	switch e := ev.(type) {
	case kcodex.RequestSent:
		t.say(who, "request %d sent", e.N)
	case kcodex.ToolStarted:
		t.say(who, "run %s %s", e.Call.Name, e.Call.CallInput())
	case kcodex.ToolDone:
		t.say(who, "%s: %s", e.Call.Name, short(e.Output))
	case kcodex.ReplyReceived:
		var tokens int
		if u := e.Reply.Usage; u != nil {
			tokens = u.TotalTokens
		}
		t.say(who, "reply %d in, %d tokens", e.N, tokens)
	case kcodex.Retrying:
		t.say(who, "request %d failed, retry %d: %v", e.N, e.Try, e.Err)
	}
}

// short is s on one line, cut to 40 runes.
func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}
