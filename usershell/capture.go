package usershell

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/shellenv"
)

// Lesson 54: what the user's startup files set up, and how to say it so
// that a shell can read it back.

// captures are the scripts that have a shell, once it has read its startup
// files, tell what they set up: options, functions, aliases, then every
// exported variable, each part ended by a NUL, which none of them can
// have in it. They ask the shell for the variables, not env(1): macOS
// takes DYLD_LIBRARY_PATH and its like from what a program of the
// system's starts with. Codex's scripts (shell_snapshot_capture.rs) do
// more in shell; here Go does the rest.
//
// The shell is both a login shell and an interactive one, as the one in a
// terminal is. Codex's is a login shell only, and has the script source
// ~/.zshrc or ~/.bashrc. Many of these files begin by asking whether a
// person is there, and return if not: the ~/.bashrc of Debian and Ubuntu
// does, and Codex then gets nothing of what comes after. VS Code asks the
// shell for its environment with -i -l -c too.
//
// zsh does it all with -lic. An interactive bash puts each job a file
// starts with & in a process group of its own, where killing the shell's
// does not reach it: so bash starts with no files, and the script turns
// that off first, then reads what a login shell reads, in its order. Last
// comes ~/.bashrc: ~/.bash_profile sources it as a rule, but need not. So
// it may be read twice, as with Codex's script.
//
// The options come first: a shell that reads a function back must have
// those it was written with. bash's set go before its shopt: set +o posix
// turns expand_aliases off.
var captures = map[Kind]struct {
	flags  []string
	script string
}{
	Zsh: {[]string{"-lic"}, `{
  \builtin printf '%s\0' MARK
  \builtin setopt; \builtin printf '\0'
  \builtin print -r -- "fpath=(" "${(@qq)fpath}" ")"; \builtin functions; \builtin printf '\0'
  \builtin alias -L; \builtin printf '\0'
  () {
    \builtin emulate -L zsh
    \builtin local __kcodex_v
    for __kcodex_v in ${(k)parameters[(R)(scalar|integer|float)*export*]}; do
      \builtin printf '%s=%s\0' "$__kcodex_v" "${(P)__kcodex_v}"
    done
  }
  \builtin printf 'MARK\0'
}`},
	Bash: {[]string{"--noprofile", "--norc", "-ic"}, `set +m
[ -r /etc/profile ] && . /etc/profile
for __kcodex_v in ~/.bash_profile ~/.bash_login ~/.profile; do
  if [ -r "$__kcodex_v" ]; then . "$__kcodex_v"; break; fi
done
[ -r ~/.bashrc ] && . ~/.bashrc
{
  \builtin printf '%s\0' MARK
  \builtin set +o; \builtin shopt -p; \builtin printf '\0'
  \builtin declare -f; \builtin printf '\0'
  \builtin alias -p; \builtin printf '\0'
  while IFS= \builtin read -r __kcodex_v; do
    [ -n "${!__kcodex_v+set}" ] && \builtin printf '%s=%s\0' "$__kcodex_v" "${!__kcodex_v}"
  done <<< "$(\builtin compgen -e)"
  \builtin printf 'MARK\0'
}`},
}

// state is what a shell said it had.
type state struct {
	options, functions, aliases string
	exports                     []string // KEY=value
}

// capture runs sh as a terminal would, in dir, with env, and returns what
// its startup files set up. It has no terminal: a file that asks for a
// password fails, instead of waiting for a person who does not know they
// are asked; and stdin is /dev/null. What the files print is dropped.
//
// Once the shell has said it all, it is killed, with what the files left
// running in its process group: Codex leaves that, and there are reports
// of such processes keeping a core busy for days. An agent that made
// itself a daemon, as ssh-agent does, left the group and stays.
func capture(ctx context.Context, sh Shell, dir string, env []string) (state, error) {
	mark := "kcodex-" + rand.Text() // nothing the files print is taken for it
	how := captures[sh.Kind]
	cmd := exec.CommandContext(ctx, sh.Path, append(slices.Clone(how.flags), strings.ReplaceAll(how.script, "MARK", mark))...)
	cmd.Dir, cmd.Env = dir, env
	ownGroup(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return state{}, err
	}
	if err := cmd.Start(); err != nil {
		return state{}, err
	}
	// Past ctx's end, a process that left the group may hold the pipe.
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	st, err := parse(bufio.NewReader(out), mark)
	stop()
	_ = cmd.Cancel()
	_ = cmd.Wait() // killed: not an error to us
	if ctx.Err() != nil {
		return state{}, context.Cause(ctx)
	}
	return st, err
}

