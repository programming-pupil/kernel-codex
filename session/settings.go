package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 23: a client changes the settings of a session while it runs:
// the model, the reasoning effort, the approval policy, the working
// directory. The config files and the command line set them when a
// session starts (Lessons 18 to 21); this is the third way, for this
// session alone, and for the turns it runs from then on. Codex calls them
// thread settings (ThreadSettingsOverrides, protocol/src/protocol.rs).

// The approval policies: when kcodex is to ask the user before a command
// runs. Codex's AskForApproval has these three, and granular, which says
// it for each kind of request. The policy is frozen with each turn, as in
// Codex: one that is changed while a turn runs is for the next, and a call
// that waits to be agreed to waits on. They are for a session that asks at
// all (Config.Approvals). Lesson 110:
const (
	// ApprovalUntrusted asks before every command, unless it is known to
	// change nothing (Lesson 111: Config.ReadOnly).
	//
	// Codex goes by it in projects that are not trusted, and nowhere else:
	// written in its config, it is an error by now (core/src/config/mod.rs).
	// Its users asked for it back (issue 39973). It stays here: somebody who
	// wants to be asked about everything has to be able to say so, with a
	// sandbox too. (With Config.ReadOnly nil it is everything.)
	ApprovalUntrusted = "untrusted"
	// ApprovalOnRequest asks before a command that nothing else keeps from
	// harm. In Codex that is the sandbox, and it asks before a command leaves
	// it: with none, "danger-full-access", it asks about none, and runs them
	// all. kcodex has no sandbox before Lesson 120, and to do the same would
	// be to ask about nothing: until then it asks about each, but for those
	// that only look. The default, here and there.
	ApprovalOnRequest = "on-request"
	// ApprovalNever never asks, and what must be asked for does not run: it is
	// refused, and the model reads why. It does not let everything through;
	// that is ApprovalsOff.
	ApprovalNever = "never"
)

var approvals = []string{ApprovalUntrusted, ApprovalOnRequest, ApprovalNever}

// Settings are what a client may change while a session runs. Each turn
// takes the settings in force as it starts, and keeps them to its end.
// Codex's thread settings hold more (ThreadSettingsSnapshot): the sandbox
// or permission profile, the personality, the collaboration mode; kcodex
// adds them with the lessons that read them. Lesson 24 adds the summary
// and the service tier.
type Settings struct {
	// Model is the model to ask for.
	Model string
	// Effort is the reasoning effort. "": none is sent, and the model
	// uses its own default. Any other value goes to the API as it is:
	// Codex too takes efforts it does not know (ReasoningEffort::Custom),
	// and leaves it to the model. With Config.Lookup, "" is the model's
	// own default, as its catalog entry says (Lesson 24).
	Effort string
	// Summary is the summary of the reasoning to ask for: "auto",
	// "concise", "detailed", "none". "": the model's default. Lesson 24.
	Summary string
	// ServiceTier is the tier to ask for: "priority" ("fast"), "flex",
	// "default" for the standard one. "": none set. Requests send only
	// what the model's catalog entry lists, and flex (Lesson 24).
	ServiceTier string
	// Approval is the approval policy: ApprovalUntrusted,
	// ApprovalOnRequest, ApprovalNever.
	Approval string
	// Permissions is the name of the profile that says what the model may read and write
	// (Config.PermissionsFor). "": the session has none. What is in it is not written down with a session: it is what the
	// config says under that name when the session is gone on with, as if it began then. Lesson 119.
	Permissions string
	// Cwd is where commands run: an absolute path. "": the working
	// directory of the process. A command the user types runs there
	// (Lesson 10).
	Cwd string
}

// SettingsUpdate changes some settings and leaves the others: a nil field
// is left as it is. Value makes the pointer for a field.
//
// A client that sent all the settings, the ones it changes and the ones
// it read earlier, would undo what another client changed in between: the
// effort set in an editor, say, while the user picked a model in the
// terminal. One that sends only what it changes cannot. Codex's updates
// are sparse the same way.
//
// Effort can be left, cleared or set: nil, Value(""), Value("high").
// Codex says the same with Option<Option<_>>: None, Some(None),
// Some(Some(_)). For the other fields, "" is no value to set: an update
// that sets it is refused, but for Cwd, where it means the working
// directory of the process.
type SettingsUpdate struct {
	Model       *string
	Effort      *string
	Summary     *string // Lesson 24, as ServiceTier
	ServiceTier *string
	Approval    *string
	Permissions *string // Lesson 119
	Cwd         *string
}

// Value returns a pointer to v: what a field of a SettingsUpdate holds.
func Value[T any](v T) *T { return &v }

// IsZero reports whether u changes nothing.
func (u SettingsUpdate) IsZero() bool { return u == SettingsUpdate{} }

