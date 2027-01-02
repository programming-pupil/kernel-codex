// Package shellenv works out the environment a command kcodex runs gets:
// which of the program's own variables it sees, and what kcodex adds.
// Lesson 53.
//
// A command gets the environment of the program that starts it, unless
// told otherwise. kcodex's has what the user's shell exported, keys
// included: a command that prints it puts them in the history, in the
// session's file, and in the next request. Policy is the user's say in it:
// [shell_environment_policy] in config.toml. Codex's is
// ShellEnvironmentPolicy, and populate_env (protocol/src/
// shell_environment.rs) applies it, in the same steps.
//
// Only names are looked at, never values. And it keeps a variable from a
// command, not from a command that goes and looks for it: what runs as the
// user reads the user's files, and can ask the system what kcodex itself
// was started with. That is for a sandbox to stop.
package shellenv

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Inherit is what a command's environment starts from.
type Inherit string

const (
	// All is every variable of the program's: the default, as "" is.
	All Inherit = "all"
	// Core is the few a program can hardly do without (core).
	Core Inherit = "core"
	// None is nothing at all.
	None Inherit = "none"
)

// Policy says which variables a command sees. The zero Policy hides none:
// Codex's default too, since December 2025. Before, it dropped the names
// with KEY, SECRET and TOKEN in them; and at first it started from Core,
// which its authors found "too clever".
//
// A pattern matches a whole name, upper or lower case alike: * stands for
// any run of characters, ? for one (Match).
type Policy struct {
	// Inherit is what it starts from; "" is All.
	Inherit Inherit
	// DefaultExcludes drops the names in defaultExcludes. Codex's setting
	// is the other way round: ignore_default_excludes, true by default.
	DefaultExcludes bool
	// Exclude drops the names that match one of the patterns.
	Exclude []string
	// Set sets variables, in place of those inherited. It comes after the
	// excludes, so it can bring back a name they dropped.
	Set map[string]string
	// IncludeOnly, if not empty, keeps only the names that match one of
	// the patterns. It comes last: what Set set goes too if none matches,
	// and what an exclude dropped does not come back.
	IncludeOnly []string
}

// Check reports what is wrong with p, if anything.
func (p Policy) Check() error {
	switch p.Inherit {
	case "", All, Core, None:
		return nil
	}
	return fmt.Errorf("inherit is %q: want %q, %q or %q", p.Inherit, All, Core, None)
}

// core is what Core keeps, upper or lower case alike: where the programs
// are, who the user is, where the home and the temporary files are, which
// language to speak. Codex's UNIX_CORE_ENV_VARS; it has a longer list for
// Windows, where kcodex runs no commands.
var core = []string{"PATH", "SHELL", "TMPDIR", "TEMP", "TMP", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "LOGNAME", "USER"}

// defaultExcludes are what DefaultExcludes drops. A guess by the name: it
// misses DATABASE_URL and PGPASSWORD, and hits TOKENIZERS_PARALLELISM and
// git's GIT_CONFIG_KEY_0.
var defaultExcludes = []string{"*KEY*", "*SECRET*", "*TOKEN*"}

// never are the names no command gets, whatever the policy says, Set
// included: what a program is started with to prove who it is, which is no
// business of what it runs. These are the ones of OpenAI's workload
// identity in Codex's NON_INHERITABLE_ENV_VARS; its other three are the
// tokens of helpers kcodex does not have yet.
var never = []string{
	"OPENAI_FEDERATION_RULE_ID",
	"OPENAI_IDENTITY_TOKEN_FILE",
	"OPENAI_IDENTITY_TOKEN_SOURCE",
	"OPENAI_SPIFFE_AUDIENCE",
	"OPENAI_SPIFFE_ID",
	"OPENAI_WORKLOAD_IDENTITY_CONTEXT",
}

