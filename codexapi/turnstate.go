package codexapi

import (
	"net/http"
	"sync"
)

// TurnStateHeader carries the turn's sticky routing token. Lesson 30.
const TurnStateHeader = "x-codex-turn-state"

// TurnState is a turn's sticky routing: the server may answer a request
// with a token in TurnStateHeader, and every later request of the same
// turn sends it back, so that they all reach the same place, where what
// the turn has done so far is at hand. One per turn: the next turn starts
// with none. The first token is kept; a later one, another reply's, does
// not replace it. Codex keeps it so, in a OnceLock of its
// ModelClientSession, one per run_turn (core/src/client.rs). The zero
// value is a turn with no token yet; it may be used from any goroutine.
type TurnState struct {
	mu    sync.Mutex
	token string
}

// Token is the token the turn got, "" if none yet.
func (ts *TurnState) Token() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.token
}

// Keep keeps token if the turn has none yet. The client calls it with
// the token of a 200 OK reply; a fake server's stand-in may too.
func (ts *TurnState) Keep(token string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.token == "" {
		ts.token = token
	}
}

// take keeps the token of resp, a 200 OK, if it has one (Keep). A nil
// TurnState, a request with none, takes nothing.
func (ts *TurnState) take(resp *http.Response) {
	if ts == nil {
		return
	}
	if token := resp.Header.Get(TurnStateHeader); token != "" {
		ts.Keep(token)
	}
}
