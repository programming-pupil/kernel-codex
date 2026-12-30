package session

import "github.com/programming-pupil/kernel-codex/quota"

// Lesson 90: the limits of the account. A session does not count them, nor
// keep them: they are the account's, and other sessions, other programs, use
// them up too. It only hands on what the user should hear of.

// LimitLow says that a limit of the account is nearly used up. Event.ID is
// "": it is no turn's doing alone, and may come with none running, after a
// warmup, say. Read long after it came, it is no news any more: Say says
// nothing then. Codex sends its clients the numbers with every TokenCount, and
// leaves it to each to tell a new one from an old one.
type LimitLow struct{ quota.Notice }

func (LimitLow) isMsg() {}
