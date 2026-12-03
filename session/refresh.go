package session

// Lesson 21: a session's config may change while it runs: the user turned
// a feature off in a settings screen, which wrote it to the config file
// and read it back (package config). Refresh puts the new config in
// force, for the turns that start from then on. The turn running, if any,
// keeps the config it started with to its end: a turn that changed its
// mind halfway, steered input cutting the reply short until the change and
// waiting for it after, would be one that nobody asked for. Codex keeps
// one config per turn the same way (TurnContext); of a feature it does
// refresh, it says "Active turns must retain one capture policy"
// (core/src/session/config_refresh.rs).
//
// Two may refresh at once: two settings changed one right after the other,
// each read from the file and put in force by a goroutine of its own. The
// one that read the file first may put in force last, and what the other
// changed would be lost. So Refresh takes the config the caller read
// before it read the file, and puts the new one in force only if that one
// is still in force: if not, it says Stale, and the caller reads the file
// again. Codex's refresh_config compares the same way (Arc::ptr_eq on the
// config in force), and says Stale too (ConfigRefreshOutcome).

// RefreshOutcome says what Refresh did.
type RefreshOutcome int

const (
	// Published: the new config is in force, for the turns to come.
	Published RefreshOutcome = iota
	// Stale: another config was put in force since the caller read the
	// one it gave: nothing changed. Read it again, and start over.
	Stale
)

func (o RefreshOutcome) String() string {
	if o == Stale {
		return "stale"
	}
	return "published"
}

// Config is the config in force. It is shared: change a copy, never it.
func (s *Session) Config() *Config { return s.cfg.Load() }

// Refresh puts next in force, if expected, a config Config returned, still
// is: the turns that start from now on run with it. The session does not
// look into next: what may change while a session runs is the caller's
// to say (kcodex.Session.Refresh). The settings are not among it: next
// keeps the Settings of expected, and UpdateSettings changes them.
func (s *Session) Refresh(expected *Config, next Config) RefreshOutcome {
	if s.cfg.CompareAndSwap(expected, &next) {
		return Published
	}
	return Stale
}
