package door

import (
	"cmp"
	"path/filepath"
	"slices"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/internal/projectroot"
)

// Permissions are a profile, for a session that may move from one folder to another: At is the door while it
// is in one.
type Permissions struct {
	Profile access.Profile
	// Limits are the tables of who else has a say: a project's, the admin's. What one of them does not let is
	// not let, whatever Profile says, and none of them gives anything. Lesson 119.
	Limits []access.Profile
	// Name is what the profile was asked for by, if that is another: an admin may not allow it, and have
	// theirs hold in its place. "": Profile.Name. Lesson 119.
	Name string
	// Warnings are what whoever chose them is to know: of a project's lines, which do nothing for these, say. A
	// session says so, a Warning each, as the first turn begins that goes by them. Lesson 119.
	Warnings []string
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
	c.Profile, c.RootMarkers, c.Limits = clone(p.Profile), slices.Clone(p.RootMarkers), slices.Clone(p.Limits)
	c.Warnings = slices.Clone(p.Warnings)
	for i, l := range c.Limits {
		c.Limits[i] = clone(l)
	}
	return &c
}

func clone(p access.Profile) access.Profile {
	p.Files, p.Roots = slices.Clone(p.Files), slices.Clone(p.Roots)
	return p
}

// Called is the name the profile was asked for by; "" if p is nil, or it has none.
func (p *Permissions) Called() string {
	if p == nil {
		return ""
	}
	return cmp.Or(p.Name, p.Profile.Name)
}

// InForce is the name of the profile that holds: if an admin's has taken the place of the one that was asked for,
// it is theirs. "" if p is nil, or it has none.
func (p *Permissions) InForce() string {
	if p == nil {
		return ""
	}
	return p.Profile.Name
}

// Others are the tables of who else has a say: Limits.
func (p *Permissions) Others() []access.Profile {
	if p == nil {
		return nil
	}
	return p.Limits
}

// Holds says whether there is anything to keep to.
func (p *Permissions) Holds() bool {
	return p != nil && (p.Profile.Holds() || slices.ContainsFunc(p.Limits, access.Profile.Holds))
}

// At is the door of a session that works in dir; nil if p is, or holds nothing back. also are the
// folders with what kcodex has saved there for the model.
func (p *Permissions) At(dir string, also ...string) (*Door, error) {
	if !p.Holds() {
		return nil, nil
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return New(p.Profile, p.Setting(dir, also...), p.Limits...)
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
