// Command talk is a program with a conversation in it that goes on, the way a
// chat window has it: each argument is what the user says next. It tells what
// the user waits for. Lesson 104 adds it.
//
// The conversation is made short once it has -limit tokens. Without -ahead the
// next turn waits until that is done. With it the summary is begun as the
// turn before ends, while the user reads the answer and types (-pause), and is
// there when they are done.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/talk -limit 6000 "把 docs 下面的文件都看一遍" "哪一份最旧？"
//	go run ./examples/talk -limit 6000 -ahead=false …
package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const instructions = "你回答关于这个目录里文件的问题，需要时用工具看。回答要短。"

func main() {
	name := flag.String("m", "gpt-6-luna", "model")
	limit := flag.Int64("limit", 0, "tokens at which the conversation is made short; 0: the model's")
	ahead := flag.Bool("ahead", true, "write the summary for that while nobody waits for it")
	pause := flag.Duration("pause", 15*time.Second, "how long the user takes to read an answer and to type")
	sessions := flag.String("sessions", "", "folder to keep the session's file in")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "talk: set OPENAI_API_KEY, and say something")
		os.Exit(2)
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, "talk:", err)
		os.Exit(1)
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name, SessionsDir: *sessions,
		Features: map[string]bool{"async_compaction": *ahead}}
	cfg.ModelOverrides.AutoCompactTokenLimit = *limit
	code := run(context.Background(), cfg, root, os.Stdout, *pause, flag.Args())
	root.Close() // os.Exit runs no deferred call
	os.Exit(code)
}

// run is main without the environment, so a test can give it a fake model. It
// returns the exit status: 1 if a turn failed.
func run(ctx context.Context, cfg kcodex.Config, root *os.Root, out io.Writer, pause time.Duration, says []string) int {
	cfg.Instructions = instructions
	cfg.Tools = []kcodex.Tool{kcodex.ReadFile(root), kcodex.ListDir(root)}
	agent, err := kcodex.New(cfg)
	if err != nil {
		fmt.Fprintln(out, "talk:", err)
		return 1
	}
	s := agent.Start(ctx)
	defer s.Close()
	for i, text := range says {
		if i > 0 {
			fmt.Fprintf(out, "        (%v later)\n", pause)
			time.Sleep(pause)
		}
		fmt.Fprintf(out, "user:   %s\n", text)
		began := time.Now()
		say := func(format string, args ...any) {
			fmt.Fprintf(out, "%6.1fs %s\n", time.Since(began).Seconds(), fmt.Sprintf(format, args...))
		}
		res, err := s.Run(ctx, text, func(ev kcodex.Event) {
			switch e := ev.(type) {
			case kcodex.RequestSent:
				say("request %d of the turn", e.N)
			case kcodex.CompactingAhead:
				say("about %d tokens: a summary is begun, and nobody waits", e.Size.Total())
			case kcodex.Compacting:
				say("about %d tokens: too long, and the user waits", e.Size.Total())
			case kcodex.AheadDropped:
				say("nothing came of the summary: %v", e.Err)
			case kcodex.Compacted:
				say("about %d tokens are about %d now%s", e.Before.Total(), e.After.Total(), written(e.Ahead))
			}
		})
		if err != nil {
			say("failed: %v", err)
			return 1
		}
		say("the answer:\n%s", cmp.Or(res.LastMessage, "(none)"))
	}
	return 0
}

// written says of a summary written ahead how long that took, and how much of it the user
// waited for; nil: it was not.
func written(a *kcodex.Ahead) string {
	if a == nil {
		return ""
	}
	return fmt.Sprintf(": the summary took %.1fs, and the user waited %.1fs for it", a.Took.Seconds(), a.Waited.Seconds())
}
