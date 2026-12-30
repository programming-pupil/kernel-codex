package engine

import (
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 36: the server may hand a request to another model than the one
// it names, and say so (codexapi.ServerModel). The turn tells its caller,
// once, and changes nothing: the next request asks for the same model,
// for the server decides each request afresh; nothing goes into the
// history, for the model would read it as something the user said. Codex
// does the same (maybe_warn_on_server_model_mismatch in core/src/session/
// mod.rs); it used to record a warning in the history, as a user message,
// and took that out (PR #22243).

// Rerouted: the server says reply N was written by To, not by From, the
// model the turn asked for. It comes once a turn, for the first reply that
// says so, though every request after it may be rerouted too. Codex's
// ModelReroute; Codex gives a reason as well, always high-risk cyber
// activity, the one reason its backend reroutes for. kcodex may talk to
// any server, and says only what the server said.
type Rerouted struct {
	N        int
	From, To string
}

func (Rerouted) isEvent() {}

// turnNotes is what a turn remembers it has told its caller, so as not to
// tell it twice. RunTurn makes one; only the turn's goroutine touches it.
type turnNotes struct {
	rerouted, verification bool
}

// serverModel takes up the model the server says wrote the reply. Names
// are compared in any letter case, as Codex does: only another name is
// another model.
func (r *round) serverModel(m string) {
	if m != "" && !strings.EqualFold(m, r.cfg.ModelName) {
		r.account.Model = m // Lesson 89
	}
	notes := r.cfg.notes
	if notes == nil || notes.rerouted || m == "" || strings.EqualFold(m, r.cfg.ModelName) {
		return
	}
	notes.rerouted = true
	r.cfg.notify(Rerouted{N: r.n, From: r.cfg.ModelName, To: m})
}

// SafetyBuffering: the server's safety checks are taking a longer look at
// reply N, which asked for Model, so it is slow to come; FasterModel, if
// the server names one, would answer sooner. It comes each time the
// server says so, as Codex's core passes each on: saying it once is for
// the caller to do. Codex's TUI then offers to send the turn again on the
// faster model; kcodex's exec only says so.
type SafetyBuffering struct {
	N     int
	Model string
	codexapi.SafetyBuffering
}

func (SafetyBuffering) isEvent() {}

// VerificationRecommended: the server recommends, with reply N, that the
// user be verified for Programs. It comes once a turn, as in Codex.
type VerificationRecommended struct {
	N        int
	Programs []string
}

func (VerificationRecommended) isEvent() {}

func (r *round) verification(programs []string) {
	notes := r.cfg.notes
	if notes == nil || notes.verification {
		return
	}
	notes.verification = true
	r.cfg.notify(VerificationRecommended{N: r.n, Programs: programs})
}
