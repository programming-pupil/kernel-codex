package codexapi

import (
	"cmp"
	"encoding/json"
	"fmt"
	"time"
)

// StreamError is an error that came inside the stream. By then the server
// has already answered 200 OK, so the status code cannot say it: an
// "error" event, or a reply that ended with "response.failed" or
// "response.incomplete" instead of "response.completed".
type StreamError struct {
	Event   string // "error", "response.failed" or "response.incomplete"
	Code    string // the error's code; for response.incomplete, the reason
	Message string
	// Param is which part of the request it is about, if it is about one, as in
	// APIError: over a WebSocket a request is refused in an event. Lesson 108.
	Param string
	// RetryAt is when the error says to try again: a Retry-After among
	// its headers, or, for a rate limit, the wait its message names
	// ("Please try again in 11.054s"). Zero if it does not say. Lesson 15.
	RetryAt time.Time
	// Usage is what the reply was billed all the same, nil if the event does
	// not say: a reply cut at max_output_tokens cost what it wrote, and says
	// so. ServiceTier and Searches are as in Completed. Lesson 89.
	Usage       *Usage
	ServiceTier string
	Searches    int
}

func (e *StreamError) Error() string {
	return fmt.Sprintf("%s %s: %s", e.Event, cmp.Or(e.Code, "-"), e.Message)
}

// streamEvent is the JSON in the data of one event. Each kind of event
// fills some of the fields.
type streamEvent struct {
	Type     string          `json:"type"`
	Response *streamResponse `json:"response"` // response.created, .completed, .incomplete, .failed
	Item     *Item           `json:"item"`     // response.output_item.added, .done
	ItemID   string          `json:"item_id"`  // the deltas
	Delta    string          `json:"delta"`
	// SummaryIndex, ContentIndex and Text belong to the events of the
	// reasoning (Lesson 24).
	SummaryIndex int    `json:"summary_index"`
	ContentIndex int    `json:"content_index"`
	Text         string `json:"text"`
	// An "error" event has code and message at the top; some servers nest
	// them in "error", as response.failed does.
	Code    string     `json:"code"`
	Message string     `json:"message"`
	Param   string     `json:"param"`
	Error   *errorBody `json:"error"`
	// Headers are what the server says along with an error, Retry-After
	// among them: at the top of an "error" event, or in its error object
	// (Lesson 15).
	Headers map[string]any `json:"headers"`
	// SafetyBuffering and Metadata are what the safety checks say beside
	// the reply: any event may carry safety_buffering, response.metadata
	// carries metadata (Lesson 36). Kept raw: what does not decode is left
	// out, and does not break the event.
	SafetyBuffering json.RawMessage `json:"safety_buffering"`
	Metadata        json.RawMessage `json:"metadata"`
}

type errorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Param   string         `json:"param"`
	Headers map[string]any `json:"headers"`
}

// streamResponse is the reply as an event carries it: response.completed
// carries all of it, the output included; response.failed adds "error".
// Headers are what the server says beside the reply, the model that wrote
// it among them (Lesson 36).
type streamResponse struct {
	Response
	Error   *errorBody     `json:"error"`
	Headers map[string]any `json:"headers"`
}

// billed is err with what r says it cost: a reply that ended badly was
// written all the same, up to there. Lesson 89.
func (r *streamResponse) billed(err *StreamError) *StreamError {
	err.Usage, err.ServiceTier, err.Searches = r.Usage, r.ServiceTier, r.ToolUsage.WebSearch.Requests
	return err
}

// decodeEvent turns the data of one event into an Event. It returns nil,
// nil for the kinds the engine does not need (response.in_progress,
// content_part.added, output_text.done, response.web_search_call.searching:
// the item says as much, Lesson 63…) and for kinds it has never seen,
// so a server that adds new events does not break kcodex. An event that
// ends the reply without completing it comes back as a *StreamError.
func decodeEvent(data string) (Event, error) {
	e, err := parseEvent(data)
	if err != nil {
		return nil, err
	}
	return e.event()
}

