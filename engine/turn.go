// Package engine is where kcodex's agent loop lives. Lesson 6 starts it
// with RunTurn, kcodex's counterpart of Codex's run_turn
// (core/src/session/turn.rs): send, run the tools the model calls, send the
// results back, and again, until the model has nothing more to ask for.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Config is what a turn needs besides the conversation.
type Config struct {
	Model     model.Model // who answers
	ModelName string      // which model to ask for, e.g. "gpt-6-luna"
	Reasoning *codexapi.Reasoning
	// ServiceTier and Text go into each request as they are: what the
	// model's catalog entry lets through (Lesson 24). "" and nil: none.
	ServiceTier string
	Text        *codexapi.TextControls
	// ResponsesLite asks for the requests in Responses Lite's way: what
	// the model's catalog entry says (Lesson 25). The Model does the
	// rest; Tools stay as they are.
	ResponsesLite bool
	// Declared: the history tells the model of Tools, those the server runs
	// left out (model.Prompt.Declared). Lesson 85.
	Declared bool
	// AccessProgram, if not "", goes with each request of the turn, the
	// retries included: the access program to run under
	// (model.Prompt.AccessProgram). The session picks it as the turn
	// starts (Lesson 37). "": none is sent.
	AccessProgram string
	// CacheKey, if not "", goes with each request of the session, from
	// its first to its last: what the server keeps them under in its
	// prompt cache (model.Prompt.CacheKey). Lesson 77.
	CacheKey string
	// CacheTTL goes with each request too (model.Prompt.CacheTTL). Lesson
	// 77.
	CacheTTL string

	// Tools are the descriptions the model sees. RunTool runs one call
	// the model makes and returns its result. It must always return one,
	// an error included ("error: …"): every call needs exactly one
	// function_call_output, and an error is something the model can read
	// and act on. The engine knows no tool by name. Each call runs in a
	// goroutine of its own; once ctx ends, the turn does not wait for it
	// (see RunTurn), so RunTool should give up then too. With Parallel
	// set, several calls may run at once: RunTool must allow that.
	Tools   []codexapi.Tool
	RunTool func(ctx context.Context, call codexapi.Item) string
	// RunCall, if set, runs the calls instead of RunTool, as RunTool
	// says, and says besides whether the call succeeded. The model never
	// sees that: it reads the output, which must say so itself. The
	// program does, in ToolDone.Success, and need not guess it from the
	// output. Codex keeps it the same way, beside the output it sends
	// (FunctionCallOutputPayload's success). Lesson 49.
	RunCall func(ctx context.Context, call codexapi.Item) (output string, success bool)
	// RunOutput, if set, runs the calls instead of either, as RunCall
	// says; its result need not be text alone: it may have pictures in
	// it (codexapi.Result). The engine hands it on as it is. Lesson 59.
	RunOutput func(ctx context.Context, call codexapi.Item) (out codexapi.Result, success bool)
	// ToolChoice, if not nil, says which of Tools the model may call
	// (codexapi.ToolChoice): sent with each request of the turn until a
	// reply has calls in it. Then one that makes the model call (Forces)
	// is dropped, and the requests after it leave the field out: kept, it
	// would make the model call again, and never answer. "none", and
	// allowed tools with mode auto, stay: they make no call. RunTurn
	// checks it against Tools before it records anything, and returns
	// what the server would refuse. Codex sends "auto" always. Lesson 49.
	ToolChoice *codexapi.ToolChoice
	// ParallelToolCalls, if not nil, is sent as parallel_tool_calls:
	// false, each reply holds one call at most. Nil leaves it out, and the
	// server takes true. It says what the model may ask for in one reply;
	// Parallel says which of the calls asked for may run at once. It
	// changes the head of the request (OpenAI's prompt caching guide
	// lists it), so the server's cache of an earlier request with the
	// other value does not serve: keep it the same for a conversation.
	// Lesson 49.
	ParallelToolCalls *bool

	// Process says when the turn takes up the items of a reply: once it
	// is whole (AfterComplete, the zero value), or as each one comes in
	// (Streaming). Lesson 13.
	Process ProcessMode

	// Parallel, if set, says whether calls to the tool named may run
	// alongside other calls. If it is not set, or says no, a call runs
	// alone: it waits for the calls before it to finish, and the calls
	// after it wait for it. Calls start in the order the model made them,
	// whatever they wait for. Codex asks each tool the same question
	// (supports_parallel_tool_calls), and the answer is no unless the
	// tool says yes. Lesson 13.
	Parallel func(tool string) bool

	// FinishesOnCancel, if set, says whether the tool named finishes its
	// calls itself when the turn is stopped. For a call of such a tool
	// still running then, the turn waits for its own result, instead of
	// writing "aborted by user after N.Ns" for it: only the tool knows how
	// far it got. Such a tool must return soon once ctx ends. Codex's
	// finishes_on_cancellation. Lesson 49.
	FinishesOnCancel func(tool string) bool

	// MakesCalls, if set, says of the tool named that what it does is to
	// have other calls run, or to wait for some: it needs no place on the
	// Floor. Its calls take theirs. Lesson 72.
	MakesCalls func(tool string) bool

	// Floor says which calls may run at the same time. nil: the turn has one
	// of its own. A session whose scripts outlive a turn (Outlive) gives the
	// same one to all its turns. Lesson 72.
	Floor *Floor

	// Approval, if set, says of a call what somebody would have to agree to
	// before it runs, or that nobody need be asked (approval.Free). It is
	// called as the call is to start, and once more when somebody agreed to it,
	// by any goroutine, and must return at once. Not set: each call has to be
	// agreed to, by its name and its arguments. Lesson 110.
	Approval func(ctx context.Context, call codexapi.Item) approval.Request
	// Approve, if set, is given each call that is not free, before it runs,
	// and returns what asks about it; nil: this one may run at once. It is
	// called in the order the calls would start in, and returns at once; ask is
	// called next, always, in a goroutine of its own, and takes as long as it
	// takes, but returns soon once ctx ends. A call that is another by the time
	// it is agreed to, for a file it runs was written anew, is given to Approve
	// again. If ok, the call runs; if not, it never does, and refuse is what the
	// model reads in the place of its result. Not set: every call runs, and
	// nobody is asked. Lesson 110.
	Approve func(ctx context.Context, call codexapi.Item, r approval.Request) (ask func(ctx context.Context) (ok bool, refuse string))

	// Watch, if set, follows the calls of custom tools while the model
	// writes them: for a call to the tool named it returns a function
	// that is given the input piece by piece, and returns what there is
	// to say of it ("" for nothing), which ToolWriting reports; nil: the
	// tool has nothing to say. It must return soon: the reply waits.
	// Codex's create_diff_consumer. Lesson 56.
	Watch func(tool string) func(piece string) string

	// Retool, if set, is asked before each request which tools it is to
	// have: nil, those of the one before; else these, from this request on
	// (Toolset). So the tools change between two requests, never within
	// one: the calls of a reply, those still waiting for their turn too,
	// are run by the tools its request described. No call runs while
	// Retool is asked. Codex captures the tools of each step the same way
	// (capture_step_context, built_tools: core/src/session/turn.rs), but
	// a request sent again after an error has those of the first try; here
	// it is a request like any other. Lesson 67.
	Retool func() *Toolset

	// Notify, if set, hears what the turn does as it does it, one thing at
	// a time. It must not change what it is given.
	Notify func(Event)

	// ModelsETag, if set, is given the ETag of the model catalog in force
	// at the server, each time a reply comes with one
	// (codexapi.ModelsETag). It must return soon: the reply waits. Codex
	// waits there for the catalog to be fetched again, if it changed;
	// kcodex's session fetches it on the side (Lesson 34).
	ModelsETag func(etag string)

	// Billed, if set, is told of each request what it cost, once, as soon as
	// that is known: one Bill for each RequestSent. It comes before the
	// ReplyReceived of a reply that was whole. It must return soon, and may
	// not call back into the turn. Lesson 89.
	Billed func(Bill)

	// Pending, if set, takes what came in while the turn ran (input the
	// user steered in), oldest first, and leaves nothing behind. RunTurn
	// calls it before each request, and once more when a reply asks for
	// nothing more: what it takes is recorded after all the turn has
	// recorded so far, and the turn goes on. Codex: get_pending_input,
	// has_pending_input (core/src/session/input_queue.rs).
	Pending func() []codexapi.Item

	// Remind, if set, is asked before each request, one that goes again
	// included, for what the model should read last, the time, say: items
	// is the history, all that came in recorded. What it returns is
	// recorded, with InputRecorded, and stays there: the next request
	// starts with the same items as this one. Lesson 68.
	Remind func(items []codexapi.Item) []codexapi.Item

	// FilterGuidance, if not "", is what the model is told when a content
	// filter stops its answer: its catalog entry's words
	// (fragment.FilterWords). "": kcodex's own. Lesson 79.
	FilterGuidance string

	// Preempt, if set, says input came in that the model has not seen. A
	// value on it while a reply comes in, and the turn stops waiting for
	// that reply: it closes the stream and drops the rest of the reply;
	// what came in before stays as Process says (AfterComplete keeps
	// nothing, Streaming keeps the items that came, and their calls run to
	// the end); then the turn sends its next request, which carries the
	// input (Pending). Only the reading stops: calls running go on, and once
	// a reply is whole, the value waits for the next one. So whoever sends
	// on it must take the value back when Pending takes the input, or the
	// next request is cut short for input it already carries. Codex does the
	// same with its instant_interrupt feature: a token per request
	// (StepContext.preempt in core/src/session/step_context.rs) that user
	// input cancels. Lesson 14.
	Preempt <-chan struct{}

	// Retry says what the turn does when a request fails for a reason
	// that may pass (model.Classify): wait, then send it again, built
	// afresh from the history. The zero value never retries. Lesson 15.
	Retry Retry

	// Meta, if not nil, goes with each request of the turn: who asks,
	// which session, which turn (model.Prompt.Meta). The engine does not
	// read it. Lesson 30.
	Meta *model.Metadata

	// turnState is the turn's sticky routing: RunTurn makes one, and each
	// of its requests carries it, the retries and the one after input came
	// in included (model.Prompt.TurnState). Lesson 30.
	turnState *codexapi.TurnState

	// notes is what the turn has told its caller once and will not tell
	// again (a reroute, a verification recommended). RunTurn makes one.
	// Lesson 36.
	notes *turnNotes

	// Pause, if set, is asked before each request but the first that RunTurn
	// sends, one that goes again included, whether the turn is to stop here for
	// a moment: RunTurn then returns, without an error, and Result.Paused is
	// where it is. What came in (Pending) is still there, for the request after.
	// Lesson 96.
	Pause func() bool
	// From, if not nil, is where the turn paused: RunTurn goes on from there,
	// and counts on from Paused.Requests. Lesson 96.
	From *Paused

	// readOnly: the reply is read, and that is all (Ask). Lesson 95.
	readOnly bool
}

