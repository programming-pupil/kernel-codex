package patch

import (
	"errors"
	"regexp"
	"strings"
)

// Lesson 57: a patch in a command line. Models write
//
//	apply_patch <<'EOF'
//	*** Begin Patch
//	…
//	EOF
//
// in the shell even when they have the tool. Run there, by a process of its
// own, it changes the files and tells nobody: exec_command takes such a
// line and applies the patch itself.

// shellPatch is the one line before the patch, in the two ways Codex takes
// (extract_apply_patch_from_bash in apply-patch/src/invocation.rs), but
// stricter: a line may be taken only if any shell would do the same with
// it. The names are in groups: where cd goes, bare or in quotes; and what
// ends the patch, bare or in quotes.
//
// Not taken, so the shell runs them as they are: <<-, which takes tabs off
// the lines; a cd to ~, $DIR or a*, which the shell works out; anything
// before, after, or on the same line. Codex takes a few of these and gets
// another directory than the shell: cd "$TMP/x" becomes cd /x.
var shellPatch = regexp.MustCompile(`^\s*` +
	`(?:cd[ \t]+(?:(?P<cd>[\pL\pN_./][\pL\pN_./+:@%,-]*)|'(?P<cd1>[^'\n]+)'|"(?P<cd2>[^"\n$` + "`" + `\\!]+)")[ \t]*&&[ \t]*)?` +
	`(?:apply_patch|applypatch)[ \t]*<<[ \t]*(?:(?P<end>\w+)|'(?P<end1>\w+)'|"(?P<end2>\w+)")[ \t]*\n`)

// FromShell takes the patch out of a command line that does nothing but
// apply one. dir is where it does cd to first, "" if nowhere. ok is false
// for any other command, and for one FromShell is not sure of: that one is
// for the shell.
func FromShell(line string) (text, dir string, ok bool) {
	m := shellPatch.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	group := func(names ...string) string {
		for _, n := range names {
			if s := m[shellPatch.SubexpIndex(n)]; s != "" {
				return s
			}
		}
		return ""
	}
	dir, end := group("cd", "cd1", "cd2"), group("end", "end1", "end2")
	if strings.HasPrefix(dir, "-") || strings.HasPrefix(dir, "+") {
		return "", "", false // cd -, cd -P, zsh's cd +1: in quotes or not
	}
	// The patch goes to the first line that is end, and nothing else; there
	// must be one, and nothing after it.
	text, after, found := strings.Cut("\n"+line[len(m[0]):]+"\n", "\n"+end+"\n")
	if !found || strings.TrimSpace(after) != "" {
		return "", "", false
	}
	text = strings.TrimPrefix(text+"\n", "\n")
	// <<EOF, not <<'EOF': the shell puts in $HOME, runs what is in
	// backquotes, and takes backslashes off. Codex takes the text as it is.
	if group("end") != "" && strings.ContainsAny(text, "$`\\") {
		return "", "", false
	}
	return text, dir, true
}

// ErrBare is what a call gets whose command is a patch, with no apply_patch
// before it.
var ErrBare = errors.New("this is a patch, not a command: nothing was run. Call apply_patch with it, or, in the shell, put apply_patch <<'EOF' above it and EOF below")

// Bare says whether a command line is itself a patch. A shell must not get
// it: it takes each line for a command, and a line with a > in it for one
// that writes a file. Codex refuses one too, if it is a good patch
// (ImplicitInvocation).
func Bare(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), beginPatch)
}