// The variables that tell a command who runs it: labels, to name a file
// or a log line by, or to go on with the session later. A command can set
// them to anything for what it starts: they prove nothing.
const (
	// ThreadID is the session's id. Codex's CODEX_THREAD_ID. (It has a
	// CODEX_SESSION_ID too, which the threads of one session share;
	// kcodex's sessions have one thread.)
	ThreadID = "KCODEX_THREAD_ID"
	// ToolCallID is the id of the call that runs the command. Codex's
	// CODEX_TOOL_CALL_ID.
	ToolCallID = "KCODEX_TOOL_CALL_ID"
	// PermissionProfile is the name of the profile of permissions that holds as the command starts. Codex's
	// CODEX_PERMISSION_PROFILE. A script may go by it to say why it did not get on; that it may do something it
	// does not say. Lesson 119.
	PermissionProfile = "KCODEX_PERMISSION_PROFILE"
	// Sandbox is which sandbox the command runs in, Codex's CODEX_SANDBOX, and NoNetwork is 1 if that has no
	// network, Codex's CODEX_SANDBOX_NETWORK_DISABLED: a test that wants to listen on a port skips itself, and
	// apitest's server has it do so. A script may go by them as by PermissionProfile, no further. Lesson 120.
	Sandbox   = "KCODEX_SANDBOX"
	NoNetwork = "KCODEX_SANDBOX_NETWORK_DISABLED"
)

// Command is the command an environment is for.
type Command struct {
	// ThreadID and ToolCallID go into the variables of the same name. One
	// that is "" is not set, not even to what the program inherited: a
	// kcodex that runs in a command of another has its outer one's. So does
	// PermissionProfile (Lesson 119).
	ThreadID, ToolCallID, PermissionProfile string
	// Sandbox and NoNetwork go into theirs. Those the program inherited stay if this command has none: what runs
	// in a sandbox starts nothing outside of it. Lesson 120.
	Sandbox   string
	NoNetwork bool
	// Defaults are what kcodex sets for the command: over what it
	// inherits, but not over what the policy's Set says.
	Defaults [][2]string
}

// Env is where the commands of a session get their environment from.
type Env struct {
	Policy Policy
	// Base is what the policy has to choose from, as KEY=value lines. nil:
	// the environment of the program kcodex runs in, as exec.Cmd gives it
	// to a command when told nothing; kcodex reads none of it itself.
	Base []string
	// PathFirst, if not "", is a directory to put in front of the PATH a
	// command gets, if it gets one: where the commands are that kcodex
	// brings, apply_patch. It comes after the policy, which is about the
	// program's variables. Lesson 55.
	PathFirst string
}

// Set gives cmd, which has its Dir and is not started yet, the environment
// of c.
func (e Env) Set(cmd *exec.Cmd, c Command) {
	cmd.Env = e.WithPathFirst(build(e.Explain(cmd, c)))
}

// WithPathFirst puts PathFirst in front of the PATH in env, KEY=value
// lines, unless it is in there already: in a shell's snapshot, say, behind
// what a startup file put in front. Lesson 55.
func (e Env) WithPathFirst(env []string) []string {
	const sep = string(os.PathListSeparator)
	for i, line := range env {
		if path, ok := strings.CutPrefix(line, "PATH="); ok && e.PathFirst != "" &&
			!slices.Contains(filepath.SplitList(path), e.PathFirst) {
			env[i] = "PATH=" + strings.TrimSuffix(e.PathFirst+sep+path, sep)
		}
	}
	return env
}

// Explain says what Set would give cmd: Policy.Explain, on what cmd
// inherits.
func (e Env) Explain(cmd *exec.Cmd, c Command) []Var {
	cmd.Env = e.Base
	return e.Policy.Explain(cmd.Environ(), c) // Environ: no name twice, and PWD, if Base is nil
}

// Clone is a copy of e that later changes to e's lists do not reach.
func (e Env) Clone() Env {
	p := &e.Policy
	p.Exclude, p.IncludeOnly, p.Set = slices.Clone(p.Exclude), slices.Clone(p.IncludeOnly), maps.Clone(p.Set)
	e.Base = slices.Clone(e.Base)
	return e
}

// Source is where a variable comes from.
type Source int

const (
	Inherited Source = iota // the program's own environment
	FromSet                 // the policy's Set
	Default                 // Command.Defaults
	Label                   // ThreadID, ToolCallID, PermissionProfile, Sandbox, NoNetwork
)

func (s Source) String() string {
	switch s {
	case FromSet:
		return "set by the policy"
	case Default:
		return "set by kcodex"
	case Label:
		return "who runs it"
	default:
		return "inherited"
	}
}

// Var is a variable that came up, and what became of it.
type Var struct {
	Name, Value string
	From        Source
	// Dropped says why the command does not get it; "" if it does.
	Dropped string
}

