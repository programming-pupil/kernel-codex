package kcodex_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 77: under which key the server keeps what a session sends.

// keys are the prompt_cache_key of each request s got, as it is in the
// body: "-" if it is not.
func keys(t *testing.T, s *apitest.Server) []string {
	t.Helper()
	var out []string
	for _, r := range s.Requests() {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		key := "-"
		if raw, ok := body["prompt_cache_key"]; ok {
			if err := json.Unmarshal(raw, &key); err != nil {
				t.Fatal(err)
			}
		}
		out = append(out, key)
	}
	return out
}

// TestCacheKey: all the requests of a session go under one key, its id,
// also once its settings have changed; under the program's, if it has one;
// under none, and with no such field, if that is what it says. A server that
// speaks Chat Completions is not sent one.
func TestCacheKey(t *testing.T) {
	for _, tt := range []struct {
		name  string
		layer kcodextest.Layer
		key   func(id string) string
		want  func(id string) string
	}{
		{"the session's", kcodextest.HTTP, nil, func(id string) string { return id }},
		{"the program's", kcodextest.HTTP, func(string) string { return "shop:42" }, func(string) string { return "shop:42" }},
		{"none", kcodextest.HTTP, func(string) string { return "" }, func(string) string { return "-" }},
		{"over Chat Completions", kcodextest.Chat, nil, func(string) string { return "-" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := kcodextest.NewWith(t, kcodextest.Options{Layer: tt.layer, Files: map[string]string{"a.txt": "A"},
				Config: kcodex.Config{CacheKey: tt.key}},
				modeltest.Items(modeltest.Call("call_1", "read_file", `{"path":"a.txt"}`)),
				modeltest.Answer("一。"), modeltest.Answer("二。"))
			if _, err := h.Run("一"); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Session.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Effort: kcodex.Value("high")}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Run("二"); err != nil {
				t.Fatal(err)
			}
			want := tt.want(h.Session.ID())
			if got := keys(t, h.API); !slices.Equal(got, []string{want, want, want}) {
				t.Errorf("the keys are %q, want %q each time", got, want)
			}
		})
	}
}

// TestCacheKeyGoesOn: a session resumed goes under the key it had. A fork
// goes under its own; with SameCache under that of the session forked, open
// or not, a fork with SameCache itself or not.
func TestCacheKeyGoesOn(t *testing.T) {
	m := modeltest.NewFunc(t, func(int, model.Prompt) modeltest.Reply { return modeltest.Answer("好。") })
	dir := filepath.Join(t.TempDir(), "sessions")
	a := forkAgent(t, dir, m, "low")
	key := func(s *kcodex.Session) string {
		t.Helper()
		t.Cleanup(func() { _ = s.Close() }) // before dir is removed
		run(t, s, "接着说")
		ks := m.CacheKeys()
		return ks[len(ks)-1]
	}
	fork := func(id string, p kcodex.ForkParams) *kcodex.Session {
		t.Helper()
		s, err := a.Fork(t.Context(), id, p)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	src := a.Start(t.Context())
	id := src.ID()
	if got := key(src); got != id {
		t.Errorf("the session's key is %q, want its id %s", got, id)
	}
	own, same := fork(id, kcodex.ForkParams{}), fork(id, kcodex.ForkParams{SameCache: true})
	if got := key(own); got != own.ID() || got == id {
		t.Errorf("a fork's key is %q, want its own id %s", got, own.ID())
	}
	if got := key(same); got != id {
		t.Errorf("with SameCache a fork's key is %q, want %s", got, id)
	}
	if got := key(fork(same.ID(), kcodex.ForkParams{SameCache: true})); got != id {
		t.Errorf("a fork of that fork: %q, want %s", got, id)
	}
	path := src.RolloutPath()
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	if got := key(fork(id, kcodex.ForkParams{SameCache: true})); got != id {
		t.Errorf("a fork of the session once closed: %q, want %s", got, id)
	}
	saved, err := rollout.Open(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	back, err := a.Resume(t.Context(), saved)
	if err != nil {
		t.Fatal(err)
	}
	if got := key(back); got != id {
		t.Errorf("resumed, the session's key is %q, want %s", got, id)
	}
}
