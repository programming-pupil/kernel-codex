package kcodex

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// Lesson 118: what the model may read and write, as a table (Config.Permissions).
type (
	// Permissions are a Profile, and what its names stand for.
	Permissions = door.Permissions
	// Profile is the table, and Line one line of it. access.ReadProfile reads one as it stands in a config file.
	Profile = access.Profile
	Line    = access.Line
)

// Workspace is the profile that kcodex exec goes by: everything may be read, and written what is in the
// directory it works in and in the folders for what is thrown away.
func Workspace() Profile { return access.Default() }

// checked is p, the session's own, if there is a door for it in dir.
func checked(p *Permissions, dir string) (*Permissions, error) {
	if _, err := p.At(dir); err != nil {
		return nil, fmt.Errorf("kcodex: Config.Permissions: %w", err)
	}
	return p.Clone(), nil
}

// What a line says of where it is about, and the names it may begin with besides a path: Line.At.
const (
	AccessDeny  = access.Deny
	AccessRead  = access.Read
	AccessWrite = access.Write

	AtRoot      = access.Root      // everything there is
	AtWorkspace = access.Workspace // the directory the session works in
)

// ReadProfile is the profile called name in table, as it stands below [permissions.<name>] in a config file. notes
// say which lines are left out, for they are written for a later kcodex; a line that is wrong, or that denies and is
// not understood, is an error.
func ReadProfile(name string, table map[string]any) (p Profile, notes []string, err error) {
	return access.ReadProfile(name, table)
}
