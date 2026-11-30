// Package engine is where kcodex's agent loop lives. Lesson 6 starts it
// with RunTurn, kcodex's counterpart of Codex's run_turn
// (core/src/session/turn.rs): send, run the tools the model calls, send the
// results back, and again, until the model has nothing more to ask for.
package engine

import (
	"context"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/history"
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
	// and act on. The engine knows no tool by name.
	Tools   []codexapi.Tool
	RunTool func(ctx context.Context, call codexapi.Item) string

	// Notify, if set, hears what the turn does as it does it. It must not
	// change what it is given.
	Notify func(Event)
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
// FollowUp says whether the turn will send another request.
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

// ToolDone: a call ran and its result is recorded.
type ToolDone struct {
	Call   codexapi.Item
	Output string
}

func (RequestSent) isEvent()   {}
func (ReplyReceived) isEvent() {}
func (ToolStarted) isEvent()   {}
func (ToolDone) isEvent()      {}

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
//  1. send the whole history as the next request;
//  2. record the reply's items, all of them, in the order they came;
//  3. run each function call, in order, and record its result;
//     ToolStarted and ToolDone tell the caller when each starts and ends;
//  4. if the reply asks for more (needsFollowUp), go back to 1; if not,
//     the turn is over.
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
func RunTurn(ctx context.Context, cfg Config, h *history.History, userMessage string) (Result, error) {
	h.Record(codexapi.UserMessage(userMessage)) // a user message starts a turn
	var res Result
	for {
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
		for _, call := range reply.FunctionCalls() {
			cfg.notify(ToolStarted{Call: call})
			out := cfg.RunTool(ctx, call)
			h.Record(codexapi.FunctionCallOutput(call.CallID, out))
			cfg.notify(ToolDone{Call: call, Output: out})
		}
		if !followUp {
			res.LastMessage = lastMessage(reply)
			return res, nil
		}
	}
}

// needsFollowUp reports whether the turn must send another request after
// reply, for one of two reasons: the model called a tool and waits for the
// result, or it called none but said it is not done (end_turn false). A
// server that sends no end_turn, like the OpenAI API, leaves it to the
// calls. Codex decides the same way (needs_follow_up); its third reason, a
// message the user typed while the turn was running, comes with steering.
func needsFollowUp(reply *codexapi.Response) bool {
	if len(reply.FunctionCalls()) > 0 {
		return true
	}
	return reply.EndTurn != nil && !*reply.EndTurn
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
