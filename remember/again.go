package remember

import (
	"path"
	"slices"
	"strings"
	"time"
)

// Lesson 117: what was kept is gone through once in a while (package rulereview). This is what the table and
// the file have to say of a rule then, besides the rule.

// File is the file of the project's that args, a command, runs as a program: the script of sh
// tools/check.sh, or ./gradlew. "": none, or none that t knows of. What make or npm run find in
// some file under a name is not looked for.
func (t *Table) File(args []string) string {
	if t == nil || len(args) == 0 {
		return ""
	}
	for _, r := range t.rows {
		if base, _, _ := r.reaches(args); base > 0 {
			if r.words[len(r.words)-1] == aFile { // it is the last of the words, if it is there
				return args[base-1]
			}
			break
		}
	}
	if strings.Contains(args[0], "/") {
		return args[0]
	}
	return ""
}

// Knows says whether t has a line for some command of program: then what there is no line for,
// somebody looked at, as at npm publish, or it is one of many.
func (t *Table) Knows(program string) bool {
	return t != nil && slices.ContainsFunc(t.rows, func(r *row) bool { return r.words[0] != aFile && r.words[0] == path.Base(program) })
}

// Unlisted is what why, of Cut, says there is no line for: npm publish. false: it says something
// else.
func Unlisted(why string) (what string, ok bool) { return strings.CutSuffix(why, notHere) }

// Since is the day on which the user said yes to k, as it says above it. false: it does not.
func (k Kept) Since() (time.Time, bool) {
	rest, ok := strings.CutPrefix("# "+k.Note, noted)
	if !ok || len(rest) < len(time.DateOnly) {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(time.DateOnly, rest[:len(time.DateOnly)], time.Local)
	return t, err == nil
}
