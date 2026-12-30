package spend

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// lines are items as a file has them.
func lines(t *testing.T, its ...rollout.Item) []rollout.Line {
	t.Helper()
	var ls []rollout.Line
	for i, it := range its {
		p, err := rollout.Payload(it.Payload)
		if err != nil {
			t.Fatal(err)
		}
		ls = append(ls, rollout.Line{Ordinal: uint64(i), Type: it.Type, Payload: p})
	}
	return ls
}

func raw(typ, payload string) rollout.Item {
	return rollout.Item{Type: typ, Payload: json.RawMessage(payload)}
}

func metaOf(id string) rollout.Item {
	return raw(rollout.SessionMetaLine, fmt.Sprintf(`{"id":%q}`, id))
}

// tokens is a token_count line as kcodex wrote it before Lesson 89.
func tokens(input, output int) rollout.Item {
	return raw(rollout.EventMsgLine, fmt.Sprintf(`{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"cached_input_tokens":1,"cache_write_input_tokens":2,"output_tokens":%d,"reasoning_output_tokens":3,"total_tokens":%d}}}`, input, output, input+output))
}

// said is each entry in short.
func said(es []Entry) []string {
	var s []string
	for _, e := range es {
		what := e.Unsaid
		if e.Counts != nil {
			what = fmt.Sprintf("%d+%d", e.Counts.Input, e.Counts.Output)
		}
		if e.Dropped {
			what += " dropped"
		}
		s = append(s, fmt.Sprintf("%s %s %s", e.For, e.Model, what))
	}
	return s
}

// TestLineBack: what is written of a request is what is read back of it.
func TestLineBack(t *testing.T) {
	for _, e := range []Entry{
		{Turn: "3", For: Turn, Model: "m", Tier: "fast", Counts: &Counts{Input: 100, Cached: 40, Written: 30, Written12: 10, Output: 20, Reasoning: 5, Searches: 2}},
		{For: Warmup, Model: "m", Counts: &Counts{Input: 100}},
		{Turn: "1", For: Image, Model: "pictures", Counts: &Counts{Input: 100, Pictures: 80, Output: 20}, Dropped: true},
		{Turn: "1", For: Turn, Model: "m", Unsaid: "stopped", Guess: Counts{Input: 90, Output: 3}},
		{Turn: "1", For: Search, Unsaid: "not reported"},
	} {
		back := In("s", lines(t, Line("s", e)))
		if len(back) != 1 {
			t.Fatalf("%+v: %d read back", e, len(back))
		}
		got := back[0]
		if (got.Counts == nil) != (e.Counts == nil) || got.Counts != nil && *got.Counts != *e.Counts {
			t.Errorf("%+v, read back %+v", e.Counts, got.Counts)
		}
		got.Counts = e.Counts
		if got != e {
			t.Errorf("%+v\nread back %+v", e, got)
		}
	}
}

// TestIn: whose requests the lines are. Those of the session this one was
// forked from come first in its history, and are not its own.
func TestIn(t *testing.T) {
	of := func(id string, input int64) rollout.Item {
		return Line(id, Entry{For: Turn, Model: "m", Counts: &Counts{Input: input, Output: 1}})
	}
	with := raw(rollout.TurnContextLine, `{"turn_id":"1","model":"old"}`)
	total := raw(rollout.EventMsgLine, `{"type":"token_count","info":{"total_token_usage":{"input_tokens":9,"output_tokens":9},"last_token_usage":{"input_tokens":5,"output_tokens":1}}}`)
	for _, tt := range []struct {
		name string
		its  []rollout.Item
		want []string
	}{
		{"its own", []rollout.Item{metaOf("s"), of("s", 5), total, of("s", 6), total}, []string{"turn m 5+1", "turn m 6+1"}},
		{"a fork that points", []rollout.Item{metaOf("p"), of("p", 5), total, metaOf("s"), of("s", 6), total}, []string{"turn m 6+1"}},
		{"a fork that copies", []rollout.Item{metaOf("s"), metaOf("p"), of("p", 5), total, of("s", 6), total}, []string{"turn m 6+1"}},
		{"before Lesson 89", []rollout.Item{metaOf("s"), with, tokens(5, 1), tokens(6, 1)}, []string{"turn old 5+1", "turn old 6+1"}},
		{"before, and after", []rollout.Item{metaOf("s"), with, tokens(5, 1), of("s", 6), total}, []string{"turn old 5+1", "turn m 6+1"}},
		{"before, a fork that points", []rollout.Item{metaOf("p"), tokens(5, 1), metaOf("s"), with, tokens(6, 1)}, []string{"turn old 6+1"}},
		{"before, a fork that copies", []rollout.Item{metaOf("s"), metaOf("p"), tokens(5, 1), of("s", 6)}, []string{"turn m 6+1"}},
		{"nothing in it", []rollout.Item{metaOf("s"), tokens(0, 0), raw(rollout.EventMsgLine, `{"type":"token_count","info":null}`), raw(RecordLine, `[]`)}, nil},
	} {
		if got := said(In("s", lines(t, tt.its...))); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestDropped: of what a rollback drops, what was paid goes on; of what it
// keeps, nothing twice; of another session's, nothing.
func TestDropped(t *testing.T) {
	mine := Line("s", Entry{For: Turn, Model: "m", Counts: &Counts{Input: 7, Output: 1}})
	lost := Line("s", Entry{For: Turn, Model: "m", Unsaid: "stopped"})
	with := raw(rollout.TurnContextLine, `{"turn_id":"1","model":"old"}`)
	ls := lines(t, metaOf("p"), Line("p", Entry{For: Turn, Counts: &Counts{Input: 1}}), metaOf("s"), with, tokens(5, 1), tokens(6, 1), mine, lost)
	var kept []string
	for n, want := range map[int][]string{
		1: {"turn old 5+1 dropped", "turn old 6+1 dropped", "turn m 7+1 dropped", "turn m stopped dropped"},
		5: {"turn old 6+1 dropped", "turn m 7+1 dropped", "turn m stopped dropped"},
		7: {"turn m stopped dropped"},
		8: nil,
	} {
		if kept = said(In("s", lines(t, Dropped("s", ls, n)...))); !slices.Equal(kept, want) {
			t.Errorf("from %d: %q, want %q", n, kept, want)
		}
	}
	again := lines(t, Dropped("s", ls, 1)...)
	if got := said(In("s", lines(t, Dropped("s", again, 2)...))); !slices.Equal(got, []string{"turn m 7+1 dropped", "turn m stopped dropped"}) {
		t.Errorf("dropped again: %q", got)
	}
}
