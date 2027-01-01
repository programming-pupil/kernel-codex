package door

import (
	"path/filepath"
	"slices"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/internal/projectroot"
)

// Permissions are a profile, for a session that may move from one folder to another: At is the door while it
// is in one.
type Permissions struct {
	Profile access.Profile
	// RootMarkers are the names that mark a project's root, as in the config. nil: .git.
	RootMarkers []string
	// Home is what ~ stands for; "": nobody said, and a line about it is an error. Tmp is what :tmpdir stands
	// for; "": nothing. Who runs kcodex says so: a library does not look at the environment.
	Home, Tmp string
}

// Clone is p for who keeps it: nobody else changes that one.
func (p *Permissions) Clone() *Permissions {
	if p == nil {
		return nil
	}
	c := *p
	c.Profile.Files, c.RootMarkers = slices.Clone(p.Profile.Files), slices.Clone(p.RootMarkers)
	return &c
}

// At is the door of a session that works in dir; nil if p is, or holds nothing back. also are the
// folders with what kcodex has saved there for the model.
func (p *Permissions) At(dir string, also ...string) (*Door, error) {
	if p == nil || !p.Profile.Holds() {
		return nil, nil
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return New(p.Profile, p.Setting(dir, also...))
}

// Setting is what the names stand for while the session works in dir.
func (p *Permissions) Setting(dir string, also ...string) Setting {
	markers := p.RootMarkers
	if markers == nil {
		markers = []string{".git"}
	}
	at := Setting{Roots: []string{dir}, Home: p.Home, Tmp: p.Tmp, Also: also}
	at.Project, _ = projectroot.Find(dir, markers)
	return at
}
