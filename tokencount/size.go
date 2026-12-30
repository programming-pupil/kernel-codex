package tokencount

// Size is about how many tokens a request has: what of it the server has
// counted already, and a guess at the rest. Lesson 88.
//
// A conversation only grows at its end (package history), and the usage of a
// reply counts all there was till then: what the request held, the tools in
// it, and what the reply wrote, its reasoning too. The next request is that
// again, and what came after. So the guess is at a little, however long the
// conversation is, and what it is off by does not add up from one request to
// the next. Codex counts so too (get_total_token_usage in
// core/src/context_manager/history.rs).
type Size struct {
	// Counted is the usage of the last reply that came with one, its input
	// and output together. 0: none did, and all of the request is estimated.
	Counted int64
	// Estimated is about what came after it.
	Estimated int64
	// Window is what the model takes: its context window, less the part kept
	// free (models.Info.UsableContextWindow). 0: not known.
	Window int64
}

// Total is about how many tokens the request has.
func (s Size) Total() int64 { return s.Counted + s.Estimated }

// Left is how many more fit in Window, 0 if none, or if it is not known.
func (s Size) Left() int64 { return max(s.Window-s.Total(), 0) }

// PercentLeft is how much of Window is left, in whole percents, rounded down:
// it says 0 before it is full, and never the other way round. 0 if Window is
// not known.
//
// Codex takes 12,000 tokens off both numbers first, for the prompt and the
// tools, so that a new session shows 100% (percent_of_context_window_remaining
// in protocol/src/protocol.rs). What a session of kcodex starts with depends
// on its tools; 12,000 is too much for most, and then what it says is that
// nothing was used while something was. This says what there is.
func (s Size) PercentLeft() int {
	if s.Window <= 0 {
		return 0
	}
	return int(s.Left() * 100 / s.Window)
}
