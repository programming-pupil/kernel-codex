// Package engine is where kcodex's agent loop lives. Lesson 6 starts it
// with RunTurn, kcodex's counterpart of Codex's run_turn
// (core/src/session/turn.rs): send, run the tools the model calls, send the
// results back, and again, until the model has nothing more to ask for.
package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// Config is what a turn needs besides the conversation.
type Config struct {
	Model     model.Model // who answers
	ModelName string      // which model to ask for, e.g. "gpt-6-luna"
	Reasoning *codexapi.Reasoning

	// Tools are the descriptions the model sees. RunTool runs one call
	// the model makes and returns its result. It must always return one,
	// an error included ("error: …"): every call needs exactly one
	// function_call_output, and an error is something the model can read
	// and act on. The engine knows no tool by name. Each call runs in a
	// goroutine of its own; once ctx ends, the turn does not wait for it
	// (see RunTurn), so RunTool should give up then too.
	Tools   []codexapi.Tool
	RunTool func(ctx context.Context, call codexapi.Item) string

	// Notify, if set, hears what the turn does as it does it. It must not
	// change what it is given.
	Notify func(Event)

	// Pending, if set, takes what came in while the turn ran (input the
	// user steered in), oldest first, and leaves nothing behind. RunTurn
	// calls it before each request, and once more when a reply asks for
	// nothing more: what it takes is recorded after all the turn has
	// recorded so far, and the turn goes on. Codex: get_pending_input,
	// has_pending_input (core/src/session/input_queue.rs).
	Pending func() []codexapi.Item
}

func (cfg Config) notify(ev Event) {
	if cfg.Notify != nil {
		cfg.Notify(ev)
	}
}

// Event is something a turn tells its caller while it runs. The engine
// only reports; what to show, and how, is the caller's business. Codex's
// engine reports the same way, with events (EventMsg) that the TUI, exec
// and app-server each show in their own way.
type Event interface{ isEvent() }

// RequestSent: request N is going out with Input, the whole history.
type RequestSent struct {
	N     int
	Input []codexapi.Item
}

// ReplyReceived: request N came back whole and its items are recorded.
// FollowUp says whether the reply asks for another request. Input that
// came in while the turn ran may keep the turn going all the same: then
// InputRecorded comes before the next RequestSent.
type ReplyReceived struct {
	N        int
	Reply    *codexapi.Response
	FollowUp bool
}

// ToolStarted: a call is about to run; ToolDone follows once it has.
// Lesson 8 adds it for the people watching: a tool may take a while (a
// build, a test suite), and without it a caller can say what ran only
// after it ran. Codex reports both ends too: item/started when a command
// starts, item/completed when it exits.
type ToolStarted struct {
	Call codexapi.Item
}

// ToolDone: a call ran and its result is recorded. Aborted says the turn
// was stopped while it ran: Output says after how long, and the tool may
// still be running.
type ToolDone struct {
	Call    codexapi.Item
	Output  string
	Aborted bool
}

// InputRecorded: an item that came in while the turn ran (Config.Pending)
// is recorded; the next request carries it. This is when the model gets to
// see it, not before.
type InputRecorded struct {
	Item codexapi.Item
}

func (RequestSent) isEvent()   {}
func (ReplyReceived) isEvent() {}
func (ToolStarted) isEvent()   {}
func (ToolDone) isEvent()      {}
func (InputRecorded) isEvent() {}

// History is the conversation a turn reads and writes. *history.History
// is one; a session hands each turn a view of its own, which it can take
// back (Lesson 11).
type History interface {
	// Record appends items at the end.
	Record(items ...codexapi.Item)
	// ForPrompt returns every item, oldest first: the next request's input.
	ForPrompt() []codexapi.Item
}

// Result is how a turn ended.
type Result struct {
	// Requests counts the requests the turn sent.
	Requests int
	// LastMessage is what the model said last: the final answer of the
	// last reply, or, if it has none, the text it wrote; "" if it wrote
	// nothing. Codex hands back the last message too (last_agent_message).
	LastMessage string
}

