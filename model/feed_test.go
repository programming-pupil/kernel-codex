package model

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestFeed: the events in order, then io.EOF, then the channel closes, and
// the stream is closed.
func TestFeed(t *testing.T) {
	s := &closeCounter{Stream: Replay(codexapi.Created{ResponseID: "resp_1"},
		codexapi.OutputItemDone{Item: codexapi.UserMessage("一")}, codexapi.Completed{ResponseID: "resp_1"})}
	var got []string
	for r := range Feed(s, nil) {
		switch {
		case r.Err != nil:
			got = append(got, r.Err.Error())
		default:
			got = append(got, typeName(r.Event))
		}
	}
	want := []string{"created", "item", "completed", "EOF"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if s.closed.Load() != 1 {
		t.Errorf("Close called %d times, want 1", s.closed.Load())
	}
}

// TestFeedStop: once stop is closed, Feed hands over nothing more and
// closes the stream, though the stream has more to give.
func TestFeedStop(t *testing.T) {
	events := make([]codexapi.Event, 1000)
	for i := range events {
		events[i] = codexapi.Created{ResponseID: "resp_1"}
	}
	s := &closeCounter{Stream: Replay(events...)}
	stop := make(chan struct{})
	ch := Feed(s, stop)
	<-ch
	close(stop)
	deadline := time.After(time.Second)
	for s.closed.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("the stream is still open a second after stop")
		case <-time.After(time.Millisecond):
		}
	}
}

// TestFeedIdleClock is Lesson 5's trade-off, settled. The server sends an
// event every 100ms, well within the idle timeout of 500ms; the reader
// takes 600ms over the first one. Calling Recv itself, the reader is what the
// clock measures: the stream times out though the server never paused.
// Through Feed, the clock measures the server, and the reply comes whole.
func TestFeedIdleClock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 8; i++ {
			_, _ = io.WriteString(w, `data: {"type":"response.created","response":{"id":"resp_1"}}`+"\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
		_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"id":"resp_1"}}`+"\n\n")
	}))
	defer srv.Close()
	m := Streaming{Client: &codexapi.Client{BaseURL: srv.URL, APIKey: "test-key", IdleTimeout: 500 * time.Millisecond}}
	slow := 600 * time.Millisecond

	t.Run("Recv", func(t *testing.T) {
		s, err := m.Stream(context.Background(), Prompt{Model: "fake"})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		start := time.Now()
		for n := 0; ; n++ {
			_, err := s.Recv()
			if err != nil {
				t.Logf("%.2fs: after %d events: %v", time.Since(start).Seconds(), n, err)
				if !errors.Is(err, codexapi.ErrIdleTimeout) {
					t.Fatalf("Recv: %v, want %v", err, codexapi.ErrIdleTimeout)
				}
				return
			}
			if n == 0 {
				time.Sleep(slow) // the reader is busy; nobody reads
			}
		}
	})
	t.Run("Feed", func(t *testing.T) {
		s, err := m.Stream(context.Background(), Prompt{Model: "fake"})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		n := 0
		for r := range Feed(s, nil) {
			if r.Err != nil {
				t.Logf("%.2fs: after %d events: %v", time.Since(start).Seconds(), n, r.Err)
				if !errors.Is(r.Err, io.EOF) || n != 9 {
					t.Fatalf("after %d events: %v, want io.EOF after 9", n, r.Err)
				}
				return
			}
			if n++; n == 1 {
				time.Sleep(slow) // the reader is busy; Feed reads on
			}
		}
	})
}

type closeCounter struct {
	Stream
	closed atomic.Int32
}

func (s *closeCounter) Close() error {
	s.closed.Add(1)
	return s.Stream.Close()
}

func typeName(ev codexapi.Event) string {
	switch ev.(type) {
	case codexapi.Created:
		return "created"
	case codexapi.OutputItemDone:
		return "item"
	case codexapi.Completed:
		return "completed"
	}
	return "other"
}
