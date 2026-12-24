package usershell

// Commands say how the commands of a turn start. The zero Commands start
// them with /bin/sh -c, as before Lesson 54: a program that serves others
// wants no startup file of the account it runs under.
type Commands struct {
	// User is the user's shell. A command runs in it, as a login shell.
	User Shell
	// NoLogin runs the model's commands in shells that are not login
	// shells, and refuses a call that asks for one: allow_login_shell =
	// false. The commands the user types run in a login shell all the
	// same, as in Codex: it is their shell.
	NoLogin bool
	// Snapshots are the session's; nil: none.
	Snapshots *Snapshots
}

// noLogin is an error in Codex's own words, which end in a full stop.
type noLogin string

func (e noLogin) Error() string { return string(e) }

// ErrNoLogin is what a call that asks for a login shell gets when there
// are to be none: Codex's words (get_command, core/src/tools/handlers/
// unified_exec.rs).
const ErrNoLogin = noLogin("login shell is disabled by config; omit `login` or set it to false.")

// ForCall is the shell a call of the model's gets, and whether as a login
// shell: name and login are its arguments, "" and nil if it left them
// out.
func (c Commands) ForCall(name string, login *bool) (Shell, bool, error) {
	sh := c.User
	if name != "" {
		sh = sh.Named(name)
	}
	switch {
	case login == nil:
		return sh, c.User.Known() && !c.NoLogin, nil
	case *login && c.NoLogin:
		return Shell{}, false, ErrNoLogin
	}
	return sh, *login, nil
}

// ForUser is the command that runs line, which the user typed, in dir.
func (c Commands) ForUser(line, dir string) []string {
	if n := c.Snapshots.Ready(dir); n != nil {
		return n.Args(c.User, line, nil)
	}
	return c.User.Args(line, c.User.Known())
}