// ProcessMode says when a turn takes up the items of a reply. Codex has
// the same two, as the setting [responses] process_mode.
type ProcessMode int

const (
	// AfterComplete takes up a reply once it is whole: it records the
	// items, then runs the calls. A reply cut short records nothing, and
	// runs nothing. Lessons 6 to 12 ran every turn this way. Codex's
	// after_complete_response.
	AfterComplete ProcessMode = iota
	// Streaming takes up each item the moment it comes in: it records it,
	// and if it is a call, starts it, while the model is still writing
	// the rest of the reply. A reply cut short keeps what came in, and the
	// calls that came run to the end. Codex's streaming, its default.
	Streaming
)

func (m ProcessMode) String() string {
	if m == Streaming {
		return "streaming"
	}
	return "after-complete"
}

// Event is something a turn tells its caller while it runs. The engine
// only reports; what to show, and how, is the caller's business. Codex's
// engine reports the same way, with events (EventMsg) that the TUI, exec
// and app-server each show in their own way.
type Event interface{ isEvent() }

// RequestSent: request N is going out with Input, the whole history. Model
// and Effort are what it asks for, Effort "" for none: the settings of
// the turn, the same for each of its requests (Lesson 23). Summary and
// ServiceTier too, "" for none (Lesson 24), and AccessProgram (Lesson
// 37). ToolChoice is the tool_choice it carries, nil for none: unlike the
// rest, it may change within the turn (Lesson 49).
type RequestSent struct {
	N             int
	Input         []codexapi.Item
	Model         string
	Effort        string
	Summary       string
	ServiceTier   string
	AccessProgram string
	ToolChoice    *codexapi.ToolChoice
	// Context is about how many tokens the request has, and how many its model
	// takes: the session that runs the turn works it out, before it goes. Zero
	// for a turn run without a session. Lesson 88.
	Context tokencount.Size
	// Remaining is about how many more may come before the conversation is made short, or the
	// turn ends for want of room. The session works that out too. Lesson 106.
	Remaining compact.Remaining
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

// ItemReceived: in Streaming mode, item came in as part of reply N and is
// recorded. ReplyReceived still follows once the reply is whole. In
// AfterComplete mode it is not sent: ReplyReceived brings all the items at
// once. Lesson 13.
type ItemReceived struct {
	N    int
	Item codexapi.Item
}

// ToolWriting: the model is still writing Call, a custom tool's, and News
// is what can be told of it so far, in the tool's words: the file a patch
// has got to. Nothing has run, and the call may never come whole: it is
// for whoever is waiting to see. Lesson 56.
type ToolWriting struct {
	Call codexapi.Item // as it began: no input yet
	News string
}

// ToolStarted: a call runs now; ToolDone follows once it has. One that has to
// be agreed to first starts only then, and if it is not, it has neither, but a
// ToolRefused (Lesson 110).
// Lesson 8 adds it for the people watching: a tool may take a while (a
// build, a test suite), and without it a caller can say what ran only
// after it ran. Codex reports both ends too: item/started when a command
// starts, item/completed when it exits.
//
// Parent is "" for a call of the model's. A call may make calls itself, a
// script does: then it is the id of the one that made this. Lesson 70.
type ToolStarted struct {
	Call   codexapi.Item
	Parent string
}

// ToolDone: a call ran. Its result is recorded by then if it can be: the
// reply is whole and the calls before it have theirs. If not, it is
// recorded as soon as it can, and before the next request, for results go
// into the history in the order of the calls (Lesson 13). Aborted says the
// turn was stopped while it ran: Output says after how long, and the tool
// may still be running.
//
// A call made by another, Parent (ToolStarted), is not in the history, nor
// is its result: this event is all that is ever heard of it. Its ToolDone
// comes before its parent's, but for one that outlives it (Outlive): that
// may come after the turn is over. Lesson 72.
type ToolDone struct {
	Call   codexapi.Item
	Parent string
	Output string // text only: "[image]" where a picture is (Result.String)
	// Parts is the whole result when it is not text alone, as the tool
	// gave it; nil when Output is all of it. Lesson 59.
	Parts   []codexapi.ContentPart
	Aborted bool
	// Success says whether the call succeeded, as Config.RunCall said;
	// nil if nobody said: the call ran through Config.RunTool, or was
	// aborted. Lesson 49.
	Success *bool
}

// Preempted: input came in while reply N was on its way (Config.Preempt),
// and the turn stopped waiting for it. Kept says how many of the reply's
// items were recorded: those that came before, in Streaming mode; none in
// AfterComplete mode. The calls among them run to the end, and the next
// request carries the input. No ReplyReceived comes for reply N: it never
// came whole. Lesson 14.
type Preempted struct {
	N    int
	Kept int
}

// InputRecorded: an item that came in while the turn ran (Config.Pending)
// is recorded; the next request carries it. This is when the model gets to
// see it, not before. The session reports a configuration_update it
// records as the turn starts the same way (Lesson 24), and what a script
// said since the last turn (codexapi.Item.Notice, Lesson 73).
type InputRecorded struct {
	Item codexapi.Item
}

func (RequestSent) isEvent()   {}
func (ReplyReceived) isEvent() {}
func (ItemReceived) isEvent()  {}
func (Preempted) isEvent()     {}
func (ToolWriting) isEvent()   {}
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
	// Requests counts the requests the turn sent, up to a pause too
	// (Config.From).
	Requests int
	// LastMessage is what the model said last: the final answer of the
	// last reply, or, if it has none, the text it wrote; "" if it wrote
	// nothing. Codex hands back the last message too (last_agent_message).
	LastMessage string
	// Paused, if not nil: the turn is not over, it stopped for a moment
	// (Config.Pause). Lesson 96. With an error, the server found the last request
	// too long: whoever makes the conversation shorter may go on from there. Lesson 97.
	// Or it could not open something in it that only a server can: whoever has it do
	// without that may (Lesson 103, model.AsUnreadable).
	Paused *Paused
}

