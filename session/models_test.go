package session

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 34: the catalog from the server, in a session.

// serverLuna is a catalog in which the server lists gpt-6-luna with three
// efforts, no xhigh, and no tier.
var serverLuna = []byte(`{"models":[{"slug":"gpt-6-luna","display_name":"gpt-6-luna","visibility":"list",` +
	`"priority":1,"supported_in_api":true,"default_reasoning_level":"medium","supported_reasoning_levels":[` +
	`{"effort":"low","description":""},{"effort":"medium","description":""},{"effort":"high","description":""}],` +
	`"support_verbosity":false,"shell_type":"shell_command","truncation_policy":{"mode":"tokens","limit":10000}}]}`)

// catalogServer is a fake Source.Fetch that serves body, counts its
// fetches, and, if hold is not nil, answers only once hold is closed.
type catalogServer struct {
	body    []byte
	hold    chan struct{}
	fetched atomic.Int32
}

func (c *catalogServer) fetch(ctx context.Context, _ string) (*codexapi.ModelsReply, error) {
	c.fetched.Add(1)
	if c.hold != nil {
		select {
		case <-c.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &codexapi.ModelsReply{Body: c.body, ETag: `"v2"`}, nil
}

// modelsConfig is config(m) with a catalog from srv, and settings that ask
// for xhigh and priority.
func modelsConfig(m *modeltest.Model, srv *catalogServer) (Config, *models.Manager) {
	mgr := models.NewManager(models.Source{Fetch: srv.fetch, Identity: "id"}, nil)
	cfg := config(m)
	cfg.Models, cfg.Lookup = mgr, mgr.Lookup
	cfg.Engine.Reasoning = &codexapi.Reasoning{Effort: "xhigh"}
	cfg.Engine.ServiceTier = models.TierPriority
	return cfg, mgr
}

// waitApplied reads events up to the next SettingsApplied, and returns it.
func waitApplied(t *testing.T, s *Session) SettingsApplied {
	t.Helper()
	for {
		if a, ok := next(t, s).Msg.(SettingsApplied); ok {
			return a
		}
	}
}

// TestModelsETagOnTheSide: a reply that comes with an ETag other than the
// catalog's has the catalog fetched again, and the turn does not wait for
// the fetch: it ends while the server still holds the catalog back. The
// catalog that comes takes xhigh and priority from gpt-6-luna: the
// settings come down to high and the standard tier, SettingsApplied says
// so, and the next turn asks for them, by the server's entry: its summary
// (auto, the default of an entry that says none), no verbosity.
func TestModelsETagOnTheSide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reply := modeltest.Answer("一。")
		reply.Header = http.Header{codexapi.ModelsETagHeader: {`"v2"`}}
		m := modeltest.New(t, reply, modeltest.Answer("二。"))
		srv := &catalogServer{body: serverLuna, hold: make(chan struct{})}
		cfg, _ := modelsConfig(m, srv)
		s := Start(t.Context(), cfg)
		next(t, s) // SessionConfigured
		startTurn(t, s, "第一轮")
		synctest.Wait() // the turn is over; the fetch waits for hold
		if srv.fetched.Load() != 1 {
			t.Fatalf("%d fetches after the reply with the ETag, want 1", srv.fetched.Load())
		}
		close(srv.hold)
		if a := waitApplied(t, s); a.Settings.Effort != "high" || a.Settings.ServiceTier != models.TierDefault {
			t.Fatalf("SettingsApplied %+v", a.Settings)
		}
		startTurn(t, s, "第二轮")
		if got, want := sent(m), []string{"gpt-6-luna/xhigh//low/priority", "gpt-6-luna/high/auto//"}; !slices.Equal(got, want) {
			t.Errorf("sent %q,\nwant %q", got, want)
		}
		_ = s.ShutdownAndWait(t.Context())
	})
}

// TestShutdownWaitsForCheck: a check of the catalog still under way when
// the session shuts down is waited for, as long as the server takes, up
// to models.FetchTimeout: exec ends with its session, and the catalog the
// server says is new must still reach the cache.
func TestShutdownWaitsForCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reply := modeltest.Answer("一。")
		reply.Header = http.Header{codexapi.ModelsETagHeader: {`"v2"`}}
		srv := &catalogServer{body: serverLuna, hold: make(chan struct{})}
		cfg, mgr := modelsConfig(modeltest.New(t, reply), srv)
		s := Start(t.Context(), cfg)
		next(t, s)
		startTurn(t, s, "第一轮")
		done := make(chan error, 1)
		go func() { done <- s.ShutdownAndWait(context.Background()) }()
		time.Sleep(time.Second) // the fake clock: the server takes a second
		select {
		case err := <-done:
			t.Fatalf("the shutdown did not wait for the check (%v)", err)
		default:
		}
		close(srv.hold)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if st := mgr.Status(); st.From != models.FromServer || st.ETag != `"v2"` {
			t.Errorf("after the shutdown: %+v", st)
		}

		// A server that never answers holds the shutdown up for the time a
		// fetch may take, and no longer.
		srv = &catalogServer{body: serverLuna, hold: make(chan struct{})}
		cfg, _ = modelsConfig(modeltest.New(t, reply), srv)
		s = Start(t.Context(), cfg)
		next(t, s)
		startTurn(t, s, "第一轮")
		start := time.Now()
		if err := s.ShutdownAndWait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(start); waited != models.FetchTimeout {
			t.Errorf("the shutdown waited %v, want %v", waited, models.FetchTimeout)
		}
	})
}

