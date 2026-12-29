package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 15: debug retry spoils requests on purpose, between kcodex and
// the server, and shows on a timeline what the turn does about each: which
// it sends again, after how long, and what the next request carries.

// retryInstructions ask for a file first: a reply with a call in it is
// what a stream cut short after the call is about.
const retryInstructions = "你是 kcodex，一个编程助手。回答只用一句话。需要看文件时调用 read_file。"

// runDebugRetry runs one turn through a session, with -fault spoiling its
// requests, one fault per request, in order. STEER, if given, is steered
// into the turn -after it starts.
func runDebugRetry(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug retry", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("m", defaultModel, "model")
	effort := fs.String("e", "medium", "reasoning effort")
	mode := fs.String("mode", "streaming", "streaming: items are recorded as they come in; after-complete: once the reply is whole")
	plan := fs.String("fault", "", "what to do to each request, in order: ok, cut:K, cut:call, stall:K, stall:call, eof, 429, 429:WAIT, 500, offline")
	idle := fs.Duration("idle", 0, "how long a stream may go without an event; 0 leaves the client's (300s)")
	maxRetries := fs.Int("max", 5, "how many times one request may be sent again")
	after := fs.Duration("after", 2*time.Second, "steer this long after the turn starts")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	process, ok := processMode(*mode)
	if !ok {
		fmt.Fprintf(stderr, "kcodex: unknown mode %q\n", *mode)
		return 2
	}
	faults, err := parseFaults(*plan)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	if fs.NArg() < 1 || fs.NArg() > 2 {
		fmt.Fprint(stderr, debugUsage)
		return 2
	}
	m, err := connect(nil)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	streaming, ok := m.(model.Streaming)
	if !ok {
		fmt.Fprintln(stderr, "kcodex: debug retry spoils HTTP requests: it needs the Responses API")
		return 1
	}
	client := streaming.Client
	root, err := os.OpenRoot(".") // read_file may only read below the working directory
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	p := &retryPrinter{preemptPrinter: preemptPrinter{pipelinePrinter: pipelinePrinter{
		w: stdout, start: time.Now(), started: map[string]time.Time{}}}}
	spoiler := &spoiler{next: http.DefaultTransport, plan: faults, report: p.fault}
	if client.HTTP != nil && client.HTTP.Transport != nil {
		spoiler.next = client.HTTP.Transport
	}
	client.HTTP = &http.Client{Transport: spoiler}
	if *idle > 0 {
		client.IdleTimeout = *idle
	}
	reg := builtinTools(root)
	sess := session.Start(ctx, session.Config{
		Engine: engine.Config{
			Model:            streaming,
			ModelName:        *name,
			Reasoning:        &codexapi.Reasoning{Effort: *effort},
			Tools:            reg.Specs(),
			RunCall:          reg.RunCall,
			FinishesOnCancel: reg.FinishesOnCancel, // Lesson 49
			Parallel:         reg.Parallel,
			Process:          process,
			Retry:            engine.Retry{Max: *maxRetries, Offline: engine.WaitForNetwork},
		},
		Instructions:     retryInstructions,
		InstantInterrupt: true,
	})
	if _, err := sess.NextEvent(ctx); err != nil { // SessionConfigured
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	fmt.Fprintf(stdout, "mode: %s, faults: %s, retries: %d\n", process, cmp.Or(*plan, "none"), *maxRetries)
	turn, err := sess.StartTurn(ctx, fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	stop := func() {}
	if fs.NArg() == 2 {
		steer := fs.Arg(1)
		stop = afterwards(*after, func() {
			r, err := sess.StartOrSteer(ctx, steer)
			if err != nil {
				r = session.TurnStart{NotStarted: session.Reason(err.Error())}
			}
			p.steer(steer, r)
		})
		defer stop()
	}
	code := 0
	for {
		ev, err := sess.NextEvent(ctx)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		if done, ok := ev.Msg.(session.TurnComplete); ok && ev.ID == turn.TurnID {
			p.complete(done)
			if done.Err != nil {
				code = 1
			}
			break
		}
		p.event(ev)
	}
	stop()
	sent, reached := spoiler.count()
	fmt.Fprintf(stdout, "%s requests: %d sent, %d reached the server\n", p.stamp(), sent, reached)
	return code
}

// A fault is what debug retry does to one request.
type fault struct {
	kind  string        // ok, cut, stall, eof, 429, 500, offline
	items int           // cut, stall: after this many items of the reply
	call  bool          // cut, stall: after the first call instead
	wait  time.Duration // 429: the Retry-After it sends; 0 sends none
}

func (f fault) String() string {
	switch f.kind {
	case "cut", "stall":
		what := map[string]string{"cut": "stream cut", "stall": "stream stalls"}[f.kind]
		if f.call {
			return what + " after the first call"
		}
		return fmt.Sprintf("%s after item %d", what, f.items)
	case "eof":
		return "connection closed before the reply"
	case "429":
		if f.wait > 0 {
			return fmt.Sprintf("429 rate limited, Retry-After: %s", retryAfter(f.wait))
		}
		return "429 rate limited, no Retry-After"
	case "500":
		return "500 server error"
	case "offline":
		return "server not reachable"
	}
	return "passed through"
}

// reaches says whether the request goes on to the server.
func (f fault) reaches() bool {
	return f.kind == "ok" || f.kind == "cut" || f.kind == "stall"
}

// parseFaults reads -fault: "cut:2,ok,429:30s".
func parseFaults(s string) ([]fault, error) {
	if s == "" {
		return nil, nil
	}
	var out []fault
	for _, word := range strings.Split(s, ",") {
		kind, arg, hasArg := strings.Cut(strings.TrimSpace(word), ":")
		f := fault{kind: kind}
		var err error
		switch kind {
		case "cut", "stall":
			if !hasArg {
				return nil, fmt.Errorf("fault %q: say after how many items, as in %s:1, or %s:call", word, kind, kind)
			}
			if arg == "call" {
				f.call = true
				break
			}
			f.items, err = strconv.Atoi(arg)
			if err == nil && f.items < 0 {
				err = fmt.Errorf("negative")
			}
		case "429":
			if hasArg {
				f.wait, err = time.ParseDuration(arg)
			}
		case "ok", "eof", "500", "offline":
			if hasArg {
				err = fmt.Errorf("takes nothing after the colon")
			}
		default:
			return nil, fmt.Errorf("fault %q: unknown; ok, cut:K, cut:call, stall:K, stall:call, eof, 429, 429:WAIT, 500, offline", word)
		}
		if err != nil {
			return nil, fmt.Errorf("fault %q: %w", word, err)
		}
		out = append(out, f)
	}
	return out, nil
}

// retryAfter writes a wait as a Retry-After value: whole seconds, rounded
// up.
func retryAfter(d time.Duration) string {
	return strconv.Itoa(int((d + time.Second - 1) / time.Second))
}

// spoiler is an http.RoundTripper that does to each request the fault the
// plan has for it, in order; requests past the plan go through as they
// are. It stands between kcodex and the server, where a bad network or a
// busy server would be.
type spoiler struct {
	next   http.RoundTripper
	plan   []fault
	report func(n int, f fault) // told of each fault as it strikes

	mu      sync.Mutex
	sent    int // requests that came to the spoiler
	reached int // requests it let through to the server
}

func (s *spoiler) count() (sent, reached int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent, s.reached
}

func (s *spoiler) RoundTrip(req *http.Request) (*http.Response, error) {
	s.mu.Lock()
	s.sent++
	n := s.sent
	f := fault{kind: "ok"}
	if n <= len(s.plan) {
		f = s.plan[n-1]
	}
	if f.reaches() {
		s.reached++
	}
	s.mu.Unlock()
	strike := func() {
		if s.report != nil {
			s.report(n, f)
		}
	}
	if !f.reaches() {
		strike()
	}
	switch f.kind {
	case "offline": // what dialing gets when nothing answers
		return nil, &net.OpError{Op: "dial", Net: "tcp",
			Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}
	case "eof": // the server hung up before it answered
		return nil, io.EOF
	case "429":
		h := http.Header{}
		if f.wait > 0 {
			h.Set("Retry-After", retryAfter(f.wait))
		}
		return localError(req, http.StatusTooManyRequests, h, "rate_limit_exceeded", "requests",
			"Rate limit reached for requests. Made up by kcodex debug retry."), nil
	case "500":
		return localError(req, http.StatusInternalServerError, http.Header{}, "server_error", "server_error",
			"The server had an error while processing your request. Made up by kcodex debug retry."), nil
	}
	resp, err := s.next.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK || f.kind == "ok" {
		return resp, err
	}
	resp.Body = &spoiledBody{r: bufio.NewReader(resp.Body), body: resp.Body, fault: f, ctx: req.Context(), strike: strike}
	return resp, nil
}

// localError is an error reply as the Responses API writes one, made up
// without asking the server.
func localError(req *http.Request, status int, h http.Header, code, typ, message string) *http.Response {
	body := fmt.Sprintf(`{"error":{"message":%q,"type":%q,"param":null,"code":%q}}`, message, typ, code)
	h.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
		Request: req,
	}
}

// spoiledBody passes a reply's server-sent events through until fault.items
// items are done, or the first call, then ends (cut) or says nothing more
// (stall).
type spoiledBody struct {
	r      *bufio.Reader
	body   io.Closer
	fault  fault
	ctx    context.Context // the request's: a stall lasts until it ends
	strike func()          // called once, as the fault strikes
	buf    bytes.Buffer    // read from the server, not yet passed on
	items  int             // response.output_item.done events passed on
	calls  int             // of them, calls
	done   bool            // the fault has struck
}

func (b *spoiledBody) Read(p []byte) (int, error) {
	for b.buf.Len() == 0 {
		if b.done || b.fault.call && b.calls > 0 || !b.fault.call && b.items >= b.fault.items {
			if !b.done {
				b.done = true
				b.strike()
			}
			if b.fault.kind == "cut" {
				return 0, io.EOF // as if the connection closed
			}
			<-b.ctx.Done() // stall: nothing more, until the client gives up
			return 0, b.ctx.Err()
		}
		// One event: lines up to the blank line that ends it.
		for {
			line, err := b.r.ReadBytes('\n')
			b.buf.Write(line)
			if err != nil {
				if b.buf.Len() == 0 {
					return 0, err
				}
				break
			}
			if bytes.HasPrefix(line, []byte("data:")) && bytes.Contains(line, []byte(`"response.output_item.done"`)) {
				b.items++
				if bytes.Contains(line, []byte(`"type":"function_call"`)) || bytes.Contains(line, []byte(`"type":"custom_tool_call"`)) ||
					bytes.Contains(line, []byte(`"type":"tool_search_call"`)) {
					b.calls++
				}
			}
			if len(bytes.TrimSpace(line)) == 0 {
				break
			}
		}
	}
	return b.buf.Read(p)
}

func (b *spoiledBody) Close() error { return b.body.Close() }

// retryPrinter prints debug preempt's timeline, and the faults and the
// retries.
type retryPrinter struct {
	preemptPrinter
}

func (p *retryPrinter) fault(n int, f fault) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.w, "%s   fault request %d: %s\n", p.stamp(), n, f)
}

func (p *retryPrinter) event(ev session.Event) {
	te, ok := ev.Msg.(session.TurnEvent)
	if !ok {
		return
	}
	switch e := te.Event.(type) {
	case engine.Retrying:
		p.mu.Lock()
		defer p.mu.Unlock()
		fmt.Fprintf(p.w, "%s request %d failed: %v\n", p.stamp(), e.N, e.Err)
		if e.Offline {
			fmt.Fprintf(p.w, "%s   wait for the network: try %d in %s, not counted\n", p.stamp(), e.Try, duration(e.Wait))
		} else {
			fmt.Fprintf(p.w, "%s   retry %d/%d in %s\n", p.stamp(), e.Try, e.Max, duration(e.Wait))
		}
	case engine.RetryPreempted:
		p.mu.Lock()
		defer p.mu.Unlock()
		fmt.Fprintf(p.w, "%s   wait cut short: input came in\n", p.stamp())
	default:
		p.preemptPrinter.event(ev)
	}
}