// RunTurn runs one turn. It records the user's message, then goes round:
//
//  0. record what came in while the turn ran (Config.Pending), if any,
//     and take the tools the request is to have (Config.Retool, Lesson 67);
//  1. send the whole history as the next request;
//  2. record the reply's items, all of them, in the order they came;
//  3. run the function calls and record their results, in the order of
//     the calls; ToolStarted and ToolDone tell the caller when each
//     starts and ends;
//  4. if the reply asks for more (needsFollowUp), go back to 0; if not,
//     and nothing came in meanwhile, the turn is over; if something did,
//     record it and go back to 1.
//
// Steps 2 and 3 run as Config.Process says: one after the other, once the
// reply is whole (AfterComplete), or side by side, each item taken up the
// moment it comes in (Streaming). Either way, a call starts only when
// Config.Parallel lets it, and the results go in after all the reply's
// items, in the order of the calls (Lesson 13).
//
// A turn that goes on with no message of its own passes userMessage "":
// then the turn starts with what Pending holds.
//
// The history is the only thing passed from one round to the next: each
// request is built from it afresh, and whatever the next request needs has
// to be recorded there. Besides, for the server and not the model, all the
// requests of a turn carry one sticky routing state, made as RunTurn
// starts: a token the server gave the turn goes back with each request
// after it, and the next turn starts without one (Lesson 30).
//
// There is no cap on the rounds: a real task may take dozens of tools, and
// a cap would cut it off halfway. The caller stops a turn through ctx, with
// a deadline or a cancel. Codex's run_turn has no cap either.
//
// A failed request records nothing; a reply cut short records nothing in
// AfterComplete mode, and what came in, with the results of its calls, in
// Streaming mode. Either way the history stays good to send, for every
// call recorded has its result. With Config.Retry, a request that failed
// for a reason that may pass is sent again after a wait (Retrying), built
// afresh from that history like any request: in Streaming mode it carries
// what came in, and the model goes on from there (Lesson 15). The wait
// ends early if ctx ends, or if input comes in (Config.Preempt): then the
// next request carries it at once. Any other error, or one tried Max
// times, ends the turn and comes back as it is.
//
// Input that comes in while a reply is on its way waits for the reply, and
// goes into the request after it. With Config.Preempt, it does not wait:
// the turn stops taking up that reply (Preempted), keeps what Process says,
// and sends the next request at once, carrying the input (Lesson 14).
//
// With Config.ToolChoice, the requests carry it until a reply has calls in
// it; one that makes the model call is then dropped for the rest of the
// turn, and the next turn starts with it again (Lesson 49).
//
// Stopped through ctx, the turn waits for no tool. The calls running are
// left behind, each with the result "aborted by user after N.Ns"; the calls
// that never started get "aborted before dispatch". Every call still has
// its result, and the turn returns ctx's error at once, sending no more
// requests. Codex records the same two results (core/src/tools/
// parallel.rs).
func RunTurn(ctx context.Context, cfg Config, h History, userMessage string) (Result, error) {
	// Lesson 49: a tool_choice the server would refuse, before anything is recorded
	if err := cfg.ToolChoice.Check(cfg.Tools); err != nil {
		return Result{}, err
	}
	sent := cfg.goOn() // Lesson 96
	if cfg.Floor == nil {
		cfg.Floor = NewFloor()
	}
	defer cfg.Floor.turn()() // Lesson 72
	if userMessage != "" {
		h.Record(codexapi.UserMessage(userMessage)) // a user message starts a turn
	}
	res := Result{Requests: sent}
	called := cfg.From != nil && cfg.From.called
	var t tries // of the request going out
	for {
		if err := ctx.Err(); err != nil {
			return res, err // stopped: a request now would only fail
		}
		// Lesson 96: before what came in is taken. It is for the request that goes
		// out, not for what is done before that.
		if cfg.Pause != nil && res.Requests > sent && cfg.Pause() {
			res.Paused = &Paused{Requests: res.Requests, state: cfg.turnState, notes: cfg.notes, called: called}
			return res, nil
		}
		recordPending(cfg, h) // after this round's results: they are all recorded
		// Lesson 67: after what came in. Whoever puts in new tools and then
		// says "now you can" means a request that has both.
		if err := cfg.retool(); err != nil {
			return res, err
		}
		if cfg.Remind != nil { // Lesson 68
			record(cfg, h, cfg.Remind(h.ForPrompt()))
		}
		res.Requests++
		input := h.ForPrompt()
		cfg.notify(cfg.requestSent(res.Requests, input))
		reply, preempted, err := sample(ctx, cfg, h, res.Requests, input)
		if err != nil {
			if ctx.Err() != nil {
				return res, err
			}
			if model.ContentFiltered(err) { // Lesson 36: whether it goes again or not
				it := fragment.Filtered()
				if cfg.FilterGuidance != "" { // Lesson 79
					it = fragment.FilteredSaying(cfg.FilterGuidance)
				}
				h.Record(it)
				cfg.notify(InputRecorded{Item: it})
			}
			ev, at, ok := t.next(cfg.Retry, err)
			if ok {
				ev.N = res.Requests
				cfg.notify(ev)
			} else if at, ok = fallBack(cfg, err); ok { // Lesson 32
				cfg.notify(FellBack{N: res.Requests, Err: err})
				t = tries{} // the other way, its tries from zero
			} else {
				_, long := model.AsTooLong(err)    // Lesson 97
				_, shut := model.AsUnreadable(err) // Lesson 103
				if long || shut {
					res.Paused = &Paused{Requests: res.Requests, state: cfg.turnState, notes: cfg.notes, called: called}
				}
				return res, err
			}
			switch waitUntil(ctx, cfg.Preempt, at) {
			case stopped:
				return res, ctx.Err()
			case steeredIn:
				cfg.notify(RetryPreempted{N: res.Requests})
				t = tries{} // the next request carries the input: a new one
			}
			continue // built afresh from the history, as every request is
		}
		t = tries{}
		if preempted {
			continue // the input that came in goes into the next request
		}
		// Lesson 49: it has called; now it may answer
		if len(reply.ToolCalls()) > 0 {
			called = true
			if cfg.ToolChoice.Forces() {
				cfg.ToolChoice = nil
			}
		}
		if !needsFollowUp(reply) {
			if recordPending(cfg, h) == 0 {
				res.LastMessage = lastMessage(reply)
				return res, nil
			}
			// Something came in while the reply was on its way: the model
			// has not seen it, so the turn is not over.
		}
	}
}

