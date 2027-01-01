// Package rulereview goes through the rules that let commands run, with what became of the
// commands so far (Lesson 117): which of them nobody needs, which let more run than they are
// used for, and what is missing, for the user says yes to it again and again.
//
// Of a rule by itself nobody can say whether it should stay: make test looks as good in a
// project where it ran yesterday as in one where there is no Makefile any more. So whatever is
// said here of a rule is said with what it let run, when, and what would be otherwise without
// it. That is all in the sessions' files: nothing else is written down for it, which would be one more thing
// to lock, to keep keys out of, and to be wrong.
//
//   - Read has what was decided, each time once (past.go).
//   - Review.Sheet says what to take out, what to put in, and why (take.go, add.go).
//   - Review.Again counts what a change would do to the questions of those sessions.
//
// It changes nothing, and it asks nobody: kcodex execpolicy review does.
package rulereview

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Past is what was decided about commands, as far as the files of the sessions still say it. What is not
// in it nobody can know: a session that was deleted, one of another computer. So "not seen" is
// all that can be said of a rule, and never "not used".
type Past struct {
	Sessions []Session
	// Lines are the commands, in the order they came up, each once.
	Lines []Line
	// Seen are commands that came up, too, and that no rule and nobody had a say in, as far as the files say: nobody was
	// asked then, or they only look. One may be there more than once.
	Seen []Seen
	// Unread are the files that could not be read, and Skipped is how many lines, in the others.
	Unread  []string
	Skipped int
}

// Session is one that there is a file of.
type Session struct {
	ID       string
	Homes    []string // where it worked
	From, To time.Time
	// Silent: commands ran in it, and it says of none who let it. It is from before there were
	// questions, or nobody was asked anything: -yolo.
	Silent bool
}

// Seen is a command of which all there is to know is that it came up; or, if it is a Script, one that called for we do
// not know what: what is in it may have come up, and in any folder.
type Seen struct {
	Text, Dir, Home string
	At              time.Time
	Script          bool
}

// Line is a command, and what was decided about it.
type Line struct {
	rollout.Approval
	Session string
	At      time.Time
}

// Yes: the user said so when they were asked, for once or for more.
func (l Line) Yes() bool { return l.By == approval.ByUser && l.Decision.Allows() }

// No: they said no.
func (l Line) No() bool {
	return l.By == approval.ByUser && (l.Decision == approval.Denied || l.Decision == approval.Abort)
}

// Ruled: nobody was asked, for a rule let it run.
func (l Line) Ruled() bool { return l.By == approval.ByRule && l.Decision.Allows() }

// Asked: the question came up, whatever was said to it.
func (l Line) Asked() bool {
	return l.By == approval.ByUser || l.By == approval.ByTimeout || l.By == approval.ByStop || l.By == ""
}

// Read reads the files of all sessions below dir, the sessions folder, and of those archived.
//
// The same yes may be in several files. A fork that copied the history has it, with the time of
// the copy; a session that was rolled back has it in its old file and in the new one. They have
// the turn and the call in common, and are of one family, which begins with the session the first fork
// was made of: so many times as the file says it that has it most often, it was said.
func Read(dir string) (*Past, error) {
	files, err := rollout.AllFiles(dir)
	if err != nil {
		return nil, err
	}
	var all []*rollout.Past
	p := &Past{}
	from := map[string]string{} // of a session, the one it was forked from
	for _, f := range files {
		one, err := rollout.ReadPast(f)
		if err != nil {
			p.Unread = append(p.Unread, f)
			continue
		}
		all = append(all, one)
		from[one.Meta.ID] = one.Meta.ForkedFromID
		p.Skipped += one.Skipped
	}
	p.add(all, from)
	return p, nil
}

// key is what the same decision has in common in all the files it is in.
type key struct{ family, turn, call, text string }

func (p *Past) add(all []*rollout.Past, from map[string]string) {
	family := func(id string) string {
		for n := 0; from[id] != "" && n < len(from); n++ { // what it was forked from may be gone: then the family begins there
			id = from[id]
		}
		return id
	}
	sessions, spoke, unsaid := map[string]int{}, map[string]bool{}, map[string]bool{}
	lines := map[key][]Line{}
	var order []key
	for _, f := range all {
		id := f.Meta.ID
		i, ok := sessions[id]
		if !ok {
			i = len(p.Sessions)
			sessions[id] = i
			p.Sessions = append(p.Sessions, Session{ID: id, Homes: []string{f.Meta.Cwd}, From: f.From, To: f.To})
		}
		s := &p.Sessions[i]
		s.From, s.To = earlier(s.From, f.From), later(s.To, f.To)
		if len(f.Approvals) > 0 {
			spoke[id] = true
		}
		unsaid[id] = unsaid[id] || len(f.Unsaid) > 0 || slices.ContainsFunc(f.Scripts, func(c rollout.Call) bool { return strings.Contains(c.Cmd, "exec_command") })
		s.Silent = unsaid[id] && !spoke[id]
		for _, c := range f.Unsaid {
			dir := c.Dir
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(f.Meta.Cwd, dir)
			}
			p.Seen = append(p.Seen, Seen{Text: c.Cmd, Dir: dir, Home: f.Meta.Cwd, At: c.At})
		}
		for _, c := range f.Scripts {
			p.Seen = append(p.Seen, Seen{Text: c.Cmd, Home: f.Meta.Cwd, At: c.At, Script: true})
		}
		here := map[key][]Line{}
		for _, a := range f.Approvals {
			if a.Request.Home != "" && !slices.Contains(s.Homes, a.Request.Home) {
				s.Homes = append(s.Homes, a.Request.Home)
			}
			if a.Request.Kind != approval.Command {
				continue // no rule is about it
			}
			if a.By == approval.ByReadOnly { // none had a say in it
				p.Seen = append(p.Seen, Seen{Text: a.Request.Text, Dir: a.Request.Dir, Home: a.Request.Home, At: a.Decided})
				continue
			}
			l := Line{Approval: a, Session: id, At: later(a.Asked, a.Decided)}
			k := key{family(id), a.TurnID, a.CallID, a.Request.Text}
			if lines[k] == nil && here[k] == nil {
				order = append(order, k)
			}
			here[k] = append(here[k], l)
		}
		for k, ls := range here {
			lines[k] = merge(lines[k], ls)
		}
	}
	for _, k := range order {
		p.Lines = append(p.Lines, lines[k]...)
	}
	slices.SortStableFunc(p.Lines, func(a, b Line) int { return a.At.Compare(b.At) })
}

// merge is what a and b, of two files, say of the same call. Each says it as often as it was so,
// or less often. Of the two the first counts: a copy has the time of the copy. But what was
// decided says more than that it was not yet.
func merge(a, b []Line) []Line {
	if len(a) < len(b) {
		a, b = b, a
	}
	for i := range b {
		if open := a[i].Decided.IsZero(); open && !b[i].Decided.IsZero() || open == b[i].Decided.IsZero() && b[i].At.Before(a[i].At) {
			a[i] = b[i]
		}
	}
	return a
}

func earlier(a, b time.Time) time.Time {
	if b.IsZero() || !a.IsZero() && a.Before(b) {
		return a
	}
	return b
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
