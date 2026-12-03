package kcodex

import (
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 21: the user turns a feature off in a program's settings, and the
// program writes it to the config file (config.Stack.Write). The sessions
// running go on with what they started with, unless the program tells
// them: nothing watches the file. Codex does the same: its app-server,
// once it has written the user's config, has each thread read it again
// (reload_user_config, app-server/src/request_processors/
// config_processor.rs); no one else does.
//
// What a session takes again is only what may change while it runs: here,
// the feature flags. The model, the effort, the tools, the instructions
// stay what the session started with. Codex takes again what it can
// change in a running thread too, and no more: its MCP servers, plugins,
// skills, hooks; its model and effort stay (resolve_runtime_refresh,
// core/src/config/runtime_refresh.rs). kcodex has none of those yet: its
// two features stand in for them.

// RefreshAttempts is how many times Refresh reads the config and tries to
// put it in force, while others put theirs in force in between. Codex's
// reload_user_config tries 4 times too.
const RefreshAttempts = 4

// ErrConfigChanging is Refresh's error when, every time it tried, another
// config was put in force first.
var ErrConfigChanging = errors.New("kcodex: the config kept changing: refreshed nothing")

// Refresh puts the feature flags load reads in force, for the turns that
// start from now on. The turn running, if any, keeps the ones it started
// with. load reads them where they are, the [features] table of a config
// file, say. If it fails, or reads a key that is no feature's, the flags
// stay as they were, and Refresh says why: a file half written, or with
// a typo, does not turn anything off. Codex keeps the config in force the
// same way when the file is broken (reload_user_config_layer).
//
// If another Refresh put flags in force while load was reading, Refresh
// reads them again: what the other one read may be newer than what load
// read. After RefreshAttempts, it gives up: ErrConfigChanging.
//
// A session the Agent starts later starts with Config.Features, not with
// what a Refresh read: a program that has changed the file makes a new
// Agent for new sessions, as Codex reads the file for each new thread.
func (s *Session) Refresh(load func() (map[string]bool, error)) error {
	for range RefreshAttempts {
		cur := s.s.Config() // first: what load reads must be at least as new
		table, err := load()
		if err != nil {
			return fmt.Errorf("kcodex: the features stay as they were: %w", err)
		}
		for key := range table {
			if _, ok := features.All.Lookup(key); !ok {
				return fmt.Errorf("kcodex: the features stay as they were: no feature is called %q", key)
			}
		}
		next := *cur
		s.a.setFeatures(&next, features.All.Resolve(table))
		if s.s.Refresh(cur, next) == session.Published {
			return nil
		}
	}
	return ErrConfigChanging
}
