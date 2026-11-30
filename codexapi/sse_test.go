package codexapi

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func readAll(t *testing.T, input string) ([]SSE, error) {
	t.Helper()
	r := NewSSEReader(strings.NewReader(input))
	var events []SSE
	for {
		ev, err := r.Next()
		if err != nil {
			return events, err
		}
		events = append(events, ev)
	}
}

func TestSSEReader(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []SSE
	}{
		{"two events",
			"event: response.created\ndata: {\"a\":1}\n\nevent: response.completed\ndata: {\"b\":2}\n\n",
			[]SSE{{"response.created", `{"a":1}`}, {"response.completed", `{"b":2}`}}},
		{"data only, no event line",
			"data: {\"a\":1}\n\n",
			[]SSE{{"", `{"a":1}`}}},
		{"several data lines are joined with \\n",
			"data: line 1\ndata: line 2\n\n",
			[]SSE{{"", "line 1\nline 2"}}},
		{"comments are skipped",
			": keep-alive\n\nevent: x\n: still here\ndata: 1\n\n",
			[]SSE{{"x", "1"}}},
		{"CRLF line endings",
			"event: x\r\ndata: 1\r\n\r\n",
			[]SSE{{"x", "1"}}},
		{"no space after the colon",
			"event:x\ndata:1\n\n",
			[]SSE{{"x", "1"}}},
		{"an event without data is not handed out",
			"event: x\n\ndata: 1\n\n",
			[]SSE{{"", "1"}}},
		{"id and retry are ignored",
			"id: 7\nretry: 1000\ndata: 1\n\n",
			[]SSE{{"", "1"}}},
		{"an event cut off before its blank line is dropped",
			"data: 1\n\ndata: {\"half\":",
			[]SSE{{"", "1"}}},
		{"cut off after a whole line, still no blank line",
			"data: 1\n\nevent: x\ndata: 2\n",
			[]SSE{{"", "1"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readAll(t, tt.input)
			if !errors.Is(err, io.EOF) {
				t.Fatalf("err = %v, want io.EOF", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d events %q, want %q", len(got), got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("event %d = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// response.completed carries the whole reply on one line, encrypted
// reasoning included: far more than bufio.Scanner's default 64 KB.
func TestSSEReaderLongLine(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	got, err := readAll(t, "data: "+long+"\n\n")
	if !errors.Is(err, io.EOF) || len(got) != 1 || got[0].Data != long {
		t.Fatalf("got %d events, err %v; want one event of 1 MB", len(got), err)
	}
}

// errReader fails like a connection that drops in the middle.
type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestSSEReaderReadError(t *testing.T) {
	r := NewSSEReader(io.MultiReader(strings.NewReader("data: 1\n\ndata: 2\n"), errReader{io.ErrUnexpectedEOF}))
	if ev, err := r.Next(); err != nil || ev.Data != "1" {
		t.Fatalf("first event = %q, %v", ev, err)
	}
	if _, err := r.Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}
