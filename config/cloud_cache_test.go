package config

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// server is a fake config server: each fetch gets the next of its
// answers, a model for the admin's defaults or an error, the last one
// over and over. It notes when it was asked.
type server struct {
	mu      sync.Mutex
	answers []any // string: a bundle whose config sets model; error
	asked   []time.Duration
	start   time.Time
}

func (s *server) fetch(string) (*Bundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, time.Since(s.start))
	a := s.answers[0]
	if len(s.answers) > 1 {
		s.answers = s.answers[1:]
	}
	if err, ok := a.(error); ok {
		return nil, err
	}
	return &Bundle{Config: Fragments{EnterpriseManaged: []Fragment{
		{ID: "cfg-1", Name: "org", Contents: fmt.Sprintf("model = %q\n", a)},
	}}}, nil
}

func (s *server) times() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.asked...)
}

// modelOf is the model the bundle c has sets; "" for none.
func modelOf(t *testing.T, c *BundleCache) string {
	t.Helper()
	b, err := c.Fetch("https://config.corp.example")
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(b.Config.EnterpriseManaged[0].Contents, "model = \""), "\"\n")
}

// TestBundleCacheRefresh: fetched once as the program starts, then every
// 15 minutes; a refresh that fails keeps the bundle there is.
func TestBundleCacheRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		down := errors.New("503 Service Unavailable")
		s := &server{answers: []any{"gpt-6-mini", "gpt-6-luna", down}, start: time.Now()}
		c := NewBundleCache(s.fetch)
		if got := modelOf(t, c); got != "gpt-6-mini" {
			t.Fatalf("at start: %q", got)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go c.Run(ctx)

		time.Sleep(RefreshInterval - time.Second)
		if got := modelOf(t, c); got != "gpt-6-mini" || len(s.times()) != 1 {
			t.Errorf("before 15 minutes: %q, %d fetches", got, len(s.times()))
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := modelOf(t, c); got != "gpt-6-luna" {
			t.Errorf("after 15 minutes: %q, want the admin's new one", got)
		}
		time.Sleep(RefreshInterval)
		synctest.Wait()
		if got := modelOf(t, c); got != "gpt-6-luna" {
			t.Errorf("the server down: %q, want the one there was", got)
		}
		if want := []time.Duration{0, RefreshInterval, 2 * RefreshInterval}; fmt.Sprint(s.times()) != fmt.Sprint(want) {
			t.Errorf("fetched at %v, want %v", s.times(), want)
		}
	})
}

// TestBundleCacheStartupTimeout: the first fetch timed out: Load fails, as
// with no cache; the cache tries again every 5 seconds, not 15 minutes,
// and the loads after the one that gets through have the bundle.
func TestBundleCacheStartupTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slow := fmt.Errorf("fetching the bundle: %w", context.DeadlineExceeded)
		s := &server{answers: []any{slow, slow, "gpt-6-mini"}, start: time.Now()}
		c := NewBundleCache(s.fetch)
		o := adminHome(t, "", "[config_server]\nbase_url = \"https://config.corp.example\"\n")
		o.Fetch = c.Fetch
		if _, err := Load(o); err == nil || !strings.Contains(err.Error(), "kcodex does not start without it") {
			t.Fatalf("at start: err = %v", err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go c.Run(ctx)
		time.Sleep(11 * time.Second)
		synctest.Wait()
		st, err := Load(o)
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := st.Values(); v.Model != "gpt-6-mini" {
			t.Errorf("model %q, want the admin's", v.Model)
		}
		if want := []time.Duration{0, TimeoutRetryInterval, 2 * TimeoutRetryInterval}; fmt.Sprint(s.times()) != fmt.Sprint(want) {
			t.Errorf("fetched at %v, want %v", s.times(), want)
		}
	})
}