// requestSent says that request n of a turn of cfg goes out with input.
func (cfg Config) requestSent(n int, input []codexapi.Item) RequestSent {
	sent := RequestSent{N: n, Input: input, Model: cfg.ModelName, ServiceTier: cfg.ServiceTier,
		AccessProgram: cfg.AccessProgram, ToolChoice: cfg.ToolChoice}
	if cfg.Reasoning != nil {
		sent.Effort, sent.Summary = cfg.Reasoning.Effort, cfg.Reasoning.Summary
	}
	return sent
}

// prompt is the request of a turn of cfg that carries input. A warmup is
// built the same way (Prewarm), so that the request after it can carry on
// from it.
func (cfg Config) prompt(input []codexapi.Item) model.Prompt {
	return model.Prompt{
		Model:         cfg.ModelName,
		Input:         input,
		Tools:         cfg.Tools,
		ToolChoice:    cfg.ToolChoice,
		Reasoning:     cfg.Reasoning,
		ServiceTier:   cfg.ServiceTier,
		Text:          cfg.Text,
		ResponsesLite: cfg.ResponsesLite,
		Declared:      cfg.Declared, // Lesson 85
		AccessProgram: cfg.AccessProgram,
		CacheKey:      cfg.CacheKey, // Lesson 77
		CacheTTL:      cfg.CacheTTL,
		Meta:          cfg.Meta,
		TurnState:     cfg.turnState,

		ParallelToolCalls: cfg.ParallelToolCalls, // Lesson 49
	}
}

