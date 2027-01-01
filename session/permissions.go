package session

import (
	"reflect"
	"slices"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/permissions"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 113: the model is told what runs at once and what the user is asked about
// (package permissions). What it reads is made from what approve goes by, each time
// anew: the turn's policy, and consents.

// permissions are how it is for the calls of this turn. A script of a turn before, which
// runs on, goes by the policy of its own; what the user agreed to is the session's, and
// counts for all.
//
// nil: there is nothing to say. Where nobody is asked, that is so for a model that has
// nothing that would not run, and was told nothing else: a program that looks up the
// weather need not hear that no command runs.
func (tc *turnContext) permissions(items []codexapi.Item) worldstate.Section {
	c := &tc.cfg
	who := c.whoAgrees()
	files := tc.files(items)
	if (who == permissions.Never || who == permissions.Nobody) && fragment.Last(items, fragment.Permissions) < 0 && !c.changes() && (!files.Tell || !c.showsFiles()) {
		return nil
	}
	var rules, kept *execpolicy.Policy // they are for commands: Lesson 115
	if c.Offers(c.model())("exec_command") {
		rules = c.Rules
		if c.Remember != nil { // Lesson 116: those since the last request too
			kept = c.Remember.Rules().Clone()
			kept.Rules = slices.DeleteFunc(kept.Rules, func(r *execpolicy.Rule) bool { return !c.keeps().Whole(r) })
		}
	}
	sh, login, _ := c.commands(nil).ForCall("", nil) // a call that names no shell: no error
	return permissions.State{
		Who:    who,
		Files:  files,
		Looks:  len(c.ReadOnly.Names()) > 0,
		Agreed: tc.approvals.sofar(),
		Rules:  rules, Kept: kept,
		Shell: sh.Path, Login: login,
	}.Section()
}

// changes says whether the model has a tool that somebody has to agree to, each time
// (approval.Must).
func (c *Config) changes() bool {
	return slices.ContainsFunc([]string{"exec_command", "apply_patch"}, c.Offers(c.model()))
}

// showsFiles says whether the model has a tool that shows it what is in a folder, or in a file.
func (c *Config) showsFiles() bool {
	return slices.ContainsFunc([]string{"read_file", "list_dir", "view_image"}, c.Offers(c.model()))
}

// files are what may be read and changed in this turn: what its door goes by. Lesson 119.
func (tc *turnContext) files(items []codexapi.Item) (f permissions.Files) {
	p := tc.cfg.Permissions
	told := false
	for body := range fragment.Told(items, fragment.Permissions) {
		told = told || permissions.OfFiles(body)
	}
	matters := access.Profile.Holds
	if tc.cfg.Approvals == ApprovalsOff {
		matters = access.Profile.Shuts // the rest has been agreed to
	}
	f.Tell = told || slices.ContainsFunc(p.Others(), matters)
	if p.Holds() && matters(p.Profile) && !f.Tell { // not what a session has that was given nothing
		f.Tell = p.Profile.Roots != nil || !reflect.DeepEqual(p.Profile.Files, access.Default().Files)
	}
	d, err := tc.cfg.door(tc.sessionID, tc.saving.folder)
	if err != nil || !f.Tell { // with the error, the turn does not run
		return f
	}
	for _, t := range d.Tables() {
		said := permissions.Table{Limit: t.Limit, Partial: t.Partial}
		for _, l := range d.Lines(t) {
			said.Lines = append(said.Lines, permissions.Line(l))
		}
		f.Tables = append(f.Tables, said)
	}
	return f
}

// whoAgrees is approve's order: the policy, then whether anybody is there.
func (c *Config) whoAgrees() permissions.Who {
	switch {
	case !c.TellPermissions:
		return permissions.Untold
	case c.Approvals == ApprovalsOff:
		return permissions.Unasked
	case c.Settings().Approval == ApprovalNever:
		return permissions.Never
	case c.Approvals == ApprovalsNobody:
		return permissions.Nobody
	}
	return permissions.User
}

// sofar is what the user agreed to for the session, oldest first.
func (p *consents) sofar() []approval.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.agreed)
}
