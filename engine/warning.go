package engine

// Warning: something went wrong that does not stop the turn: it goes on,
// or ends, all the same. Message says what, for the user. The engine
// sends none of its own yet: the session sends one as a turn ends when it
// could not write the conversation down (Lesson 38). Codex's Warning event
// is the same, and its exec prints it after "warning:".
type Warning struct {
	Message string
}

func (Warning) isEvent() {}