// Prewarm has cfg.Model get ready for the next turn, if it can
// (model.Prewarmer): it hands over the request the turn would send first,
// but for the user's message: the history h, the tools, the settings.
// It returns once the model is ready, or gave up; a model that cannot get
// ready ahead returns nil at once. Codex builds its warmup from a turn's
// context the same way, with the same build_prompt as a turn's request
// (core/src/session/startup_prewarm.rs). Lesson 33.
func Prewarm(ctx context.Context, cfg Config, h History) error {
	w, ok := cfg.Model.(model.Prewarmer)
	if !ok {
		return nil
	}
	sent, err := w.Prewarm(ctx, cfg.prompt(h.ForPrompt()))
	if sent != nil {
		cfg.billed(warmed(ctx, cfg, sent, err)) // Lesson 89
	}
	return err
}

// Lesson 13: the calls of a reply go through a pipeline. A goroutine of
// its own reads the stream (model.Feed); each call runs in a goroutine of
// its own; the turn's goroutine waits for all of them in one select, and is
// the only one that records, reports, and says which call may start.

// sample sends request n and takes up its reply: records its items, runs
// its calls, records their results. It returns the reply once every call
// recorded has its result; preempted says input came in before the reply
// was whole, and the reply was dropped (Lesson 14).
func sample(ctx context.Context, cfg Config, h History, n int, input []codexapi.Item) (_ *codexapi.Response, preempted bool, _ error) {
	ctx, cancel := context.WithCancel(ctx) // the calls end with this request
	defer cancel()
	// The stream ends with the request too, or sooner, when input comes in
	// (Lesson 14): reading stops, the calls go on.
	readCtx, stopReading := context.WithCancel(ctx)
	defer stopReading()
	s, err := cfg.Model.Stream(readCtx, cfg.prompt(input))
	if err != nil {
		b := opened(cfg, n) // Lesson 89
		switch b.Ending = CutOff; {
		case model.NotTaken(err):
			b.Ending = NotTaken
		case ctx.Err() != nil:
			b.Ending = Stopped
		}
		cfg.billed(b)
		return nil, false, err
	}
	r := &round{ctx: ctx, cfg: cfg, h: h, n: n, account: opened(cfg, n), finished: make(chan finished), stop: make(chan struct{}),
		entered: make(chan *call), asked: make(chan asked), nestedDone: make(chan struct{}, 1)}
	defer r.vacate()
	defer close(r.stop)
	events := model.Feed(s, r.stop)
	defer r.bill(CutOff) // Lesson 89: if none of the ways out below has
	var cut error        // the error that cut the reply short, once the calls that came are done
	for !r.whole || r.recorded < len(r.calls) || r.left.Load() > 0 {
		var next <-chan model.Received
		var preempt <-chan struct{}
		if !r.whole {
			next = events // only while more may come
			preempt = cfg.Preempt
		}
		// Input that came in goes before any event already waiting: with
		// both ready, a select picks one at random, and the turn could take
		// up more of a reply the user has spoken over, Completed too, and
		// start its calls (Lesson 14).
		select {
		case <-preempt:
			r.preempt(stopReading, events)
			continue
		default:
		}
		select {
		case <-ctx.Done():
			r.drop(events, Stopped)
			r.abort()
			return nil, false, ctx.Err()
		case <-preempt:
			r.preempt(stopReading, events)
		case c := <-r.entered: // Lesson 72
			r.begin(c)
		case a := <-r.asked: // Lesson 110
			r.decided(ctx, a)
		case <-r.nestedDone: // Lesson 70
		case f := <-r.finished:
			r.finish(f)
		case got := <-next:
			if got.Err != nil {
				if ctx.Err() != nil {
					r.broke(got.Err, Stopped)
					r.abort() // the read failed because the turn was stopped
					return nil, false, ctx.Err()
				}
				r.broke(got.Err, CutOff)
				cut = got.Err
				if errors.Is(cut, io.EOF) {
					cut = model.ErrStreamClosed // io.EOF before Completed
				}
				if cfg.Process == AfterComplete {
					return nil, false, cut // nothing recorded, nothing started
				}
				r.whole = true // no more calls will come; those that did, run
				r.admit(r.start)
				r.flush()
				continue
			}
			r.take(got.Event)
		}
	}
	if cut != nil {
		return nil, false, cut
	}
	return &r.reply, r.preempted, nil
}