// String lists the fields u sets, in the order of Settings:
// model=gpt-5.5 effort=. A field it leaves is not listed. ServiceTier is
// "tier".
func (u SettingsUpdate) String() string {
	var b strings.Builder
	for _, f := range []struct {
		key string
		v   *string
	}{{"model", u.Model}, {"effort", u.Effort}, {"summary", u.Summary}, {"tier", u.ServiceTier},
		{"approval", u.Approval}, {"permissions", u.Permissions}, {"cwd", u.Cwd}} {
		if f.v != nil {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(f.key + "=" + *f.v)
		}
	}
	return b.String()
}

// ErrSettings is in the error of a change of settings that was refused:
// nothing changed. The error says why. Codex's words are "invalid thread
// settings override".
var ErrSettings = errors.New("invalid settings")

// Apply returns s with u's changes made, and changes nothing in s. If the
// result is not good (Check), it returns the error, and s as it was: a
// change is made whole or not at all, never one field of it and not the
// next. A Cwd is cleaned: /a/b/../c is /a/c.
func (s Settings) Apply(u SettingsUpdate) (Settings, error) {
	next := s
	if u.Model != nil {
		next.Model = *u.Model
	}
	if u.Effort != nil {
		next.Effort = *u.Effort
	}
	if u.Summary != nil {
		next.Summary = *u.Summary
	}
	if u.ServiceTier != nil {
		next.ServiceTier = *u.ServiceTier
	}
	if u.Approval != nil {
		next.Approval = *u.Approval
	}
	if u.Permissions != nil {
		next.Permissions = *u.Permissions
	}
	if u.Cwd != nil {
		next.Cwd = *u.Cwd
		if next.Cwd != "" {
			next.Cwd = filepath.Clean(next.Cwd)
		}
	}
	if err := next.Check(); err != nil {
		return s, err
	}
	return next, nil
}

// Check says what is wrong with s, if anything, by kcodex's own rules: a
// model, one of the approval policies, a cwd that is absolute, since a
// relative one would mean something else in each place it is used. The
// admin's rules are the session's Config.Check. Codex checks a cwd the same
// way (AbsolutePathBuf); its app-server resolves a relative one against
// its own working directory first.
func (s Settings) Check() error {
	var wrong []string
	if s.Model == "" {
		wrong = append(wrong, "model is empty")
	}
	if s.Summary != "" && !slices.Contains(models.Summaries, s.Summary) {
		wrong = append(wrong, fmt.Sprintf("summary %q is none of %s", s.Summary, strings.Join(models.Summaries, ", ")))
	}
	if !slices.Contains(approvals, s.Approval) {
		wrong = append(wrong, fmt.Sprintf("approval %q is none of %s", s.Approval, strings.Join(approvals, ", ")))
	}
	if s.Cwd != "" && !filepath.IsAbs(s.Cwd) {
		wrong = append(wrong, fmt.Sprintf("cwd %q is not an absolute path", s.Cwd))
	}
	if len(wrong) == 0 {
		return nil
	}
	return errors.New(strings.Join(wrong, "; "))
}

// Settings are the settings in c: Engine.ModelName, the effort and the
// summary of Engine.Reasoning, Engine.ServiceTier, Approval, the name of Permissions, Cwd. An
// Approval of "" is ApprovalOnRequest.
func (c *Config) Settings() Settings {
	st := Settings{Model: c.Engine.ModelName, ServiceTier: c.Engine.ServiceTier, Approval: c.Approval, Permissions: c.Permissions.Called(), Cwd: c.Cwd}
	if c.Engine.Reasoning != nil {
		st.Effort, st.Summary = c.Engine.Reasoning.Effort, c.Engine.Reasoning.Summary
	}
	if st.Approval == "" {
		st.Approval = ApprovalOnRequest
	}
	return st
}

// withSettings returns a copy of c, with st in it. It changes neither c
// nor anything c points to: a turn may hold a copy of c, and that copy
// shares what c points to, Engine.Reasoning among them. Writing the new
// effort into that Reasoning would change the effort of the turn
// running, halfway. So the copy gets a Reasoning of its own: Context is
// kept, Effort and Summary are st's; with neither, none at all.
func (c Config) withSettings(st Settings) Config {
	c.Engine.ModelName = st.Model
	var r *codexapi.Reasoning
	if st.Effort != "" || st.Summary != "" {
		r = &codexapi.Reasoning{Effort: st.Effort, Summary: st.Summary}
		if c.Engine.Reasoning != nil {
			r.Context = c.Engine.Reasoning.Context
		}
	}
	c.Engine.Reasoning = r
	c.Engine.ServiceTier = st.ServiceTier
	c.Approval, c.Cwd = st.Approval, st.Cwd
	if st.Permissions != c.Permissions.Called() { // Lesson 119
		p, err := c.permissionsFor(st.Permissions)
		if err != nil { // check has seen to it: then nothing may be touched, and not what could be before
			p = &door.Permissions{Profile: access.Profile{Name: st.Permissions}}
		}
		c.Permissions = p
	}
	return c
}