// Explain works out the environment of c and returns every variable that
// came up, those the command does not get included. base is what it
// inherits from, as KEY=value lines, no name twice.
func (p Policy) Explain(base []string, c Command) []Var {
	vars := make([]Var, 0, len(base)+len(p.Set)+len(c.Defaults)+2)
	at := make(map[string]int, cap(vars))
	put := func(name, value string, from Source) {
		v := Var{Name: name, Value: value, From: from}
		if i, ok := at[name]; ok {
			vars[i] = v
			return
		}
		at[name] = len(vars)
		vars = append(vars, v)
	}
	// drop drops the variables still in for which why gives a reason.
	drop := func(why func(name string) string) {
		for i := range vars {
			if v := &vars[i]; v.Dropped == "" {
				v.Dropped = why(v.Name)
			}
		}
	}

	for _, line := range base {
		name, value, _ := strings.Cut(line, "=")
		put(name, value, Inherited)
	}
	switch p.Inherit {
	case None:
		drop(func(string) string { return `inherit = "none"` })
	case Core:
		drop(func(name string) string {
			if matchAny(core, name) != "" {
				return ""
			}
			return `not in inherit = "core"`
		})
	}
	if p.DefaultExcludes {
		drop(excluded(defaultExcludes, "default excludes: "))
	}
	drop(excluded(p.Exclude, "exclude: "))
	for _, name := range slices.Sorted(maps.Keys(p.Set)) {
		put(name, p.Set[name], FromSet)
	}
	if len(p.IncludeOnly) > 0 {
		drop(func(name string) string {
			if matchAny(p.IncludeOnly, name) != "" {
				return ""
			}
			return "no include matches"
		})
	}

	for _, d := range c.Defaults {
		if i, ok := at[d[0]]; ok && vars[i].From == FromSet && vars[i].Dropped == "" {
			continue // the user said what it is to be
		}
		put(d[0], d[1], Default)
	}
	for _, l := range [][2]string{{ThreadID, c.ThreadID}, {ToolCallID, c.ToolCallID}, {PermissionProfile, c.PermissionProfile}} {
		if l[1] != "" {
			put(l[0], l[1], Label)
			continue
		}
		drop(func(name string) string {
			if name == l[0] {
				return "not this command's"
			}
			return ""
		})
	}
	if c.Sandbox != "" {
		put(Sandbox, c.Sandbox, Label)
	}
	if c.NoNetwork {
		put(NoNetwork, "1", Label)
	}
	drop(func(name string) string {
		if matchAny(never, name) != "" {
			return "never given to a command"
		}
		return ""
	})
	return vars
}

// Build is the environment of c, as KEY=value lines: what Explain says it
// gets. It is never nil: to exec.Cmd a nil Env is not an empty one, but
// the program's whole own.
func (p Policy) Build(base []string, c Command) []string { return build(p.Explain(base, c)) }

// build is what of vars the command gets.
func build(vars []Var) []string {
	env := []string{}
	for _, v := range vars {
		if v.Dropped == "" {
			env = append(env, v.Name+"="+v.Value)
		}
	}
	return env
}

// excluded gives, for a name that matches one of patterns, the reason it
// is dropped: which one.
func excluded(patterns []string, reason string) func(name string) string {
	return func(name string) string {
		if p := matchAny(patterns, name); p != "" {
			return reason + p
		}
		return ""
	}
}

// matchAny returns the first of patterns that matches name; "" if none
// does.
func matchAny(patterns []string, name string) string {
	for _, p := range patterns {
		if Match(p, name) {
			return p
		}
	}
	return ""
}

// Match reports whether pattern matches the whole of name, upper or lower
// case alike: * stands for any run of characters, none too, and ? for
// exactly one. Nothing else is special: these are not regular
// expressions, whatever the comments on Codex's older keys say, nor a
// path's globs, where * stops at a slash. Codex uses the wildmatch crate.
func Match(pattern, name string) bool {
	p, n := []rune(strings.ToLower(pattern)), []rune(strings.ToLower(name))
	pi, ni := 0, 0
	star, from := -1, 0 // the last * passed, and where in name its run ends for now
	for ni < len(n) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, from = pi, ni
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == n[ni]):
			pi++
			ni++
		case star >= 0: // no match this way: the * takes one more
			from++
			pi, ni = star+1, from
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}
