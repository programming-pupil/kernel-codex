package apitest

import (
	"encoding/json"
	"net/http"
)

// SayLimits makes the server say how much of the account's limits is used, as
// say has it at that moment: the headers of every reply over HTTP, whatever its
// status, x-codex-… or x-ratelimit-…. Over a WebSocket, where a reply has no
// headers, those of the group "codex" come as a codex.rate_limits event before
// each reply, as Codex's backend sends it; for an API key there is no such
// event, and none is sent, and a handshake says nothing either way, as with
// the real API. Lesson 90.
func (s *Server) SayLimits(say func() http.Header) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limits = say
}

// limitsNow is what SayLimits' function says now, nil if there is none.
func (s *Server) limitsNow() http.Header {
	s.mu.Lock()
	say := s.limits
	s.mu.Unlock()
	if say == nil {
		return nil
	}
	h := http.Header{}
	for k, vs := range say() { // its keys may be written any way
		for _, v := range vs {
			h.Add(k, v)
		}
	}
	return h
}

// limitsEvent says what h says of the group "codex".
func limitsEvent(h http.Header) map[string]any {
	if h.Get("x-codex-primary-used-percent") == "" && h.Get("x-codex-secondary-used-percent") == "" {
		return nil // an API key's: over a WebSocket, not a word
	}
	number := func(name string) any {
		if v := h.Get(name); v != "" {
			return json.RawMessage(v)
		}
		return nil
	}
	window := func(slot string) any {
		if h.Get("x-codex-"+slot+"-used-percent") == "" {
			return nil
		}
		return map[string]any{"used_percent": number("x-codex-" + slot + "-used-percent"),
			"window_minutes": number("x-codex-" + slot + "-window-minutes"), "reset_at": number("x-codex-" + slot + "-reset-at")}
	}
	e := map[string]any{"type": "codex.rate_limits", "rate_limits": map[string]any{"primary": window("primary"), "secondary": window("secondary")}}
	if has := h.Get("x-codex-credits-has-credits"); has != "" {
		e["credits"] = map[string]any{"has_credits": has == "true", "unlimited": h.Get("x-codex-credits-unlimited") == "true", "balance": h.Get("x-codex-credits-balance")}
	}
	return e
}
