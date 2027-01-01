package main

import (
	"fmt"
	"io"
	"sync"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 88: how big each request of a session is said to be before it goes,
// and how big it was.

const debugTokensUsage = `Usage: kcodex debug tokens [-dry] [-dangerously-bypass-approvals-and-sandbox] [-m model] [-e effort] [-p profile] [-c key=value]... PROMPT|/SETTING...

Runs a session as kcodex exec would, here, a turn for each PROMPT, and says of
each request how many tokens kcodex takes it to have before it goes: what the
last reply counted, and a guess at what came after it. Beside that, what the
server counted once the reply was over; and what kcodex would have said if it
had guessed at all of it.
/SETTING changes a setting before the next turn: "/model NAME", "/effort high".
-dry sends nothing, and needs no key: each turn is one request, with no answer
and no count.
-dangerously-bypass-approvals-and-sandbox, or -yolo, as exec's: nobody is asked
about the commands. At a terminal the model has a shell without it, as with
exec, and you are asked. The session is kept nowhere.
`

func runDebugTokens(args []string, stdout, stderr io.Writer) int {
	w, code := parseWatch("debug tokens", debugTokensUsage, args, stderr)
	if w == nil {
		return code
	}
	p := &tokenPrinter{w: stdout}
	err := w.run(&model.Watched{Sent: p.sent, Replied: func(codexapi.ResponsesRequest, *codexapi.Response) {}},
		func() { p.turn++ }, p.event, stdout, stderr)
	p.done()
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// tokenPrinter prints a line for each request of a session, once its reply is
// there, or it is known that none comes.
type tokenPrinter struct {
	w    io.Writer
	turn int

	// The session's own word on a request, of an event; the request as it
	// went, of the model. The events come on their own, a little later, so
	// each is kept by its number.
	mu    sync.Mutex
	whole []int64 // about how many tokens each request has, all guessed at

	n       int                 // the requests heard of
	said    *kc.ContextSize     // of the last one; nil once its line is printed
	left    kc.ContextSize      // what the last count leaves
	more    kc.ContextRemaining // how much more went into the conversation when the last request did. Lesson 106
	off     int64               // how far off the worst was, in tokens
	offAll  int64               // and guessing at all of it
	counted int                 // how many requests the server counted
}

// sent guesses at all of req.
func (p *tokenPrinter) sent(req codexapi.ResponsesRequest) {
	n := tokencount.Items(req.Input) + tokencount.Tools(req.Tools)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.whole = append(p.whole, n)
}

func (p *tokenPrinter) event(ev kc.Event) {
	switch ev := ev.(type) {
	case kc.RequestSent:
		p.line(nil) // the one before it came to nothing, if its line is not there
		if p.n++; p.n == 1 {
			fmt.Fprintln(p.w, "request  turn    counted + estimated =    said    it had      off   all estimated      off")
		}
		p.said, p.more = &ev.Context, ev.Remaining
	case kc.ReplyReceived:
		p.line(ev.Reply.Usage)
	}
}

// line prints the line of the last request, if it is not there yet; u is what
// the server counted, nil if nothing.
func (p *tokenPrinter) line(u *codexapi.Usage) {
	s := p.said
	if s == nil {
		return
	}
	p.said = nil
	p.mu.Lock()
	var all int64
	if p.n <= len(p.whole) { // else it was stopped before it went
		all = p.whole[p.n-1]
	}
	p.mu.Unlock()
	had, off, offAll := "-", "", ""
	if u.Total() > 0 {
		is := int64(u.InputTokens)
		had, off, offAll = thousands(u.InputTokens), apart(s.Total(), is), apart(all, is)
		p.counted++
		p.off, p.offAll = max(p.off, distance(s.Total(), is)), max(p.offAll, distance(all, is))
		p.left = kc.ContextSize{Counted: int64(u.Total()), Window: s.Window}
	}
	fmt.Fprintf(p.w, "%7d  %4d  %9s + %9s = %7s   %7s  %7s   %13s  %7s\n", p.n, p.turn, thousands(int(s.Counted)), thousands(int(s.Estimated)),
		thousands(int(s.Total())), had, off, thousands(int(all)), offAll)
}

// apart is how far said is from is, in percent of is.
func apart(said, is int64) string { return fmt.Sprintf("%+.1f%%", 100*float64(said-is)/float64(is)) }

func distance(a, b int64) int64 { return max(a-b, b-a) }

func (p *tokenPrinter) done() {
	p.line(nil)
	if p.counted == 0 {
		fmt.Fprintf(p.w, "\n%s, none counted\n", plural(p.n, "request"))
		return
	}
	fmt.Fprintf(p.w, "\n%s: off by %s tokens at most; guessing at all of it, by %s\n", plural(p.n, "request"), thousands(int(p.off)), thousands(int(p.offAll)))
	p.goesIn()
	fmt.Fprintf(p.w, "%s of %s tokens used, %d%% left\n", thousands(int(p.left.Total())), thousands(int(p.left.Window)), p.left.PercentLeft())
}

// goesIn says how much more goes into the conversation. The number is another than the one
// that is printed after it, for that is what the window leaves, and this is up to where
// something is done about it. Lesson 106.
func (p *tokenPrinter) goesIn() {
	switch r := p.more; {
	case p.n == 0:
	case !r.Known:
		fmt.Fprintln(p.w, "how much more goes in is not known")
	case r.Then == compact.Ends:
		fmt.Fprintf(p.w, "as the last request went, about %s more went in; nothing makes room then\n", thousands(int(r.Tokens)))
	default:
		fmt.Fprintf(p.w, "as the last request went, about %s more went in before the conversation is made short\n", thousands(int(r.Tokens)))
	}
}
