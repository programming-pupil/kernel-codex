package tools

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Lesson 116: which commands run without a question is in files, and the model can change files.
// One that says so is not like any other: whoever lets it be changed says yes to what nobody will
// ask them about again. So these are named in the question, and each change is asked about.
// Codex's sandbox has them read-only (.codex: protocol/src/permissions.rs); kcodex has none yet.

// ownDir is the folder kcodex goes by in a project, and in the user's home.
const ownDir = ".kcodex"

// own are those of paths that kcodex goes by.
func (t Turn) own(paths []string) (own []string) {
	for _, p := range paths {
		_, home := below(t.Home, p)
		if hasDir(t.fromCwd(p), ownDir) || home && t.Home != "" {
			own = append(own, p)
		}
	}
	return own
}

// ownIn are the words of command that name such a file, or folder, and dir, where it runs, if that
// is one. It looks at how they are written, not at what becomes of them: a program may write there
// and have none of it in its words.
func (t Turn) ownIn(command, dir string) []string {
	for _, c := range shellsplit.Split(command).Commands { // .kco''dex
		command += " " + strings.Join(c.Args, " ")
	}
	words := strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(" \t\r\n'\"`<>|;&(){}=,:", r) })
	own := t.own(append(words, dir))
	slices.Sort(own)
	return slices.Compact(own)
}
