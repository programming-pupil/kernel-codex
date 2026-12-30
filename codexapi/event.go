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
	// ServiceTier is the tier that served the request, which may be another
	// than the one it asked for; "" if the server does not say. Searches is
	// how many web searches the server ran for it. Both have to do with what
	// it costs. Lesson 89.
	ServiceTier string
	Searches    int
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

// CustomToolCallInputDelta is the next piece of the input of custom tool
// call ItemID (the item's id, not its call_id). Lesson 56.
type CustomToolCallInputDelta struct {
	ItemID string
	Delta  string
}

// Lesson 24: the reasoning, as it is written. A reasoning item's summary
// comes in parts, each in pieces: ReasoningSummaryPartAdded opens part
// SummaryIndex, the deltas fill it, ReasoningSummaryTextDone closes it
// with its whole text. They come only when the request asked for a
// summary (Reasoning.Summary). Codex has the same four
// (ResponseEvent::ReasoningSummaryPartAdded and the rest, in
// codex-api/src/common.rs). As with the text, the reasoning item that
// goes into the history is the one OutputItemDone brings.

// ReasoningSummaryPartAdded says part SummaryIndex of the summary of
// reasoning item ItemID has started.
type ReasoningSummaryPartAdded struct {
	ItemID       string
	SummaryIndex int
}

// ReasoningSummaryTextDelta is the next piece of part SummaryIndex of the
// summary of reasoning item ItemID.
type ReasoningSummaryTextDelta struct {
	ItemID       string
	SummaryIndex int
	Delta        string
}

// ReasoningSummaryTextDone is part SummaryIndex of the summary, whole.
type ReasoningSummaryTextDone struct {
	ItemID       string
	SummaryIndex int
	Text         string
}

// ReasoningTextDelta is the next piece of the reasoning itself, not its
// summary: part ContentIndex of item ItemID. Few models send it.
type ReasoningTextDelta struct {
	ItemID       string
	ContentIndex int
	Delta        string
}

func (Created) isEvent()                    {}
func (OutputItemDone) isEvent()             {}
func (Completed) isEvent()                  {}
func (OutputItemAdded) isEvent()            {}
func (OutputTextDelta) isEvent()            {}
func (FunctionCallArgumentsDelta) isEvent() {}
func (CustomToolCallInputDelta) isEvent()   {}
func (ReasoningSummaryPartAdded) isEvent()  {}
func (ReasoningSummaryTextDelta) isEvent()  {}
func (ReasoningSummaryTextDone) isEvent()   {}
func (ReasoningTextDelta) isEvent()         {}

// Events cuts a whole reply into the events a stream would have carried:
// Created, one OutputItemDone per output item in order, then Completed.
func (r *Response) Events() []Event {
	events := []Event{Created{ResponseID: r.ID}}
	for _, it := range r.Output {
		events = append(events, OutputItemDone{Item: it})
	}
	return append(events, r.completed())
}

// completed is the event that ends r.
func (r *Response) completed() Completed {
	return Completed{
		ResponseID:           r.ID,
		Usage:                r.Usage,
		Reasoning:            r.Reasoning,
		InputTransformations: r.InputTransformations,
		EndTurn:              r.EndTurn,
		ServiceTier:          r.ServiceTier,
		Searches:             r.ToolUsage.WebSearch.Requests,
	}
}
