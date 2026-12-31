package engine

import (
	"github.com/programming-pupil/kernel-codex/dialect"
)

// Lesson 108: what the user hears of a conversation that goes on with another provider. Nothing
// in it is lost, for the session keeps all of it; and yet the model has it in other words from
// here on, and some of it not at all. Codex says nothing of the kind.

// Moved: the turn goes to another provider than the one that answered last. It is told once,
// before the first request.
type Moved struct {
	From, To string // by the ids the config has for them
	// Rewritten is how many things of each kind go out in other words, for all that is known of
	// the new one's server.
	Rewritten dialect.Tally
	// Thoughts and Lookups are not sent: what the model thought, where the API has no place for
	// it, or the server takes no thoughts in plain words; and the searches for tools, where the
	// tools are all in the request.
	Thoughts, Lookups int
}

// NotRead: the server does not know things of a kind that is in the conversation, or among the
// tools: Err is what it said of the first. All N of them go out in other words from now on, or,
// if they are thoughts, not at all, and the request has been sent again so. It is told once for each kind, and may come with no turn
// running, after a warmup.
type NotRead struct {
	Kind dialect.Set
	N    int
	Err  error
}

func (Moved) isEvent()   {}
func (NotRead) isEvent() {}