// round is one request of a turn, from the turn's goroutine's view: the
// reply as it comes in, and its calls. Only that goroutine touches it.
type round struct {
	ctx context.Context
	cfg Config
	h   History
	n   int

	// The request's bill, and what of the reply came in: the items done, and
	// what there is of the one after them. Lesson 89.
	account Bill
	closed  bool
	wrote   int64
	piece   strings.Builder

	reply     codexapi.Response
	whole     bool // the reply is in, or cut short: no more calls will come
	preempted bool // input came in before the reply was whole (Lesson 14)

	writing codexapi.Item             // the custom call the model is writing (Lesson 56)
	watch   func(piece string) string // what follows it; nil: nothing does

	gate         // the calls, in the order the model made them
	recorded int // calls[:recorded] have their results recorded

	finished chan finished // a call's goroutine hands in its result here
	entered  chan *call    // a call that had to wait may start (Lesson 72)
	asked    chan asked    // somebody said whether a call may run (Lesson 110)
	stop     chan struct{} // closed when the round is over

	// left is how many of the calls that calls made (Lesson 70) the turn
	// waits for; nestedDone has something in it when one more is over.
	left       atomic.Int32
	nestedDone chan struct{}
}

type call struct {
	item     codexapi.Item
	parallel bool
	started  time.Time        // zero until it starts
	asking   bool             // it is its turn, and somebody has to agree first (Lesson 110)
	let      approval.Request // what was decided about, as it starts (Lesson 112)
	done     bool
	output   codexapi.Result // Lesson 59: a string up to then
	place    *place          // on the floor; nil: it needs none (Lesson 72)
	made     int             // how many calls it has made itself

	// Of a call that another one made (Lesson 70).
	parent   *call
	ctx      context.Context
	outlives bool          // the turn does not wait for it (Lesson 72)
	replied  chan finished // its result, for parent
}

