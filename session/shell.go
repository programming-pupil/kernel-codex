package session

import "github.com/programming-pupil/kernel-codex/usershell"

// Lesson 54: the commands of a session run in the user's shell.

// commands is how the commands of a turn with config c start.
func (c *Config) commands() usershell.Commands {
	return usershell.Commands{User: c.Shell, NoLogin: c.NoLoginShell}
}
