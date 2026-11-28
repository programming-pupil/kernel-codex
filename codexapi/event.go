package codexapi

// An Event is one step of a reply, in the order it arrives. Whatever
// carries the reply, a whole JSON body, server-sent events or a WebSocket,
// the engine reads it as these steps and nothing else. Codex does the
// same: its engine reads a ResponseStream of ResponseEvent
// (codex-api/src/common.rs). Lesson 4 has the three kinds every reply
// has; streaming adds the pieces that arrive in between.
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
}

func (Created) isEvent()        {}
func (OutputItemDone) isEvent() {}
func (Completed) isEvent()      {}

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
	})
}
