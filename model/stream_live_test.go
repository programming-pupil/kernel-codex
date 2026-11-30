package model_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// recording is a reply recorded from the real API with kcodex debug events
// -raw: the model wrote a commentary, then called read_file three times.
// The encrypted reasoning is cut short; everything else is as it came.
const recording = "../codexapi/testdata/stream_commentary_calls.sse"

// TestRecordedStream plays the recording back over HTTP and holds the
// stream reader to the rules of a real stream. It is free, every time;
// TestLiveStream asks the API itself, in case the API has moved on.
func TestRecordedStream(t *testing.T) {
	raw, err := os.ReadFile(recording)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = w.Write(raw)
	}))
	defer srv.Close()
	s, err := model.Streaming{Client: &codexapi.Client{BaseURL: srv.URL}}.Stream(context.Background(), model.Prompt{})
	if err != nil {
		t.Fatal(err)
	}
	checkStream(t, recv(t, s), raw)
}

// TestLiveStream holds the stream reader to the real API: one request,
// streamed, checked the same way as the recording. It runs only with
// KCODEX_LIVE=1 (make live), like TestLive in modeltest.
func TestLiveStream(t *testing.T) {
	if os.Getenv("KCODEX_LIVE") != "1" {
		t.Skip("calls the real API (1 request): set KCODEX_LIVE=1 and OPENAI_API_KEY to run it")
	}
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		t.Fatal("KCODEX_LIVE=1 but OPENAI_API_KEY is not set")
	}
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	name := os.Getenv("KCODEX_LIVE_MODEL")
	if name == "" {
		name = "gpt-6-luna"
	}
	var trace bytes.Buffer
	m := model.Streaming{Client: &codexapi.Client{BaseURL: base, APIKey: key, Trace: &trace}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	readFile := codexapi.FunctionTool("read_file", "读取工作目录里的一个文本文件，返回全文。",
		json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},`+
			`"required":["path"],"additionalProperties":false}`))
	s, err := m.Stream(ctx, model.Prompt{
		Model: name,
		Input: []codexapi.Item{
			codexapi.DeveloperMessage("先用一句话说你要看哪些文件，再调用 read_file。"),
			codexapi.UserMessage("go.mod 和 Makefile 里的 Go 版本对得上吗？"),
		},
		Tools:     []codexapi.Tool{readFile},
		Reasoning: &codexapi.Reasoning{Effort: "low"},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := recv(t, s)
	_, wire, _ := strings.Cut(trace.String(), "← 200 OK\n")
	checkStream(t, events, []byte(wire))
}

func recv(t *testing.T, s model.Stream) []codexapi.Event {
	t.Helper()
	defer s.Close()
	var events []codexapi.Event
	for {
		ev, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return events
		}
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
}

// checkStream holds a stream to the rules kcodex reads it by:
//  1. Created first, Completed last;
//  2. every item starts with OutputItemAdded and ends with OutputItemDone,
//     one item at a time, in the same order;
//  3. the deltas of an item add up to the text or arguments of its done item;
//  4. the done items are the output that response.completed carries again.
//
// raw is the stream as it came, for the counts and for 4.
func checkStream(t *testing.T, events []codexapi.Event, raw []byte) {
	t.Helper()
	if len(events) < 2 {
		t.Fatalf("%d events", len(events))
	}
	if _, ok := events[0].(codexapi.Created); !ok {
		t.Errorf("first event is %T, want Created", events[0])
	}
	if _, ok := events[len(events)-1].(codexapi.Completed); !ok {
		t.Errorf("last event is %T, want Completed", events[len(events)-1])
	}

	var open string // the item being written
	pieces := map[string]string{}
	var done []codexapi.Item
	for _, ev := range events {
		switch ev := ev.(type) {
		case codexapi.OutputItemAdded:
			if open != "" {
				t.Errorf("%s added while %s is still open", ev.Item.ID, open)
			}
			open = ev.Item.ID
		case codexapi.OutputTextDelta:
			if ev.ItemID != open {
				t.Errorf("a delta for %s while %s is open", ev.ItemID, open)
			}
			pieces[ev.ItemID] += ev.Delta
		case codexapi.FunctionCallArgumentsDelta:
			if ev.ItemID != open {
				t.Errorf("a delta for %s while %s is open", ev.ItemID, open)
			}
			pieces[ev.ItemID] += ev.Delta
		case codexapi.OutputItemDone:
			if ev.Item.ID != open {
				t.Errorf("%s done, but %s is open", ev.Item.ID, open)
			}
			open = ""
			done = append(done, ev.Item)
			whole := ev.Item.Arguments
			if ev.Item.Type == "message" && len(ev.Item.Content) > 0 {
				whole = ev.Item.Content[0].Text
			}
			if p, ok := pieces[ev.Item.ID]; ok && p != whole {
				t.Errorf("%s: the deltas add up to %q, the done item has %q", ev.Item.ID, p, whole)
			}
		}
	}

	// What the wire carried: the kinds of events and how many of each,
	// and response.completed's own copy of the output.
	counts := map[string]int{}
	var completed struct {
		Response struct {
			Output  []codexapi.Item `json:"output"`
			EndTurn *bool           `json:"end_turn"`
		} `json:"response"`
	}
	obfuscated := 0
	r := codexapi.NewSSEReader(bytes.NewReader(raw))
	for {
		sse, err := r.Next()
		if err != nil {
			break
		}
		var e struct {
			Type        string  `json:"type"`
			Obfuscation *string `json:"obfuscation"`
		}
		_ = json.Unmarshal([]byte(sse.Data), &e)
		counts[e.Type]++
		if e.Obfuscation != nil {
			obfuscated++
		}
		if e.Type == "response.completed" {
			_ = json.Unmarshal([]byte(sse.Data), &completed)
		}
	}
	got, want := jsonOf(t, done), jsonOf(t, completed.Response.Output)
	if got != want {
		t.Errorf("the done items differ from response.completed's output:\n done: %s\n completed: %s", got, want)
	}

	var kinds []string
	for k := range counts {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	var b strings.Builder
	for _, k := range kinds {
		fmt.Fprintf(&b, "\n  %-42s %3d", k, counts[k])
	}
	t.Logf("%d events on the wire, %d handed to the engine:%s", sum(counts), len(events), b.String())
	t.Logf("deltas with an obfuscation field: %d", obfuscated)
	t.Logf("%d done items, the same as response.completed's output; end_turn sent: %v",
		len(done), completed.Response.EndTurn != nil)
}

func jsonOf(t *testing.T, items []codexapi.Item) string {
	t.Helper()
	data, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func sum(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}
