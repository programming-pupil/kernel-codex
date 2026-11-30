package codexapi

// An Event is one step of a reply, in the order it arrives. Whatever
// carries the reply, a whole JSON body, server-sent events or a WebSocket,
// the engine reads it as these steps and nothing else. Codex does the
// same: its engine reads a ResponseStream of ResponseEvent
// (codex-api/src/common.rs). Every reply has Created, OutputItemDone and
// Completed; a streamed reply also has OutputItemAdded and the deltas in
// between, which are for showing the reply as it is written.
type Event interface{ isEvent() }

// Created says the server has taken the request and started the reply.
type Created struct {
	ResponseID string
}

// OutputItemDone carries one finished output item: a reasoning item, a
// message, a function call. They come in the order of the reply's output.
type OutputItemDone struct {
	Item Item
}

// Completed ends a reply. A stream that ends without it was cut short,
// and its items cannot be trusted to be all there.
type Completed struct {
	ResponseID string
	Usage      *Usage
	// Reasoning and InputTransformations are what the reply says about
	// the reasoning: which context the model used, which items the server
	// dropped and why.
	Reasoning            *Reasoning
	InputTransformations []InputTransformation
	// EndTurn is the model saying whether the turn is over: false means it
	// wants another request even though it called no tool. Nil means it
	// did not say; the OpenAI API reference does not list the field. Codex
	// reads it from response.completed (codex-api/src/sse/responses.rs).
	EndTurn *bool
}

// OutputItemAdded says an output item has started, in the order of the
// reply's output. It is not whole yet: a message has no text, a call's
// arguments are "", a reasoning item's encrypted_content may be cut short.
// The deltas fill in the text; OutputItemDone brings the whole item, and
// only that one goes into the history.
type OutputItemAdded struct {
	Item Item
}

// OutputTextDelta is the next piece of the text of message ItemID.
type OutputTextDelta struct {
	ItemID string
	Delta  string
}

// FunctionCallArgumentsDelta is the next piece of the arguments of
// function call ItemID (the item's id, not its call_id).
type FunctionCallArgumentsDelta struct {
	ItemID string
	Delta  string
}

func (Created) isEvent()                    {}
func (OutputItemDone) isEvent()             {}
func (Completed) isEvent()                  {}
func (OutputItemAdded) isEvent()            {}
func (OutputTextDelta) isEvent()            {}
func (FunctionCallArgumentsDelta) isEvent() {}

// Events cuts a whole reply into the events a stream would have carried:
// Created, one OutputItemDone per output item in order, then Completed.
func (r *Response) Events() []Event {
	events := []Event{Created{ResponseID: r.ID}}
	for _, it := range r.Output {
		events = append(events, OutputItemDone{Item: it})
	}
	return append(events, Completed{
		ResponseID:           r.ID,
		Usage:                r.Usage,
		Reasoning:            r.Reasoning,
		InputTransformations: r.InputTransformations,
		EndTurn:              r.EndTurn,
	})
}
