package engine

import "github.com/programming-pupil/kernel-codex/codexapi"

// Lesson 96: a turn stops for a moment between two requests, and goes on. The
// conversation got long, and has to be made short before the model is asked
// again: that takes a request of its own (Ask), and leaves the turn with another
// history, other tools in it, another place in the server's cache. So the turn
// does not do it in passing. It hands itself back (Config.Pause), whoever runs it
// does what there is to do, sets it up again as for a turn that starts, and has it
// go on from where it was (Config.From).

// Paused is a turn between two of its requests: every call has its result, and
// what came in meanwhile was not taken yet. It holds what a turn knows besides
// its history.
type Paused struct {
	// Requests is how many the turn has sent. Whoever sends some while it is
	// paused adds them, so that no two have the same number.
	Requests int

	state *codexapi.TurnState // the way the server gave it (Lesson 30)
	notes *turnNotes          // what its caller was told once (Lesson 36)
	// called: a reply had calls in it, and a tool_choice that makes the model
	// call has done what it is for (Lesson 49).
	called bool
}

// goOn is cfg for a turn that goes on from cfg.From, and what it has sent so far.
// Without one, it is a turn that starts.
func (cfg *Config) goOn() (sent int) {
	from := cfg.From
	if from == nil {
		from = &Paused{}
	}
	cfg.turnState, cfg.notes = from.state, from.notes
	if cfg.turnState == nil {
		cfg.turnState = &codexapi.TurnState{} // a turn of its own: no token yet (Lesson 30)
	}
	if cfg.notes == nil {
		cfg.notes = &turnNotes{} // and nothing told yet (Lesson 36)
	}
	if from.called && cfg.ToolChoice.Forces() {
		cfg.ToolChoice = nil
	}
	return from.Requests
}