// permissionsFor are the permissions called name, if the session may go by them where it works. Lesson 119.
func (c *Config) permissionsFor(name string) (*door.Permissions, error) {
	switch {
	case name == c.Permissions.Called():
		return c.Permissions, nil
	case name == "":
		return nil, errors.New("permissions is empty: a session that has some goes by them, or by others that have a name")
	case c.PermissionsFor == nil:
		return nil, fmt.Errorf("permissions %q: this session has no others", name)
	}
	p, err := c.PermissionsFor(name)
	switch {
	case err != nil:
		return nil, err
	case p == nil:
		return nil, fmt.Errorf("permissions %q: there are none", name)
	}
	if p = p.Clone(); p.Called() != name {
		p.Name = name
	}
	_, err = p.At(c.where())
	return p, err
}

// check is the change u to the settings of c, checked by kcodex's rules
// and the session's (Config.Check): the settings it makes, or why it is
// refused, wrapped in ErrSettings.
func (c *Config) check(u SettingsUpdate) (Settings, error) {
	st, err := c.Settings().Apply(u)
	if err == nil && c.Check != nil {
		err = c.Check(st)
	}
	if err == nil { // Lesson 119
		at := *c
		at.Cwd = st.Cwd
		_, err = at.permissionsFor(st.Permissions)
	}
	if err != nil {
		return Settings{}, fmt.Errorf("%w: %w", ErrSettings, err)
	}
	return st, nil
}

// Settings are the settings in force: the ones the next turn will take.
func (s *Session) Settings() Settings { return s.cfg.Load().Settings() }

// settingsChange is a change of settings on its way to the loop. It waits
// for an answer on reply, as user input does.
type settingsChange struct {
	update SettingsUpdate
	reply  chan settingsAnswer // room for the one answer
}

type settingsAnswer struct {
	settings Settings
	err      error
}

// UpdateSettings makes change u to the settings, for the turns that start
// from then on, and waits for the loop's answer: all the settings in force
// now, or why the change was refused (ErrSettings), nothing changed. A
// turn running keeps the settings it started with.
//
// The change goes through the submission queue, the way user input does,
// and the loop makes it. So it comes after the input submitted before it:
// the turn that input starts takes the settings as they were, even if the
// loop gets to it late. Codex's update_thread_settings submits
// Op::ThreadSettings the same way, "the same submission queue as turn
// starts" (protocol/src/protocol.rs).
func (s *Session) UpdateSettings(ctx context.Context, u SettingsUpdate) (Settings, error) {
	c := &settingsChange{update: u, reply: make(chan settingsAnswer, 1)}
	if err := s.send(ctx, submission{id: s.nextID(), settings: c}); err != nil {
		return Settings{}, err
	}
	a, err := answer(s, c.reply)
	if err != nil {
		return Settings{}, err
	}
	return a.settings, a.err
}

// updateSettings makes change u in the loop, and sends SettingsApplied,
// with the id of the change. Refused, it sends no event: the error goes
// back to the one who asked. Codex does the same when the change has a
// reply channel; with none, it sends an Error event.
func (s *Session) updateSettings(id string, u SettingsUpdate) (Settings, error) {
	st, err := s.cfg.Load().check(u)
	if err != nil {
		return Settings{}, err
	}
	s.apply(id, st)
	return st, nil
}

// apply puts settings st in force, checked already, and sends
// SettingsApplied with id.
func (s *Session) apply(id string, st Settings) {
	s.publish(st)
	s.deliver(Event{ID: id, Msg: SettingsApplied{Settings: st}})
}

// notePermissions says what there is to know of the permissions that turn id goes by, if the one before went by
// others. Not as they are chosen: who does that between two turns listens to none. Lesson 119.
func (s *Session) notePermissions(id string) {
	p := s.cfg.Load().Permissions
	if p.Called() == s.goesBy {
		return
	}
	s.goesBy = p.Called()
	for _, n := range p.Warnings {
		s.deliver(Event{ID: id, Msg: TurnEvent{engine.Warning{Message: n}}})
	}
}

// publish puts in force a copy of the config in force, with settings st.
// The loop is not the only one that puts a config in force: Refresh does
// too, from a goroutine of its own (Lesson 21), and it may do so between
// the Load and the swap. A Store would undo what Refresh put in force; the
// swap fails instead, and st goes into what Refresh put there. Refresh
// changes no settings: it puts in force a copy of the config it read, with
// the settings of that config, so st is still what the loop checked.
func (s *Session) publish(st Settings) {
	for {
		cur := s.cfg.Load()
		next := cur.withSettings(st)
		if s.cfg.CompareAndSwap(cur, &next) {
			return
		}
	}
}
