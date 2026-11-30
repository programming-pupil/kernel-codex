package codexapi

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

// SSE is one server-sent event: the name on its "event:" line and the
// text of its "data:" lines. The Responses API puts one JSON object in
// Data, and the object's "type" repeats the name.
type SSE struct {
	Event string // e.g. "response.output_text.delta"; may be empty
	Data  string // several data lines are joined with "\n"
}

// SSEReader reads server-sent events off a stream of bytes, the format of
// a reply sent with stream true (Content-Type: text/event-stream):
//
//	event: response.created
//	data: {"type":"response.created",…}
//
//	event: response.output_text.delta
//	data: {"type":"response.output_text.delta","delta":"我会",…}
//
// An event is a few "field: value" lines and ends at a blank line. Lines
// starting with ":" are comments, often sent to keep a quiet connection
// alive. Codex reads the same format with the eventsource-stream crate
// (codex-api/src/sse/responses.rs).
type SSEReader struct {
	r *bufio.Reader
}

// NewSSEReader reads events from r.
func NewSSEReader(r io.Reader) *SSEReader {
	return &SSEReader{r: bufio.NewReader(r)}
}

// Next returns the next event. When the input ends it returns io.EOF; an
// event the input ends in the middle of, before its blank line, is dropped,
// as the SSE standard says: it may be missing lines.
func (s *SSEReader) Next() (SSE, error) {
	var ev SSE
	var data []string
	for {
		// ReadString has no line limit. A bufio.Scanner stops at 64 KB by
		// default, and response.completed carries the whole reply on one line.
		line, err := s.r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return SSE{}, io.EOF // a last line without "\n" is not a whole event
			}
			return SSE{}, err
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")

		if line == "" { // a blank line ends the event
			if data == nil {
				ev = SSE{} // no data: nothing to hand out
				continue
			}
			ev.Data = strings.Join(data, "\n")
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue // a comment
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			ev.Event = value
		case "data":
			data = append(data, value)
		}
		// "id" and "retry" are for browsers that reconnect on their own;
		// the Responses API does not use them.
	}
}
