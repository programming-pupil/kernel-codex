package rollout

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 101: results of tools made short.

// TestShortenedLine: what is written of them is what is read back.
func TestShortenedLine(t *testing.T) {
	items := []codexapi.Item{codexapi.FunctionCallOutput("c1", "短"), {Type: "custom_tool_call_output", CallID: "c2", Output: "短"}}
	it := ShortenedTo(items, 1200)
	b, err := json.Marshal(it.Payload)
	want := `{"outputs":[{"type":"function_call_output","call_id":"c1","output":"短"},{"type":"custom_tool_call_output","call_id":"c2","output":"短"}],"tokens":1200}`
	if err != nil || it.Type != "tool_outputs_shortened" || string(b) != want {
		t.Errorf("%s %s, %v\nwant %s", it.Type, b, err, want)
	}
	s, ok := ShortenedIn(Line{Type: it.Type, Payload: b})
	if !ok || s.Tokens != 1200 || !reflect.DeepEqual(s.Items(), items) {
		t.Errorf("read back %+v, %t", s, ok)
	}
}

// TestShortenedIn: a line that has something else in it is none to go by, not for a part.
func TestShortenedIn(t *testing.T) {
	const out = `{"type":"function_call_output","call_id":"c1","output":"短"}`
	for payload, want := range map[string]bool{
		`{"outputs":[` + out + `],"tokens":0}`:                                  true,
		`{"outputs":[` + out + `,{"type":"message","role":"user"}]}`:            false,
		`{"outputs":[` + out + `,{"type":"function_call","call_id":"c1"}]}`:     false,
		`{"outputs":[` + out + `,{"type":"function_call_output","output":""}]}`: false, // whose?
		`{"outputs":[` + out + `],"tokens":-1}`:                                 false,
		`{"outputs":[],"tokens":5}`:                                             false,
		`{"outputs":5}`:                                                         false,
		`null`:                                                                  false,
	} {
		if _, ok := ShortenedIn(Line{Type: ShortenedLine, Payload: json.RawMessage(payload)}); ok != want {
			t.Errorf("%s: %t, want %t", payload, ok, want)
		}
	}
	if _, ok := ShortenedIn(Line{Type: CompactedLine, Payload: json.RawMessage(`{"outputs":[` + out + `]}`)}); ok {
		t.Error("another line was taken for one")
	}
}

func TestLineAt(t *testing.T) {
	want := time.Date(2031, 5, 6, 7, 0, 0, 120e6, time.UTC)
	if got := (Line{Timestamp: "2031-05-06T07:00:00.120Z"}).At(); !got.Equal(want) {
		t.Errorf("%v, want %v", got, want)
	}
	for _, s := range []string{"", "yesterday"} {
		if got := (Line{Timestamp: s}).At(); !got.IsZero() {
			t.Errorf("%q: %v", s, got)
		}
	}
}
