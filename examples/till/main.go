// Command till is a Go program whose tools are not in it. They are those
// of a shop's till, another process, which may be written in anything: it
// says what it can do as it starts, on its standard output, and is sent
// the model's calls on its standard input, a line of JSON each. This
// program knows none of its tools by name. Lesson 66 adds it. While it runs,
// the till may say that it has others now, and the model has them with its
// next request (Lesson 67): with -limit, it stops paying refunds itself.
//
// Each argument is a turn of one session. Ctrl+C stops the turn running,
// and the next begins; the till is not stopped, and what it makes of the
// call it was at, it says later.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/till '订单 O-88213 碎了一只杯子，退 35 元'
//	go run ./examples/till -slow 5s '订单 O-88213 退 35 元' '刚才手滑点了停止，你接着办'
//	go run ./examples/till -limit 50 '订单 O-88213 退 35 元，再退 20 元'
//	go run ./examples/till -till 'python3 examples/till/till.py' '…'
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const instructions = "你是一家小网店的客服助手，用收银台的工具查订单、退款。用中文回答，一两句话。"

func main() {
	serving := flag.Bool("serve", false, "be the till: read calls, write results")
	slow := flag.Duration("slow", 0, "how long the till prints a refund's receipt, the money paid already")
	limit := flag.Float64("limit", 0, "how much the till pays back by itself, before it leaves refunds to the manager; 0: all")
	command := flag.String("till", "", "the command to run as the till; the default is this program, with -serve")
	name := flag.String("m", "gpt-6-luna", "model")
	wait := flag.Duration("wait", 0, "how long to wait for the till; 0: as long as it takes")
	dir := flag.String("sessions", "", "keep the session in this folder")
	resume := flag.String("resume", "", "go on with this session of -sessions")
	flag.Parse()
	if *serving {
		signal.Ignore(os.Interrupt) // the terminal sends Ctrl+C to both: it is not for the till
		if err := serve(os.Stdin, os.Stdout, *slow, *limit); err != nil {
			fmt.Fprintln(os.Stderr, "till:", err)
			os.Exit(1)
		}
		return
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "Usage: OPENAI_API_KEY=… till [-till COMMAND] [-slow D] [-limit N] [-wait D] [-sessions DIR [-resume ID]] TURN…")
		os.Exit(2)
	}
	args := strings.Fields(*command)
	if len(args) == 0 {
		self, err := os.Executable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "till:", err)
			os.Exit(1)
		}
		args = []string{self, "-serve", "-slow", slow.String(), "-limit", fmt.Sprint(*limit)}
	}
	o := options{turns: flag.Args(), resume: *resume, till: args,
		stoppable: func(ctx context.Context) (context.Context, context.CancelFunc) {
			return signal.NotifyContext(ctx, os.Interrupt)
		}}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name, Effort: "low",
		SessionsDir: *dir, DynamicToolTimeout: *wait}
	if err := run(context.Background(), cfg, os.Stdout, o); err != nil {
		fmt.Fprintln(os.Stderr, "till:", err)
		os.Exit(1)
	}
}

type options struct {
	till   []string // the command
	turns  []string
	resume string // a session's id, or ""
	// stoppable is the ctx of a turn, which ends when the user stops it.
	stoppable func(context.Context) (context.Context, context.CancelFunc)
}

// run is main without the environment, so a test can give it a fake model:
// it starts the till, and talks.
func run(ctx context.Context, cfg kcodex.Config, out io.Writer, o options) error {
	p := &printer{w: out}
	cmd := exec.Command(o.till[0], o.till[1:]...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "OPENAI_API_KEY=") // no business of the till's
	})
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	from, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		_ = in.Close() // the till's day is over
		_ = cmd.Wait()
	}()
	h, err := dial(from, in, p.late)
	if err != nil {
		return err
	}
	return talk(ctx, cfg, p, h, o)
}

// talk runs the turns, h running the tools.
func talk(ctx context.Context, cfg kcodex.Config, p *printer, h *host, o options) error {
	cfg.Instructions, cfg.RunDynamicTool = instructions, h.run
	agent, err := kcodex.New(cfg)
	if err != nil {
		return err
	}
	var s *kcodex.Session
	if o.resume != "" {
		s, err = agent.ResumeID(ctx, o.resume) // with the tools it had last
	} else {
		s, err = agent.StartWith(ctx, kcodex.StartOptions{DynamicTools: h.tools})
	}
	if err != nil {
		return err
	}
	defer s.Close()
	if err := h.serve(ctx, s, p.tools); err != nil {
		return err
	}
	p.printf("session %s\n", s.ID())
	for _, text := range o.turns {
		p.printf("\n> %s\n", text)
		turn, done := o.stoppable(ctx)
		res, err := s.Run(turn, text, p.event)
		done()
		switch {
		case errors.Is(err, kcodex.ErrInterrupted):
			p.printf("  stopped\n")
		case err != nil:
			return err
		default:
			p.printf("%s\n", res.LastMessage)
		}
	}
	return nil
}

// printer prints what happens, from the turn and from the till.
type printer struct {
	mu sync.Mutex
	w  io.Writer
}

func (p *printer) printf(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.w, format, args...)
}

func (p *printer) event(ev kcodex.Event) {
	switch ev := ev.(type) {
	case kcodex.ToolStarted:
		p.printf("  %s %s\n", ev.Call.QualifiedName(), ev.Call.CallInput())
	case kcodex.ToolDone:
		p.printf("  → %s\n", ev.Output)
	case kcodex.Warning:
		p.printf("  warning: %s\n", ev.Message)
	}
}

// late prints a result of the till's that came once nobody waited for it.
func (p *printer) late(id, text string) { p.printf("  (late, from the till, %s: %s)\n", id, text) }

// tools prints what the till has now, or why the session could not have it.
func (p *printer) tools(ts []kcodex.DynamicTool, err error) {
	if err != nil {
		p.printf("  (the till has other tools, and the session has not: %v)\n", err)
		return
	}
	var names []string
	for _, t := range ts {
		for _, fn := range t.Tools {
			names = append(names, fn.Name)
		}
	}
	p.printf("  (the till has now: %s)\n", strings.Join(names, ", "))
}
