// Command talk is a program with a conversation in it that goes on, the way a
// chat window has it: each argument is what the user says next. It tells what
// the user waits for. Lesson 104 adds it.
//
// The conversation is made short once it has -limit tokens. Without -ahead the
// next turn waits until that is done. With it the summary is begun as the
// turn before ends, while the user reads the answer and types (-pause), and is
// there when they are done.
//
// An argument like +60m is no word of the user's: they are away for so long. With
// -idle a summary is written shortly before the server may drop the conversation
// from its cache, and is what they go on from if they are back after that. Lesson
// 105 adds it.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/talk -limit 6000 "把 docs 下面的文件都看一遍" "哪一份最旧？"
//	go run ./examples/talk -limit 6000 -ahead=false …
//	go run ./examples/talk -idle "把 docs 下面的文件都看一遍" +60m "哪一份最旧？"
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
	idle := flag.Bool("idle", false, "write a summary while the user is away, before the cache is gone")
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
		Features: map[string]bool{"async_compaction": *ahead, "idle_compaction": *idle}}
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
	wait := time.Duration(0)
	for _, text := range says {
		if d, err := time.ParseDuration(text); err == nil && text[0] == '+' {
			wait = d
			continue
		}
		if wait > 0 {
			fmt.Fprintf(out, "        (%v later)\n", wait)
			time.Sleep(wait)
		}
		wait = pause
		fmt.Fprintf(out, "user:   %s\n", text)
		began := time.Now()
		say := func(format string, args ...any) {
			fmt.Fprintf(out, "%6.1fs %s\n", time.Since(began).Seconds(), fmt.Sprintf(format, args...))
		}
		res, err := s.Run(ctx, text, func(ev kcodex.Event) {
			switch e := ev.(type) {
			case kcodex.RequestSent:
				say("request %d of the turn, about %d tokens", e.N, e.Context.Total())
			case kcodex.ReplyReceived:
				if u := e.Reply.Usage; u != nil {
					in := u.InputTokensDetails
					say("the server counted %d, %d of them from its cache and %d new", u.InputTokens, in.CachedTokens, u.InputTokens-in.CachedTokens)
				}
			case kcodex.IdleLook:
				say("%s", looked(e))
			case kcodex.AheadReady:
				there := fmt.Sprintf("meanwhile: it was there after %.1fs", e.Took.Seconds())
				if u := e.Usage; u != nil {
					there += fmt.Sprintf(", for %d tokens, %d of them from the cache, and %d written", u.InputTokens, u.InputTokensDetails.CachedTokens, u.OutputTokens)
				}
				say("%s", there)
			case kcodex.CompactingAhead:
				if e.Idle {
					say("meanwhile: a summary was begun, of about %d tokens", e.Size.Total())
					break
				}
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
	if a.Cold {
		return fmt.Sprintf(": the server had them %v ago, and the summary that was written meanwhile takes their place", a.Away.Round(time.Second))
	}
	return fmt.Sprintf(": the summary took %.1fs, and the user waited %.1fs for it", a.Took.Seconds(), a.Waited.Seconds())
}

// looked says what a session saw that nobody said anything to.
func looked(l kcodex.IdleLook) string {
	s := fmt.Sprintf("meanwhile: %v after the last request, %v before the cache may be gone", l.Since.Round(time.Second), l.Left.Round(time.Second))
	if b := l.Bet; b.Saves() > 0 {
		s += fmt.Sprintf(", a summary costs as much as %.0f new tokens, and saves %.0f if the user is back too late: it pays if they are, %.0f times in 100", b.Costs(), b.Saves(), 100*b.Chance())
	}
	if l.Not != "" {
		s += ": none, for " + string(l.Not)
	}
	return s
}
