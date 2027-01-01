package kcodex

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/session"
)

// Lesson 23: a session's settings change while it runs: the model, the
// effort, the approval policy, the permissions (Lesson 119), the working directory. Config sets what
// each session starts with; UpdateSettings changes them for one session,
// from its next turn on; RunWith changes them as its turn starts.

type (
	// Settings are what may change while a session runs.
	Settings = session.Settings
	// SettingsUpdate changes some settings and leaves the others: a nil
	// field is left as it is. Value makes the pointer for a field.
	SettingsUpdate = session.SettingsUpdate
)

// The approval policies, for Config.Approval and Settings.Approval.
const (
	ApprovalUntrusted = session.ApprovalUntrusted
	ApprovalOnRequest = session.ApprovalOnRequest
	ApprovalNever     = session.ApprovalNever
)

// ErrSettings is in the error of a change of settings that was refused:
// nothing changed.
var ErrSettings = session.ErrSettings

// Value returns a pointer to v: what a field of a SettingsUpdate holds.
func Value[T any](v T) *T { return session.Value(v) }

// allowed is the check of Config.AllowedModels and AllowedApprovals: what is not
// in them is refused. nil allows any.
func allowed(models, approvals []string) func(Settings) error {
	return func(st Settings) error {
		if models != nil && !slices.Contains(models, st.Model) {
			return fmt.Errorf("model %q is not allowed: %s are", st.Model, strings.Join(models, ", "))
		}
		if approvals != nil && !slices.Contains(approvals, st.Approval) { // Lesson 110
			return fmt.Errorf("approval policy %q is not allowed: %s are", st.Approval, strings.Join(approvals, ", "))
		}
		return nil
	}
}

// lookup is the session's Config.Lookup: the catalog's entry for a model
// (find), overrides applied, as far as caps, what the Model's API
// carries, allows (Lesson 31). Each turn looks up the model it asks for,
// and its requests follow that entry (Lesson 24); with Config.Models, in
// the catalog in force then (Lesson 34).
func lookup(find func(string) models.Info, o models.Overrides, caps model.Capabilities) func(string) models.Info {
	return func(name string) models.Info { return caps.Limit(o.Apply(find(name))) }
}

// withoutLite is look for a session with web search, and no Searcher: no
// model is asked through Responses Lite, where the server refuses its own
// tools. All that goes by the entry follows: what the requests look like,
// how big a picture may be. Codex asks a model of that kind through Lite
// all the same: with web.run where the provider has the service (Lesson
// 64, as here with a Searcher), and else with no search, and no word of
// it (Codex issue 40256). Lesson 63.
func withoutLite(look func(string) models.Info) func(string) models.Info {
	return func(name string) models.Info {
		info := look(name)
		info.UseResponsesLite = false
		return info
	}
}

// Model is the catalog's entry for the model in force in the session: the
// one its next turn asks for, Config.ModelOverrides applied. It follows a
// change of settings, where Agent.Model does not. Lesson 24.
func (s *Session) Model() models.Info { return s.s.Model() }

// Settings are the session's settings in force: the ones its next turn
// will take.
func (s *Session) Settings() Settings { return s.s.Settings() }

// UpdateSettings changes the session's settings, for the turns that start
// from then on, and returns all of them, as now in force. A turn running
// keeps the settings it started with. A change kcodex refuses, a model
// that is not in Config.AllowedModels, say, changes nothing: the error is
// ErrSettings, and says why. Codex's update_thread_settings.
func (s *Session) UpdateSettings(ctx context.Context, u SettingsUpdate) (Settings, error) {
	return s.s.UpdateSettings(ctx, u)
}