// parseEvent reads the JSON of one event.
func parseEvent(data string) (*streamEvent, error) {
	var e streamEvent
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		return nil, fmt.Errorf("decode event: %w", err)
	}
	return &e, nil
}

// notes are what the server says in an event beside the reply itself, to
// hand out before the event: the model that wrote the reply, where Codex
// looks in response.headers first, then in the event's own headers; what
// the safety checks say (Lesson 36).
func (e *streamEvent) notes() []Event {
	var m string
	if e.Response != nil {
		m = serverModelIn(e.Response.Headers)
	}
	if m == "" {
		m = serverModelIn(e.Headers)
	}
	return append(serverModelNamed(m), e.safetyNotes()...)
}

// event is the Event e is, as decodeEvent says.
func (e *streamEvent) event() (Event, error) {
	r := e.Response
	if r == nil {
		r = &streamResponse{}
	}
	switch e.Type {
	case "response.created":
		return Created{ResponseID: r.ID}, nil
	case "response.output_item.added", "response.output_item.done":
		if e.Item == nil {
			return nil, fmt.Errorf("decode event: %s without an item", e.Type)
		}
		if e.Type == "response.output_item.added" {
			return OutputItemAdded{Item: *e.Item}, nil
		}
		return OutputItemDone{Item: *e.Item}, nil
	case "response.output_text.delta":
		return OutputTextDelta{ItemID: e.ItemID, Delta: e.Delta}, nil
	case "response.function_call_arguments.delta":
		return FunctionCallArgumentsDelta{ItemID: e.ItemID, Delta: e.Delta}, nil
	case "response.custom_tool_call_input.delta": // Lesson 56
		return CustomToolCallInputDelta{ItemID: e.ItemID, Delta: e.Delta}, nil
	case "response.reasoning_summary_part.added":
		return ReasoningSummaryPartAdded{ItemID: e.ItemID, SummaryIndex: e.SummaryIndex}, nil
	case "response.reasoning_summary_text.delta":
		return ReasoningSummaryTextDelta{ItemID: e.ItemID, SummaryIndex: e.SummaryIndex, Delta: e.Delta}, nil
	case "response.reasoning_summary_text.done":
		return ReasoningSummaryTextDone{ItemID: e.ItemID, SummaryIndex: e.SummaryIndex, Text: e.Text}, nil
	case "response.reasoning_text.delta":
		return ReasoningTextDelta{ItemID: e.ItemID, ContentIndex: e.ContentIndex, Delta: e.Delta}, nil
	case "response.completed":
		return r.completed(), nil
	case "response.incomplete":
		reason := "unknown"
		if r.IncompleteDetails != nil {
			reason = r.IncompleteDetails.Reason
		}
		return nil, r.billed(&StreamError{Event: e.Type, Code: reason, Message: "the reply stopped before it was finished"})
	case "response.failed":
		err := &StreamError{Event: e.Type, Message: "response.failed event received"} // Codex's words
		if b := r.Error; b != nil {
			err.Code, err.Message = b.Code, cmp.Or(b.Message, policyMessages[b.Code], err.Message)
			err.RetryAt = adviceIn(b.Code, b.Message, time.Now(), b.Headers)
		}
		return nil, r.billed(err)
	case "error":
		err := &StreamError{Event: e.Type, Code: e.Code, Message: e.Message, Param: e.Param}
		headers := []map[string]any{e.Headers}
		if b := e.Error; b != nil {
			err.Code, err.Message, err.Param = cmp.Or(b.Code, err.Code), cmp.Or(b.Message, err.Message), cmp.Or(b.Param, err.Param)
			headers = []map[string]any{b.Headers, e.Headers}
		}
		err.Message = cmp.Or(err.Message, policyMessages[err.Code]) // Lesson 36
		err.RetryAt = adviceIn(err.Code, err.Message, time.Now(), headers...)
		return nil, err
	}
	return nil, nil
}
