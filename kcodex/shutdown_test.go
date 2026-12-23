package kcodex

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Closing every session of an Agent. Lesson 41.

// TestShutdown: three sessions; the second one's reply said the model
// catalog changed, and the session is fetching it, on the side, from a
// server that never answers. Its Close waits for the fetch, up to
// models.FetchTimeout (Lesson 34). Shutdown, given 2 seconds, closes the
// other two meanwhile, and says the second timed out: it is still in the
// table. Shutdown again waits for it.
func TestShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fetching := make(chan time.Time, 1)
		mgr := models.NewManager(models.Source{Fetch: func(ctx context.Context, _ string) (*codexapi.ModelsReply, error) {
			select {
			case fetching <- time.Now():
			default:
			}
			<-ctx.Done() // no answer: FetchTimeout ends it
			return nil, ctx.Err()
		}}, nil)
		changed := modeltest.Answer("二。")
		changed.Header = http.Header{codexapi.ModelsETagHeader: {`"v2"`}}
		m := modeltest.New(t, modeltest.Answer("一。"), changed, modeltest.Answer("三。"))
		a, err := New(Config{Model: m, ModelName: "gpt-6-luna", Models: mgr})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, q := range []string{"问题一", "问题二", "问题三"} {
			time.Sleep(time.Millisecond) // a millisecond of its own: the ids sort as they started
			s := a.Start(t.Context())
			defer func() { _ = s.Close() }() // whatever Shutdown did
			if _, err := s.Run(t.Context(), q, nil); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, s.ID())
		}
		if got := a.Sessions(); !slices.Equal(got, ids) {
			t.Fatalf("Sessions = %q, want %q: in the order they started", got, ids)
		}
		fetched := <-fetching // the second session's check of the catalog is on its way

		began := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		r := a.Shutdown(ctx)
		cancel()
		if took := time.Since(began); took != 2*time.Second {
			t.Errorf("Shutdown took %v, want 2s: as long as ctx gave it", took)
		}
		closed := []string{ids[0], ids[2]}
		if !slices.Equal(r.Closed, closed) || len(r.Failed) != 0 || !slices.Equal(r.TimedOut, ids[1:2]) {
			t.Errorf("Shutdown = %+v; want closed %q, timed out %q", r, closed, ids[1:2])
		}
		if got := a.Sessions(); !slices.Equal(got, ids[1:2]) {
			t.Errorf("after Shutdown: Sessions = %q, want the one that timed out, %q", got, ids[1:2])
		}

		r = a.Shutdown(t.Context())
		if took := time.Since(fetched); took != models.FetchTimeout {
			t.Errorf("closed %v after the fetch began, want %v: as the fetch ended", took, models.FetchTimeout)
		}
		if !slices.Equal(r.Closed, ids[1:2]) || len(r.Failed)+len(r.TimedOut) != 0 {
			t.Errorf("Shutdown again = %+v; want closed %q", r, ids[1:2])
		}
		if got := a.Sessions(); len(got) != 0 {
			t.Errorf("Sessions = %q, want none", got)
		}
	})
}

// TestShutdownFailed: a session whose file could not be written closes
// all the same, and Shutdown says so.
func TestShutdownFailed(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // a file where the folder goes
		t.Fatal(err)
	}
	a, err := New(Config{Model: modeltest.New(t, modeltest.Answer("好。")), ModelName: "gpt-6-luna", SessionsDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	wrote, idle := a.Start(t.Context()), a.Start(t.Context())
	if _, err := wrote.Run(t.Context(), "你好", nil); err != nil {
		t.Fatal(err)
	}
	r := a.Shutdown(t.Context())
	if !slices.Equal(r.Failed, []string{wrote.ID()}) || !slices.Equal(r.Closed, []string{idle.ID()}) || len(r.TimedOut) != 0 {
		t.Errorf("Shutdown = %+v; want failed %s, closed %s", r, wrote.ID(), idle.ID())
	}
	if got := a.Sessions(); len(got) != 0 {
		t.Errorf("Sessions = %q, want none", got)
	}
}
