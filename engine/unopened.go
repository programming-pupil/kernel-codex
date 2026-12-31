package engine

// Lesson 103: what the conversation has in it that only a server can read, and does not.

// Unopened is what the server made of the conversation, and the turn's model cannot open. It
// is the reason Sealed.
type Unopened struct {
	SealedFor
	// Provider is at whose server it was made.
	Provider string
	// Said is what the server said when it was sent that; nil: it was not, for it was known.
	Said error
}

// ThoughtsLeftOut: the server could not open what the model had thought, for another server
// made it, or this one with another key: Err is what it said. N such items go out no more. The
// turn goes on without them, with the same request otherwise. All: nor do any that come, till
// the session ends, for it was the second time in this turn. Codex has nothing like it: it
// sends them again, and each turn ends with that error (openai/codex#53713).
type ThoughtsLeftOut struct {
	N   int
	Err error
	All bool
}

func (ThoughtsLeftOut) isEvent() {}