// TestCatalogNextTurn: a catalog that comes while a turn runs is for the
// turns after it. The turn running asks again, after its tool call, for
// what it took as it started; the next turn asks for the settings the
// catalog brought.
func TestCatalogNextTurn(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t,
		modeltest.Items(modeltest.Call("c1", "lookup", `{}`)).Hold(0, g), modeltest.Answer("一。"),
		modeltest.Answer("二。"))
	srv := &catalogServer{body: serverLuna}
	cfg, mgr := modelsConfig(m, srv)
	s := Start(t.Context(), cfg)
	next(t, s)
	r, err := s.StartTurn(t.Context(), "第一轮")
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	if err := mgr.Refresh(t.Context(), models.Online); err != nil {
		t.Fatal(err)
	}
	if a := waitApplied(t, s); a.Settings.Effort != "high" {
		t.Fatalf("SettingsApplied %+v", a.Settings)
	}
	g.Open()
	complete(t, s, r.TurnID)
	startTurn(t, s, "第二轮")
	want := []string{"gpt-6-luna/xhigh//low/priority", "gpt-6-luna/xhigh//low/priority", "gpt-6-luna/high/auto//"}
	if got := sent(m); !slices.Equal(got, want) {
		t.Errorf("sent %q,\nwant %q", got, want)
	}
}

// TestCatalogFit: a model the server does not list keeps its settings:
// the catalog says nothing of it. A session that starts after the catalog
// came fits its settings at once, before any turn.
func TestCatalogFit(t *testing.T) {
	other := &catalogServer{body: []byte(`{"models":[]}`)}
	cfg, mgr := modelsConfig(modeltest.New(t), other)
	if err := mgr.Refresh(t.Context(), models.Online); err != nil {
		t.Fatal(err)
	}
	s := Start(t.Context(), cfg)
	next(t, s)
	if st := s.Settings(); st.Effort != "xhigh" {
		t.Fatalf("a model the server does not list: %+v", st)
	}

	cfg, mgr = modelsConfig(modeltest.New(t), &catalogServer{body: serverLuna})
	if err := mgr.Refresh(t.Context(), models.Online); err != nil {
		t.Fatal(err)
	}
	s = Start(t.Context(), cfg)
	if st := s.Settings(); st.Effort != "high" { // in force already: the first turn takes it
		t.Fatalf("settings at start: %+v", st)
	}
	next(t, s) // SessionConfigured
	if a := waitApplied(t, s); a.Settings.Effort != "high" || a.Settings.ServiceTier != models.TierDefault {
		t.Fatalf("SettingsApplied %+v", a.Settings)
	}
}

// Fit, case by case: the highest effort listed that is no higher; ultra
// to the default; an effort of the program's own, or a model that lists
// none, left; priority, fast and ultrafast to the standard tier unless
// listed; flex left.
func TestFit(t *testing.T) {
	c, err := models.ParseCatalog(serverLuna)
	if err != nil {
		t.Fatal(err)
	}
	luna := c.Models[0]
	none := luna
	none.SupportedReasoningLevels = nil
	priority := luna
	priority.ServiceTiers = []models.ServiceTier{{ID: "priority"}}
	for _, tc := range []struct {
		m                                  models.Info
		effort, tier, wantEffort, wantTier string
	}{
		{luna, "xhigh", "", "high", ""},
		{luna, "max", "flex", "high", "flex"},
		{luna, "minimal", "", "minimal", ""}, // nothing lower is listed
		{luna, "ultra", "fast", "medium", "default"},
		{luna, "mine", "ultrafast", "mine", "default"},
		{none, "xhigh", "priority", "xhigh", "default"},
		{priority, "high", "priority", "high", "priority"},
	} {
		e, tier := tc.m.Fit(tc.effort, tc.tier)
		if e != tc.wantEffort || tier != tc.wantTier {
			t.Errorf("Fit(%q, %q) = %q, %q; want %q, %q", tc.effort, tc.tier, e, tier, tc.wantEffort, tc.wantTier)
		}
	}
}