type finished struct {
	c       *call
	output  codexapi.Result
	success *bool // nil: RunTool, which does not say (Lesson 49)
	aborted bool  // a nested call that was stopped
	refused bool  // one that was not agreed to, and never ran (Lesson 110)
}

// take takes up one event of the reply.
func (r *round) take(ev codexapi.Event) {
	r.follow(ev) // Lesson 89
	switch ev := ev.(type) {
	case codexapi.ModelsETag: // Lesson 34
		if r.cfg.ModelsETag != nil {
			r.cfg.ModelsETag(ev.ETag)
		}
	case codexapi.ServerModel: // Lesson 36
		r.serverModel(ev.Model)
	case codexapi.VerificationRecommended: // Lesson 36
		r.verification(ev.Programs)
	case codexapi.SafetyBuffering: // Lesson 36
		r.cfg.notify(SafetyBuffering{N: r.n, Model: r.cfg.ModelName, SafetyBuffering: ev})
	case codexapi.Created:
		r.reply.ID = ev.ResponseID
	case codexapi.OutputItemAdded: // Lesson 56
		r.writing, r.watch = ev.Item, nil
		if r.cfg.Watch != nil && ev.Item.Type == "custom_tool_call" {
			r.watch = r.cfg.Watch(ev.Item.QualifiedName())
		}
	case codexapi.CustomToolCallInputDelta: // Lesson 56
		if r.watch != nil && ev.ItemID == r.writing.ID {
			if news := r.watch(ev.Delta); news != "" {
				r.cfg.notify(ToolWriting{Call: r.writing, News: news})
			}
		}
	case codexapi.OutputItemDone:
		ev.Item.Notes = nil // who wrote what is not for a Model to say, whoever made it (Lesson 87)
		r.reply.Output = append(r.reply.Output, ev.Item)
		if r.cfg.Process == Streaming {
			r.h.Record(ev.Item) // first the call, then, later, its result
			r.cfg.notify(ItemReceived{N: r.n, Item: ev.Item})
			if ev.Item.IsToolCall() {
				r.add(ev.Item)
				r.admit(r.start)
			}
		}
	case codexapi.Completed:
		r.reply.Status = "completed"
		r.reply.Usage = ev.Usage
		r.reply.Reasoning = ev.Reasoning
		r.reply.InputTransformations = ev.InputTransformations
		r.reply.EndTurn = ev.EndTurn
		if r.cfg.Process == AfterComplete && !r.cfg.readOnly {
			r.h.Record(r.reply.Output...)
			for _, call := range r.reply.ToolCalls() {
				r.add(call)
			}
		}
		r.whole = true
		r.said(ev.Usage, ev.ServiceTier, ev.Searches) // Lesson 89
		r.bill(Whole)
		if r.cfg.readOnly { // Lesson 95: whoever asked says what became of it
			return
		}
		r.cfg.notify(ReplyReceived{N: r.n, Reply: &r.reply, FollowUp: needsFollowUp(&r.reply)})
		r.admit(r.start)
		r.flush()
	}
}

// preempt stops taking up the reply: input came in that the model has not
// seen (Lesson 14). It closes the stream; the rest of the reply is dropped,
// and the turn's goroutine takes no more of it. What was recorded stays,
// and the calls that came run to the end, as when a reply is cut short in
// Streaming mode; in AfterComplete mode nothing was recorded, and there is
// no call. Codex stops the same way: the read is wrapped in
// or_cancel(&preempt), and the task reading the stream is told to stop
// (consumer_dropped).
func (r *round) preempt(stopReading context.CancelFunc, events <-chan model.Received) {
	stopReading()
	r.drop(events, SpokenOver) // Lesson 89
	r.whole, r.preempted = true, true
	kept := 0
	if r.cfg.Process == Streaming {
		kept = len(r.reply.Output)
	}
	r.cfg.notify(Preempted{N: r.n, Kept: kept})
	r.admit(r.start)
	r.flush()
}

func (r *round) add(item codexapi.Item) {
	r.calls = append(r.calls, &call{item: item, parallel: r.cfg.Parallel != nil && r.cfg.Parallel(item.QualifiedName())})
}

// run runs one call, in a goroutine of its own, and hands in its result.
// If the round is over by then, nobody takes it: the goroutine gives up,
// having touched neither the history nor the events.
func (r *round) run(c *call) {
	f := r.result(context.WithValue(r.ctx, callerKey{}, &caller{r, c}), c)
	select {
	case r.finished <- f:
	case <-r.stop:
	}
}

// result has c's tool run, and waits for it.
func (r *round) result(ctx context.Context, c *call) finished {
	ctx = approval.Let(ctx, c.let)
	f := finished{c: c}
	if c.item.Status == "incomplete" { // Lesson 56
		no := false
		f.output.Text, f.success = cutOff, &no
	} else if r.cfg.RunOutput != nil { // Lesson 59
		out, ok := r.cfg.RunOutput(ctx, c.item)
		f.output, f.success = out, &ok
	} else if r.cfg.RunCall != nil { // Lesson 49
		out, ok := r.cfg.RunCall(ctx, c.item)
		f.output.Text, f.success = out, &ok
	} else {
		f.output.Text = r.cfg.RunTool(ctx, c.item)
	}
	return f
}

