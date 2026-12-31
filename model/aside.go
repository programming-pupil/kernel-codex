package model

// Lesson 104: a request that is sent beside the conversation's, at the same time as one of
// them may be, and is not one of them: a summary written while the turn goes on.
//
// Over HTTP that is nothing special. A WebSocket carries on from the last reply it had
// (previous_response_id), and keeps one connection for that: the one whose reply was last
// whole. If that was a request sent beside, the next one of the conversation finds nothing to
// go on from, and carries all of it once more. Codex sends its background compaction over
// HTTP, whatever the session goes over (run_background_compaction, core/src/
// compact_remote_v2.rs).
//
// The server's prompt cache goes by what a request starts with, and not by the connection: it
// is as good on the side. gpt-6-luna's had 4,998 tokens of 5,335 for a summary sent at the same
// time as the turn's next request, all that the one before had brought; and the request after
// those found all of its own there too (2026-12-31, twice out of twice).

// Asider is a Model that has a way of its own for a request beside the others.
type Asider interface {
	// Aside is the same model, reached so that nothing sent there changes what the next
	// request here finds. done lets go of it: call it once the reply is over.
	Aside() (side Model, done func())
}

// Aside is m for a request beside those m is sent. A Model that keeps nothing between two
// requests is that itself.
func Aside(m Model) (side Model, done func()) {
	if a, ok := m.(Asider); ok {
		return a.Aside()
	}
	return m, func() {}
}

// Aside is HTTP, if m has it; else a WebSocket of its own, to the same server.
func (m *WebSocket) Aside() (Model, func()) {
	if m.HTTP != nil {
		return m.HTTP, func() {}
	}
	side := &WebSocket{Client: m.Client}
	return side, func() { _ = side.Close() }
}

// Aside is Model's, and nobody watches it: Sent and Replied are for one request at a time.
func (w *Watched) Aside() (Model, func()) { return Aside(w.Model) }
