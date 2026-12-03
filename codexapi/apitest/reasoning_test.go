package apitest_test

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 24: a summary of the reasoning, in pieces, the same at both
// layers: the server encodes the events, the client decodes them back.

// brief is what an event says about the reasoning, in a few words.
func brief(evs []codexapi.Event) []string {
	var out []string
	for _, ev := range evs {
		switch ev := ev.(type) {
		case codexapi.OutputItemAdded:
			out = append(out, "added "+ev.Item.Type+" "+ev.Item.ID)
		case codexapi.ReasoningSummaryPartAdded:
			out = append(out, fmt.Sprintf("part %s %d", ev.ItemID, ev.SummaryIndex))
		case codexapi.ReasoningSummaryTextDelta:
			out = append(out, fmt.Sprintf("delta %s %d %q", ev.ItemID, ev.SummaryIndex, ev.Delta))
		case codexapi.ReasoningSummaryTextDone:
			out = append(out, fmt.Sprintf("done %s %d %q", ev.ItemID, ev.SummaryIndex, ev.Text))
		case codexapi.ReasoningTextDelta:
			out = append(out, fmt.Sprintf("text %s %d %q", ev.ItemID, ev.ContentIndex, ev.Delta))
		case codexapi.OutputItemDone:
			var summary []string
			for _, p := range ev.Item.Summary {
				summary = append(summary, p.Text)
			}
			out = append(out, fmt.Sprintf("item %s %s %q", ev.Item.Type, ev.Item.ID, summary))
		default:
			out = append(out, fmt.Sprintf("%T", ev))
		}
	}
	return out
}

func TestSummaryBothLayers(t *testing.T) {
	var got [2][]codexapi.Event
	i := 0
	layers(t, func(t *testing.T, m model.Model, _ func() []model.Prompt) {
		s, err := m.Stream(t.Context(), model.Prompt{Model: "fake", Input: []codexapi.Item{codexapi.UserMessage("说好")},
			Reasoning: &codexapi.Reasoning{Summary: "auto"}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		for {
			ev, err := s.Recv()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			got[i] = append(got[i], ev)
		}
		i++
	}, modeltest.Summarized([]string{"**先看问题**\n\n要说好。", "**再答**"}, modeltest.Message("final_answer", "好。")))
	if a, b := brief(got[0]), brief(got[1]); !slices.Equal(a, b) {
		t.Errorf("events differ:\nmodel %q\nhttp  %q", a, b)
	}
	var deltas, parts int
	for _, ev := range got[1] {
		switch ev.(type) {
		case codexapi.ReasoningSummaryTextDelta:
			deltas++
		case codexapi.ReasoningSummaryTextDone:
			parts++
		}
	}
	if deltas != 6 || parts != 2 { // 14 characters and 6, four at a time
		t.Errorf("%d deltas in %d parts, want 6 in 2", deltas, parts)
	}
}

// TestEncodeReasoningText: the reasoning's own text goes over the wire
// too, part by part.
func TestEncodeReasoningText(t *testing.T) {
	r := modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "resp_1"},
		codexapi.ReasoningTextDelta{ItemID: "rs_1", ContentIndex: 1, Delta: "想"},
		codexapi.Completed{ResponseID: "resp_1"}}}
	var got [2][]codexapi.Event
	i := 0
	layers(t, func(t *testing.T, m model.Model, _ func() []model.Prompt) {
		s, err := m.Stream(t.Context(), model.Prompt{Model: "fake", Input: []codexapi.Item{codexapi.UserMessage("说好")}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		for {
			ev, err := s.Recv()
			if err != nil {
				break
			}
			got[i] = append(got[i], ev)
		}
		i++
	}, r)
	if a, b := brief(got[0]), brief(got[1]); !slices.Equal(a, b) || len(b) != 3 {
		t.Errorf("events differ:\nmodel %q\nhttp  %q", a, b)
	}
}
