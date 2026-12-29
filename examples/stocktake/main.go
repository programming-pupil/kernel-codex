// Command stocktake is a Go program whose model counts a warehouse: forty
// shelves, made up, two seconds each. That is one script of the model's, and
// it takes longer than anybody likes to wait for without a word. Lesson 72
// adds it.
//
// It prints when each thing happened, in seconds since the start. The script
// hands back after ten seconds, or sooner if it says so or you say something
// (-say), and runs on; the model waits for the rest, or stops it. With
// -nowait the model has no wait, and gets the script whole, or not at all.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/stocktake
//	go run ./examples/stocktake -say '6s 冷柜那排有没有对不上的？先告诉我。'
//	go run ./examples/stocktake -nowait
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const (
	instructions = "你帮仓库盘点。用中文回答，一两句话。"
	question     = "把 40 个货架都盘一遍，告诉我哪些货架的实数和账面对不上，差多少。"
)

func main() {
	if kcodex.ServeScripts(os.Args, os.Stdin, os.Stdout) { // Lesson 74: scripts have processes of their own
		return
	}
	name := flag.String("m", "gpt-6-luna", "model")
	say := flag.String("say", "", "what to say while the model works, after how long: '6s 先告诉我到哪了'")
	noWait := flag.Bool("nowait", false, "leave out the tool wait: exec returns when the script is over")
	shelf := flag.Duration("shelf", 2*time.Second, "how long counting a shelf takes")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	after, words, err := steer(*say)
	if key == "" || flag.NArg() > 0 || err != nil {
		fmt.Fprintln(os.Stderr, "Usage: OPENAI_API_KEY=… stocktake [-m model] [-say 'WHEN WORDS'] [-nowait] [-shelf 2s]")
		os.Exit(2)
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name, Effort: "low", ToolMode: kcodex.ToolModeCodeMode}
	if err := run(context.Background(), cfg, os.Stdout, !*noWait, *shelf, after, words); err != nil {
		fmt.Fprintln(os.Stderr, "stocktake:", err)
		os.Exit(1)
	}
}

// steer reads -say: how long to wait, and what to say then.
func steer(s string) (after time.Duration, words string, err error) {
	if s == "" {
		return 0, "", nil
	}
	when, words, _ := strings.Cut(s, " ")
	after, err = time.ParseDuration(when)
	return after, words, err
}

// run is main without the environment, so a test can give it a fake model.
func run(ctx context.Context, cfg kcodex.Config, out io.Writer, wait bool, shelf, after time.Duration, words string) error {
	cfg.Instructions, cfg.Tools = instructions, append(warehouse(shelf), kcodex.CodeMode())
	if wait {
		cfg.Tools = append(cfg.Tools, kcodex.CodeModeWait())
	}
	agent, err := kcodex.New(cfg)
	if err != nil {
		return err
	}
	s := agent.Start(ctx)
	defer s.Close()
	d := &diary{w: out, start: time.Now()}
	d.say("you: %s", question)
	stop := func() {}
	if words != "" {
		said := make(chan struct{})
		t := time.AfterFunc(after, func() {
			defer close(said)
			d.say("you: %s", words)
			if err := s.Steer(ctx, words); err != nil {
				d.say("too late: %v", err)
			}
		})
		stop = func() { // not said yet, it never is; else what comes of it is in the diary
			if !t.Stop() {
				<-said
			}
		}
	}
	res, err := s.Run(ctx, question, d.event)
	stop()
	if err != nil {
		return err
	}
	if left := s.RunningScripts(); len(left) > 0 {
		d.say("scripts still running, and stopped now: %v", left)
	}
	fmt.Fprintf(out, "\n%d requests, %d shelves counted: %d tokens in, %d of them cached; %d out\n", res.Requests, d.counted, d.in, d.cached, d.out)
	return nil
}

// warehouse is what the model can do: list the shelves, and count one. On
// four of them something is missing, or too much.
func warehouse(shelf time.Duration) []kcodex.Tool {
	off := map[string]int{"A-07": -2, "B-03": 1, "C-04": -5, "D-10": -1}
	list := kcodex.ToolSpec{Type: "function", Name: "list_shelves", Description: "List the shelves of the warehouse. Row C is the cold room.",
		Parameters:   json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"array","items":{"type":"string"}}`)}
	count := kcodex.ToolSpec{Type: "function", Name: "count_shelf", Description: "Have a shelf counted. Takes a while.",
		Parameters:   json.RawMessage(`{"type":"object","properties":{"shelf":{"type":"string"}},"required":["shelf"],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","properties":{"shelf":{"type":"string"},"booked":{"type":"number"},"counted":{"type":"number"}},"required":["shelf","booked","counted"]}`)}
	return []kcodex.Tool{
		kcodex.Parallel(kcodex.NewTool(list, func(context.Context, struct{}) (string, error) {
			var all []string
			for _, row := range "ABCD" {
				for n := 1; n <= 10; n++ {
					all = append(all, fmt.Sprintf("%c-%02d", row, n))
				}
			}
			b, err := json.Marshal(all)
			return string(b), err
		})),
		kcodex.Parallel(kcodex.NewTool(count, func(ctx context.Context, a struct{ Shelf string }) (string, error) {
			select {
			case <-time.After(shelf):
				return fmt.Sprintf(`{"shelf":%q,"booked":24,"counted":%d}`, a.Shelf, 24+off[a.Shelf]), nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})),
	}
}

// diary prints what happens, and when. The calls that a script makes are
// counted, not printed.
type diary struct {
	mu                       sync.Mutex // you speak when you like
	w                        io.Writer
	start                    time.Time
	in, cached, out, counted int
}

func (d *diary) say(format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	text := strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", "\n       ")
	fmt.Fprintf(d.w, "%5.1fs %s\n", time.Since(d.start).Seconds(), text)
}

func (d *diary) event(ev kcodex.Event) {
	switch ev := ev.(type) {
	case kcodex.ReplyReceived:
		if u := ev.Reply.Usage; u != nil {
			d.in, d.cached, d.out = d.in+u.InputTokens, d.cached+u.InputTokensDetails.CachedTokens, d.out+u.OutputTokens
		}
		for _, it := range ev.Reply.Output {
			for _, c := range it.Content {
				if it.Type == "message" {
					d.say("the model: %s", c.Text)
				}
			}
		}
	case kcodex.ToolStarted:
		if ev.Parent == "" {
			d.say("the model calls %s:\n%s", ev.Call.QualifiedName(), ev.Call.CallInput())
		}
	case kcodex.ToolDone:
		if ev.Parent == "" {
			d.say("the model reads, %d shelves counted by now:\n%s", d.counted, ev.Output)
		} else if ev.Call.Name == "count_shelf" && ev.Success != nil && *ev.Success {
			d.counted++
		}
	}
}