// cutOff is the result of a call the server cut off (the reply hit a
// limit) before the model had written all of it. It comes in
// output_item.done like any other, only its status says "incomplete", and
// response.incomplete, which fails the request, comes after it. A
// function's arguments cut off are no JSON, and no tool would take them;
// the text of a custom tool has nothing to tell by, and half a program is
// a program. So no such call is run. Codex does not look at the status:
// what keeps half a patch from being applied is the *** End Patch missing.
// Lesson 56.
const cutOff = "error: the call was cut off before you had written all of it, and was not run"

// finish takes a result in: records what it can, reports the call done,
// and lets the next calls start.
func (r *round) finish(f finished) {
	c := f.c
	c.done, c.output = true, f.output
	r.leave(c)
	r.flush()
	r.cfg.notify(ToolDone{Call: c.item, Output: c.output.String(), Parts: c.output.Parts, Success: f.success})
	if c.place != nil {
		r.cfg.Floor.leave(c.place) // Lesson 72
	}
	r.admit(r.start)
}

// flush records the results that can be recorded: once the reply is
// whole, in the order of the calls, up to the first call not done. All
// the calls of a reply come before their results, as in Codex (core/tests/
// suite/tool_parallelism.rs: tool_results_grouped).
func (r *round) flush() {
	if !r.whole {
		return
	}
	for r.recorded < len(r.calls) && r.calls[r.recorded].done {
		c := r.calls[r.recorded]
		r.h.Record(codexapi.ToolResult(c.item, c.output))
		r.recorded++
	}
}

// Lesson 11: a turn stopped through ctx waits for no tool, and every call
// still gets its result.

// abortedBeforeDispatch is the result of a call that never ran: the turn
// was stopped before its turn came. Codex's words.
const abortedBeforeDispatch = "aborted before dispatch"

// abortedAfter is the result of a call that ran for d when the turn was
// stopped. Codex's words, and its least time.
func abortedAfter(d time.Duration) string {
	return fmt.Sprintf("aborted by user after %.1fs", max(d.Seconds(), 0.1))
}

// abort gives every call that has no result yet one: what it returned if
// it is done, "aborted by user after N.Ns" (0.1s at least, as Codex says
// it) if it is running, abortedBeforeDispatch if it never started, what
// whoever asked says of it if it was being asked about (Lesson 110). The
// goroutines still running are left behind; that is safe, since all they
// can do is hand in a result that nobody takes.
func (r *round) abort() {
	r.awaitFinishers()
	for _, c := range r.calls[r.recorded:] {
		out := c.output
		switch {
		case c.done:
		case !c.started.IsZero():
			out.Text = abortedAfter(time.Since(c.started))
			r.cfg.notify(ToolDone{Call: c.item, Output: out.Text, Aborted: true})
		default:
			out.Text = abortedBeforeDispatch
		}
		r.h.Record(codexapi.ToolResult(c.item, out))
	}
	r.recorded = len(r.calls)
}

// awaitFinishers waits for the calls running whose tools finish
// themselves when the turn is stopped (Config.FinishesOnCancel), and
// takes their results. Which calls those are is settled now: a call of
// another tool that hands in its result while the turn waits is aborted
// all the same, as it would have been without the wait, and as Codex does
// (a call is waited for only if its tool finishes on cancellation or it
// is already done). Lesson 49.
//
// A call that is being asked about is waited for too: only who asks knows
// whether the user said no to it and stopped the turn so. It did not run, and
// does not now, though somebody had just agreed. Lesson 110.
//
// The calls that calls made it waits for too, all of them: they hand in
// their results soon (untilStopped), and one of those waited for may be
// waiting for them. Lesson 70.
func (r *round) awaitFinishers() {
	waiting := map[*call]bool{}
	for _, c := range r.calls[r.recorded:] {
		if fin := r.cfg.FinishesOnCancel; fin != nil && !c.started.IsZero() && !c.done && fin(c.item.QualifiedName()) || c.asking {
			waiting[c] = true
		}
	}
	for len(waiting) > 0 || r.left.Load() > 0 {
		var f finished
		select {
		case f = <-r.finished:
		case <-r.nestedDone:
			continue
		case a := <-r.asked:
			delete(waiting, a.c)
			r.stopped(a)
			continue
		}
		if !waiting[f.c] {
			continue
		}
		delete(waiting, f.c)
		f.c.done, f.c.output = true, f.output
		r.cfg.notify(ToolDone{Call: f.c.item, Output: f.output.String(), Parts: f.output.Parts, Success: f.success})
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
	if len(reply.ToolCalls()) > 0 {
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
	return record(cfg, h, cfg.Pending())
}

// record records items that are not the model's, each with InputRecorded.
func record(cfg Config, h History, items []codexapi.Item) int {
	for _, it := range items {
		h.Record(it)
		cfg.notify(InputRecorded{Item: it})
	}
	return len(items)
}

func lastMessage(reply *codexapi.Response) string {
	if answer := reply.FinalAnswer(); answer != "" {
		return answer
	}
	return reply.OutputText()
}