// parse reads what a capture script writes, up to its second mark: all of
// it, then. A shell that ended before, or that one of the files replaced
// with another program (exec fish), did not get there.
func parse(r *bufio.Reader, mark string) (state, error) {
	var parts []string
	for begun := false; ; {
		s, err := r.ReadString(0)
		s = strings.TrimSuffix(s, "\x00")
		switch {
		case err != nil:
			return state{}, errors.New("the shell ended before it had said what its startup files set up")
		case !begun:
			begun = strings.HasSuffix(s, mark)
			continue
		case s != mark:
			parts = append(parts, s)
			continue
		case len(parts) <= 3:
			return state{}, errors.New("the shell has no variables")
		}
		return state{options: parts[0], functions: parts[1], aliases: parts[2], exports: parts[3:]}, nil
	}
}

// script is st in the shell's own language, for a shell of kind k to
// source: the options first, since the functions may be written with
// them; the aliases last, for one defined before a function would be
// expanded in it.
//
// Of the variables, only what the files changed or unset: given is what
// the shell started with, which a command is given too. So a key that
// kcodex has in its environment is not written down, unless a file sets
// it; Codex writes every variable. What policy keeps from the commands, or sets for
// them, is left out, by name. The text of the functions and the aliases
// is written as it is: a key typed out in one of them is in the file.
func (st state) script(k Kind, given []string, policy shellenv.Policy) string {
	var b strings.Builder
	b.WriteString("\\builtin unalias -a\n")
	for line := range strings.Lines(st.options) {
		if line = strings.TrimSpace(line); line == "" || ownOption(line) {
			continue
		}
		if k == Zsh {
			line = "setopt " + line
		}
		b.WriteString("\\builtin " + line + "\n")
	}
	b.WriteString(strings.TrimRight(st.functions, "\n") + "\n")

	changed, unset := st.changes(given, policy)
	for _, name := range unset {
		b.WriteString("\\builtin unset " + name + "\n")
	}
	for _, v := range changed {
		if k == Bash && slices.Contains(bashReadonly, v.Name) {
			b.WriteString("\\builtin export " + v.Name + "\n")
			continue
		}
		fmt.Fprintf(&b, "\\builtin export %s=%s\n", v.Name, quote(v.Value))
	}
	b.WriteString(strings.TrimRight(st.aliases, "\n") + "\n")
	return b.String()
}

// changes are the variables the files set, by name, and the names of those they unset:
// what script writes down of them.
func (st state) changes(given []string, policy shellenv.Policy) (changed []shellenv.Var, unset []string) {
	had := variables(given)
	for _, v := range policy.Explain(st.exports, shellenv.Command{}) {
		if v.Dropped != "" || v.From != shellenv.Inherited || !isName.MatchString(v.Name) || slices.Contains(shellsOwn, v.Name) {
			continue
		}
		if was, ok := had[v.Name]; !ok || was != v.Value {
			changed = append(changed, v)
		}
	}
	slices.SortFunc(changed, func(a, b shellenv.Var) int { return cmp.Compare(a.Name, b.Name) })
	has := variables(st.exports)
	for _, name := range slices.Sorted(maps.Keys(had)) {
		if _, ok := has[name]; !ok && isName.MatchString(name) && !slices.Contains(shellsOwn, name) {
			unset = append(unset, name)
		}
	}
	return changed, unset
}

// shellsOwn are the variables a shell keeps itself: where it is, how deep,
// what it ran last, what started it, its options. To set them for another
// shell is wrong, or refused.
var shellsOwn = []string{"PWD", "OLDPWD", "SHLVL", "_", "PPID", "SHELLOPTS", "BASHOPTS"}

// bashReadonly are variables bash has set and lets nobody set, yet some
// export: export UID, for docker compose to see.
var bashReadonly = []string{"UID", "EUID"}

// isName is what a variable may be called in a script. Bash exports a
// function under a name that is not (BASH_FUNC_f%%).
var isName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// own are the options a snapshot leaves out: what kind of shell this is,
// a person at it or not, which is not for a command's shell to take over
// or cannot be set; and those that make a shell stop at the first error,
// or print what it runs, which a line not written for them would break
// on. The rest comes along, noclobber too: a file then says no to > in a
// command, as it does in the user's terminal.
var own = []string{
	"interactive", "login", "login_shell", "restricted", "restricted_shell", "privileged", "singlecommand", "onecmd",
	"shinstdin", "monitor", "zle", "emacs", "vi", "history", "histexpand", "rcs", "globalrcs", "correct", "correctall",
	"errexit", "errreturn", "nounset", "unset", "xtrace", "verbose", "noexec", "exec",
}

// ownOption says whether line, which sets one option, sets one of own.
// Its last word names it; zsh writes one that is off with "no" before it.
func ownOption(line string) bool {
	name := line[strings.LastIndexByte(line, ' ')+1:]
	return slices.Contains(own, name) || slices.Contains(own, strings.TrimPrefix(name, "no"))
}

// variables is env, KEY=value lines, by name.
func variables(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, line := range env {
		name, value, _ := strings.Cut(line, "=")
		m[name] = value
	}
	return m
}