// RunTurn runs one turn. It records the user's message, then goes round:
//
//  0. record what came in while the turn ran (Config.Pending), if any;
//  1. send the whole history as the next request;
//  2. record the reply's items, all of them, in the order they came;
//  3. run each function call, in order, and record its result;
//     ToolStarted and ToolDone tell the caller when each starts and ends;
//  4. if the reply asks for more (needsFollowUp), go back to 0; if not,
//     and nothing came in meanwhile, the turn is over; if something did,
//     record it and go back to 1.
//
// A turn that goes on with no message of its own passes userMessage "":
// then the turn starts with what Pending holds.
//
// The history is the only thing passed from one round to the next: each
// request is built from it afresh, and whatever the next request needs has
// to be recorded there.
//
// There is no cap on the rounds: a real task may take dozens of tools, and
// a cap would cut it off halfway. The caller stops a turn through ctx, with
// a deadline or a cancel. Codex's run_turn has no cap either.
//
// An error ends the turn and comes back as it is; nothing is retried. The
// history stays good to send, so the user can carry on: a failed request
// records nothing, and every call recorded gets its result before the next
// request goes out.
//
// Stopped through ctx, the turn waits for no tool. The call running is
// left behind, its result "aborted by user after N.Ns"; the calls after it
// do not run, and get "aborted before dispatch". Every call still has its
// result, and the turn returns ctx's error at once, sending no more
// requests. Codex records the same two results (core/src/tools/
// parallel.rs).
func RunTurn(ctx context.Context, cfg Config, h History, userMessage string) (Result, error) {
	if userMessage != "" {
		h.Record(codexapi.UserMessage(userMessage)) // a user message starts a turn
	}
	var res Result
	for {
		if err := ctx.Err(); err != nil {
			return res, err // stopped: a request now would only fail
		}
		recordPending(cfg, h) // after this round's results: they are all recorded
		res.Requests++
		input := h.ForPrompt()
		cfg.notify(RequestSent{N: res.Requests, Input: input})
		reply, err := complete(ctx, cfg, input)
		if err != nil {
			return res, err
		}
		h.Record(reply.Output...)
		followUp := needsFollowUp(reply)
		cfg.notify(ReplyReceived{N: res.Requests, Reply: reply, FollowUp: followUp})
		calls := reply.FunctionCalls()
		for i, call := range calls {
			if ctx.Err() != nil {
				for _, c := range calls[i:] {
					h.Record(codexapi.FunctionCallOutput(c.CallID, abortedBeforeDispatch))
				}
				return res, ctx.Err()
			}
			cfg.notify(ToolStarted{Call: call})
			out, aborted := runTool(ctx, cfg, call)
			h.Record(codexapi.FunctionCallOutput(call.CallID, out))
			cfg.notify(ToolDone{Call: call, Output: out, Aborted: aborted})
		}
		if !followUp {
			if recordPending(cfg, h) == 0 {
				res.LastMessage = lastMessage(reply)
				return res, nil
			}
			// Something came in while the reply was on its way: the model
			// has not seen it, so the turn is not over.
		}
	}
}

// Lesson 11: a turn stopped through ctx waits for no tool, and every call
// still gets its result.

// abortedBeforeDispatch is the result of a call that never ran: the turn
// was stopped before its turn came. Codex's words.
const abortedBeforeDispatch = "aborted before dispatch"

// runTool runs one call in a goroutine of its own and waits for its
// result, or for ctx to end, whichever comes first. If ctx ends first, it
// waits no more: the result says the call was aborted, and after how long
// (0.1s at least, as Codex says it). The tool goroutine is left behind,
// still running; that is safe, since all it holds is a channel with room
// for its result, which nobody reads: it cannot touch the history, or
// report.
func runTool(ctx context.Context, cfg Config, call codexapi.Item) (output string, aborted bool) {
	start := time.Now()
	done := make(chan string, 1) // room for the result: a tool left behind can still hand it in, and exit
	go func() { done <- cfg.RunTool(ctx, call) }()
	select {
	case out := <-done:
		return out, false
	case <-ctx.Done():
		return fmt.Sprintf("aborted by user after %.1fs", max(time.Since(start).Seconds(), 0.1)), true
	}
}

// needsFollowUp reports whether reply asks for another request, for one of
// two reasons: the model called a tool and waits for the result, or it
// called none but said it is not done (end_turn false). A server that
// sends no end_turn, like the OpenAI API, leaves it to the calls. Codex
// decides the same way (needs_follow_up). The third reason, input that
// came in while the turn ran, is not the reply's to say: RunTurn weighs
// it, with recordPending.
func needsFollowUp(reply *codexapi.Response) bool {
	if len(reply.FunctionCalls()) > 0 {
		return true
	}
	return reply.EndTurn != nil && !*reply.EndTurn
}

// Lesson 12: input that comes in while the turn runs waits in the turn's
// own buffer; the turn records it, before the next request.

// recordPending records what Config.Pending takes, in order, each with
// InputRecorded, and says how many it recorded. Codex records them the
// same way, at the top of each round of run_turn (core/src/session/
// turn.rs), and sends one more request if any wait once a reply is in
// (needs_follow_up = model_needs_follow_up || has_pending_input).
func recordPending(cfg Config, h History) int {
	if cfg.Pending == nil {
		return 0
	}
	items := cfg.Pending()
	for _, it := range items {
		h.Record(it)
		cfg.notify(InputRecorded{Item: it})
	}
	return len(items)
}

// complete sends one request and reads the whole reply.
func complete(ctx context.Context, cfg Config, input []codexapi.Item) (*codexapi.Response, error) {
	s, err := cfg.Model.Stream(ctx, model.Prompt{
		Model:     cfg.ModelName,
		Input:     input,
		Tools:     cfg.Tools,
		Reasoning: cfg.Reasoning,
	})
	if err != nil {
		return nil, err
	}
	return model.Collect(s)
}

func lastMessage(reply *codexapi.Response) string {
	if answer := reply.FinalAnswer(); answer != "" {
		return answer
	}
	return reply.OutputText()
}
