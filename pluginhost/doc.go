// Package pluginhost runs the programs a user has said may write a line into
// kcodex's screen: which branch this is, what the session has cost so far.
// Lesson 75.
//
// Such a program is somebody else's, in whatever language, and stays: it is
// started once, and asked again whenever there is something new to say
// something of. So it may hang, crash, talk nonsense, never stop talking,
// take all the memory there is, start others and leave them behind; and none
// of that may hold up the agent, or outlive it. That is what this package is
// for. What it is not for: a program started here is the user, as far as the
// system can tell, and reads and writes what the user can. A process keeps a
// program's trouble to itself; to keep a program from the user's files takes
// a sandbox. So does keeping hold of a program that wants to get away: what a
// plugin starts ends with it, unless it leaves for a session of its own
// (setsid), as a daemon does.
//
// Codex has a process for plugins that draw (plugin-host, code-mode-runtime's
// ui/), and nothing starts it yet. It holds JavaScript, up to 32 plugins to a
// process, that can reach nothing but the messages it is sent.
package pluginhost
