package codexapi

import (
	"cmp"
	"encoding/json"
	"fmt"
)

// StreamError is an error that came inside the stream. By then the server
// has already answered 200 OK, so the status code cannot say it: an
// "error" event, or a reply that ended with "response.failed" or
// "response.incomplete" instead of "response.completed".
type StreamError struct {
	Event   string // "error", "response.failed" or "response.incomplete"
	Code    string // the error's code; for response.incomplete, the reason
	Message string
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
	// An "error" event has code and message at the top; some servers nest
	// them in "error", as response.failed does.
	Code    string     `json:"code"`
	Message string     `json:"message"`
	Error   *errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// streamResponse is the reply as an event carries it: response.completed
// carries all of it, the output included; response.failed adds "error".
type streamResponse struct {
	Response
	Error *errorBody `json:"error"`
}

// decodeEvent turns the data of one event into an Event. It returns nil,
// nil for the kinds the engine does not need (response.in_progress,
// content_part.added, output_text.done…) and for kinds it has never seen,
// so a server that adds new events does not break kcodex. An event that
// ends the reply without completing it comes back as a *StreamError.
func decodeEvent(data string) (Event, error) {
	var e streamEvent
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		return nil, fmt.Errorf("decode event: %w", err)
	}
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
	case "response.completed":
		return Completed{
			ResponseID:           r.ID,
			Usage:                r.Usage,
			Reasoning:            r.Reasoning,
			InputTransformations: r.InputTransformations,
			EndTurn:              r.EndTurn,
		}, nil
	case "response.incomplete":
		reason := "unknown"
		if r.IncompleteDetails != nil {
			reason = r.IncompleteDetails.Reason
		}
		return nil, &StreamError{Event: e.Type, Code: reason, Message: "the reply stopped before it was finished"}
	case "response.failed":
		err := &StreamError{Event: e.Type, Message: "response.failed event received"} // Codex's words
		if b := r.Error; b != nil {
			err.Code, err.Message = b.Code, cmp.Or(b.Message, err.Message)
		}
		return nil, err
	case "error":
		err := &StreamError{Event: e.Type, Code: e.Code, Message: e.Message}
		if b := e.Error; b != nil {
			err.Code, err.Message = cmp.Or(b.Code, err.Code), cmp.Or(b.Message, err.Message)
		}
		return nil, err
	}
	return nil, nil
}
