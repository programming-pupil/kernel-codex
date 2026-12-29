package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 14: debug preempt shows a turn on a timeline, with input steered
// into it while the model is still writing: when the reply is dropped, and
// when the request that carries the input goes out.

// preemptInstructions leave the length of an answer to the question: the
// experiment asks for a long one, then steers in a short question.
const preemptInstructions = "你是 kcodex，一个编程助手。需要看文件时调用 read_file。"

// runDebugPreempt starts a turn with the question, steers the steer into
// it -after the turn starts, and prints the timeline. -instant
// says whether the steer stops the turn waiting for the reply on its way.
func runDebugPreempt(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug preempt", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "medium", "reasoning effort")
	mode := fs.String("mode", "streaming", "streaming: items are recorded as they come in; after-complete: once the reply is whole")
	instant := fs.Bool("instant", true, "steered input stops the turn waiting for the reply on its way")
	after := fs.Duration("after", 2*time.Second, "steer this long after the turn starts")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	process, ok := processMode(*mode)
	if !ok {
		fmt.Fprintf(stderr, "kcodex: unknown mode %q\n", *mode)
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	question, steer := fs.Arg(0), fs.Arg(1)
	m, err := connect(nil)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	root, err := os.OpenRoot(".") // read_file may only read below the working directory
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	reg := builtinTools(root)
	sess := session.Start(ctx, session.Config{
		Engine: engine.Config{
			Model:            m,
			ModelName:        *name,
			Reasoning:        &codexapi.Reasoning{Effort: *effort},
			Tools:            reg.Specs(),
			RunCall:          reg.RunCall,
			FinishesOnCancel: reg.FinishesOnCancel, // Lesson 49
			Parallel:         reg.Parallel,
			Process:          process,
		},
		Instructions:     preemptInstructions,
		InstantInterrupt: *instant,
	})
	if _, err := sess.NextEvent(ctx); err != nil { // SessionConfigured
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	fmt.Fprintf(stdout, "instant interrupt: %s, mode: %s, steer after %s\n",
		map[bool]string{true: "on", false: "off"}[*instant], process, *after)
	p := &preemptPrinter{pipelinePrinter: pipelinePrinter{w: stdout, start: time.Now(), started: map[string]time.Time{}}}
	first, err := sess.StartTurn(ctx, question)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	// The steer goes in from a goroutine of its own, as a user types while
	// the turn runs; its answer says which turn it went into.
	steered := make(chan session.TurnStart, 1)
	stop := afterwards(*after, func() {
		r, err := sess.StartOrSteer(ctx, steer)
		if err != nil {
			r = session.TurnStart{NotStarted: session.Reason(err.Error())}
		}
		p.steer(steer, r)
		steered <- r
	})
	defer stop()
	turns := map[string]bool{first.TurnID: true} // the turns to wait for
	for len(turns) > 0 {
		ev, err := sess.NextEvent(ctx)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		done, ok := ev.Msg.(session.TurnComplete)
		if !ok {
			p.event(ev)
			continue
		}
		p.complete(done)
		if done.Err != nil {
			return 1 // no steer then: it would only start another turn
		}
		delete(turns, ev.ID)
		if ev.ID == first.TurnID {
			// The first turn is over. A steer that came too late started a
			// turn of its own: wait for that one too.
			if r := <-steered; r.TurnID != "" && !r.Steered {
				turns[r.TurnID] = true
			}
		}
	}
	return 0
}

// afterwards calls f in a goroutine of its own, when d is over. stop keeps f
// from being called; if it has been, stop waits for it to return. So a command
// that calls stop before it is over leaves nobody behind that still prints.
func afterwards(d time.Duration, f func()) (stop func()) {
	done := make(chan struct{})
	timer := time.AfterFunc(d, func() {
		defer close(done)
		f()
	})
	return sync.OnceFunc(func() {
		if !timer.Stop() {
			<-done
		}
	})
}

// processMode reads -mode.
func processMode(mode string) (engine.ProcessMode, bool) {
	switch mode {
	case "streaming":
		return engine.Streaming, true
	case "after-complete":
		return engine.AfterComplete, true
	}
	return 0, false
}

// preemptPrinter prints a session's events on debug pipeline's timeline,
// and the steer. Two goroutines print: the one reading events, and the one
// steering.
type preemptPrinter struct {
	mu sync.Mutex
	pipelinePrinter
}

func (p *preemptPrinter) steer(text string, r session.TurnStart) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var what string
	switch {
	case r.Steered:
		what = "steered into turn " + r.TurnID
	case r.TurnID != "":
		what = "turn 1 is over: started turn " + r.TurnID
	default:
		what = "not taken: " + string(r.NotStarted)
	}
	fmt.Fprintf(p.w, "%s steer %q: %s\n", p.stamp(), clip(text, 24), what)
}

func (p *preemptPrinter) event(ev session.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	te, ok := ev.Msg.(session.TurnEvent)
	if !ok {
		return
	}
	switch e := te.Event.(type) {
	case engine.ReplyReceived:
		tokens := ""
		if u := e.Reply.Usage; u != nil {
			tokens = fmt.Sprintf(", %d output tokens", u.OutputTokens)
		}
		fmt.Fprintf(p.w, "%s reply %d whole: %s%s\n", p.stamp(), e.N, plural(len(e.Reply.Output), "item"), tokens)
	case engine.Preempted:
		fmt.Fprintf(p.w, "%s reply %d preempted: kept %s, dropped the rest\n", p.stamp(), e.N, plural(e.Kept, "item"))
	case engine.InputRecorded:
		text := e.Item.Type
		if e.Item.Type == "message" && len(e.Item.Content) > 0 {
			text = fmt.Sprintf("%s %q", e.Item.Role, clip(e.Item.Content[0].Text, 24))
		}
		fmt.Fprintf(p.w, "%s   input %s\n", p.stamp(), text)
	default:
		p.print(te.Event)
	}
}

func (p *preemptPrinter) complete(done session.TurnComplete) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if done.Err != nil {
		fmt.Fprintf(p.w, "%s error: %v\n", p.stamp(), done.Err)
		return
	}
	fmt.Fprintf(p.w, "%s answer: %s\n", p.stamp(), done.Result.LastMessage)
}
