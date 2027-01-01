package rulereview

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/shellsplit"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Scope is whose a rule is, and so for what it is in force.
type Scope int

const (
	Machine Scope = iota // of whoever looks after the machine: for everybody who works on it
	User                 // the user wrote it: for all of their projects
	Project              // it is in the project's files: for all who work on it
	Saved                // kcodex keeps it, for the user said yes to it from now on: for this project
)

// Rule is a rule in force here, and whose it is.
type Rule struct {
	*execpolicy.Rule
	Scope Scope
	// Below is, of a Project's, the folder that it is for, with all there is in it.
	Below string
	// Since is when it was there at the latest: when the user said yes to it, or when its file was
	// last written to. Zero: nobody knows.
	Since time.Time
	// Kept: kcodex wrote it, of what the user said yes to, and may take it out again. Of all others
	// it says where they are.
	Kept bool
}

// reaches says whether r is in force wherever o is: here both are, and elsewhere r may not be. What a
// project's file says is nothing to the user's other projects, and what the user's says nothing to the others who
// work on this one.
func (r *Rule) reaches(o *Rule, root string) bool {
	switch r.Scope {
	case Machine:
		return o.Scope != Project
	case User:
		return o.Scope == User || o.Scope == Saved
	case Project:
		return o.Scope == Saved && r.Below == root || o.Scope == Project && below(r.Below, o.Below)
	default:
		return o.Scope == Saved
	}
}

// Review is what there is to go by.
type Review struct {
	// Rules are those in force here, in the order in which they are looked at: those somebody
	// wrote, and then those that were kept.
	Rules []*Rule
	// Paths are execpolicy.Policy's.
	Paths map[string][]string
	Past  *Past
	// Root is where the project is, and Here says whether a folder is in it.
	Root string
	Here func(dir string) bool
	// Table says how much of a command is kept, and Home is the folder kcodex has its settings in:
	// as in tools.Turn.
	Table *remember.Table
	Home  string
	Now   time.Time
	// Gone says whether there is nothing at path; nil: the disk says so. If it cannot be told, there is something.
	Gone func(path string) bool

	ready    bool
	here     []here    // those of Past in this project
	sessions []Session // and the sessions
	commands []*command
}

// here is a line of this project. Those that say the same have the same kind: what the door says of one it says
// of all, and is asked once.
type here struct {
	Line
	*kind
}

type kind struct {
	r     approval.Request
	other bool            // it was for another shell than the user's
	keeps map[string]bool // what would be kept of each of its commands: no other rule that is kept lets it run
}

// command is one that came up, or may have, by its words: in some lines, perhaps along with others.
type command struct {
	args   []string // as far as they are known
	script string   // in the place of args: what called for it, in small letters
	here   bool     // in this project
	dirs   []string // where it may have run
	lost   bool     // and it may have been anywhere else
	last   time.Time
}

// prepare works out once what is asked for of each rule.
func (v *Review) prepare() {
	if v.ready {
		return
	}
	v.ready = true
	if v.Gone == nil {
		v.Gone = func(path string) bool {
			_, err := os.Stat(path)
			return errors.Is(err, fs.ErrNotExist)
		}
	}
	known := map[string]bool{} // each folder is looked at once
	isHere := v.Here
	v.Here = func(dir string) bool {
		in, ok := known[dir]
		if !ok {
			in = isHere(dir)
			known[dir] = in
		}
		return in
	}
	for _, s := range v.Past.Sessions {
		if slices.ContainsFunc(s.Homes, v.Here) {
			v.sessions = append(v.sessions, s)
		}
	}
	type words struct {
		line string
		here bool
	}
	seen, heard := map[words]*command{}, map[[2]string][]command{}
	add := func(text, dir string, here bool, at time.Time) {
		all, ok := heard[[2]string{text, dir}]
		if !ok {
			all = hear(text, dir)
			heard[[2]string{text, dir}] = all
		}
		for _, c := range all {
			k := words{execpolicy.Words(c.args), here}
			m := seen[k]
			if m == nil {
				m = &command{args: c.args, here: here}
				seen[k] = m
				v.commands = append(v.commands, m)
			}
			m.last, m.lost = later(m.last, at), m.lost || c.lost
			for _, d := range c.dirs {
				if !slices.Contains(m.dirs, d) {
					m.dirs = append(m.dirs, d)
				}
			}
		}
	}
	kinds := map[string]*kind{}
	for _, l := range v.Past.Lines {
		in := v.Here(l.Request.Home)
		if in {
			v.here = append(v.here, here{l, v.kind(kinds, l.Request)})
		}
		add(l.Request.Text, l.Request.Dir, in, l.At)
	}
	for _, c := range v.Past.Seen {
		if in := v.Here(c.Home); c.Script {
			v.commands = append(v.commands, &command{script: strings.ToLower(c.Text), here: in, lost: true, last: c.At})
		} else {
			add(c.Text, c.Dir, in, c.At)
		}
	}
}

// hear are the commands of line, which began in dir, for who says of something that it never came up, or is nowhere: those
// that are in it for sure, and those that may be (shellsplit.Hunt), each as far as its words are known; and for each, all
// folders that the line may have gone to. To hear one too many is to say nothing of some rule; to miss one, to say
// what is not so.
func hear(line, dir string) (all []command) {
	dirs, lost := []string{dir}, false
	found := shellsplit.Hunt(line)
	for _, f := range found {
		if f.Any != "" || !f.Words[0].Known() || slices.Contains(mayGo, f.Words[0].Text) {
			lost = true // there may be a cd in it
			continue
		}
		if !slices.Contains(goes, f.Words[0].Text) {
			continue
		}
		to := slices.DeleteFunc(slices.Clone(f.Words[1:]), func(w shellsplit.Word) bool { return slices.Contains([]string{"-L", "-P", "--"}, w.Text) })
		if len(to) != 1 || !to[0].Known() || strings.ContainsAny(to[0].Text[:min(1, len(to[0].Text))], "-+~") || len(dirs) > mostDirs {
			lost = true // home, back, or a $x
			continue
		}
		for _, d := range slices.Clone(dirs) { // the one before it may have failed, or was in a ( ) of its own
			if d = within(d, to[0].Text); !slices.Contains(dirs, d) {
				dirs = append(dirs, d)
			}
		}
	}
	for _, c := range shellsplit.Split(line).Commands {
		all = append(all, command{args: c.Args, dirs: dirs, lost: lost})
	}
	for _, f := range found {
		n := slices.IndexFunc(f.Words, func(w shellsplit.Word) bool { return !w.Known() })
		if n < 0 {
			n = len(f.Words)
		}
		if f.Any != "" || n == 0 {
			continue
		}
		args := make([]string, n)
		for i, w := range f.Words[:n] {
			args[i] = w.Text
		}
		all = append(all, command{args: args, dirs: dirs, lost: lost || len(f.Behind) > 0}) // env -C web ./check.sh
	}
	return all
}

// goes are the commands that go to another folder, and say to which; mayGo, those that may, and nobody can read there to
// which. mostDirs is how many are looked at of one line.
var (
	goes  = []string{"cd", "chdir", "pushd"}
	mayGo = []string{"popd", ".", "source"}
)

const mostDirs = 20

func within(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

// kind is the kind of r, out of all, or a new one in there.
func (v *Review) kind(all map[string]*kind, r approval.Request) *kind {
	k := &kind{other: tools.OtherShell(r), keeps: map[string]bool{}}
	k.r = approval.Request{Kind: r.Kind, Tool: r.Tool, Text: r.Text, Dir: r.Dir, Home: r.Home, Shell: r.Shell, Parts: r.Parts, Rules: r.Rules}
	b, err := json.Marshal(struct {
		approval.Request
		Other bool
	}{k.r, k.other})
	if err == nil && all[string(b)] != nil {
		return all[string(b)]
	}
	for _, c := range shellsplit.Split(r.Text).Commands {
		if cut, why := v.Table.Cut(c.Args); why == "" {
			k.keeps[execpolicy.Words(cut.Words)] = true
		}
	}
	all[string(b)] = k
	return k
}

// about says whether r is about the command c, or reads as if it was: of those that kcodex keeps one lets a little less run
// than it says. Of a script it says so if all of r's words are somewhere in there.
func (r *Rule) about(c *command, paths map[string][]string) bool {
	if r.Scope != User && r.Scope != Machine && !c.here {
		return false
	}
	if c.script != "" {
		return !slices.ContainsFunc(r.Pattern, func(these []string) bool {
			return !slices.ContainsFunc(these, func(w string) bool { return strings.Contains(c.script, strings.ToLower(w)) })
		})
	}
	p := execpolicy.Policy{Rules: []*execpolicy.Rule{r.Rule}, Paths: paths}
	return p.Allow(c.args) != nil
}

// door is where commands come to if rules are in force: tools' own, for each folder that sessions
// worked in.
type door struct {
	v     *Review
	rules []*Rule
	at    map[string]tools.Turn
	said  map[*kind]bool
}

func (v *Review) door(rules []*Rule) *door {
	return &door{v, rules, map[string]tools.Turn{}, map[*kind]bool{}}
}

// turn is the door in the folder where k came up, and in the shell of then, which was the user's, or it was not
// (kind.other): who has another shell by now is not to read that nothing of what they did then is
// about their rules.
func (d *door) turn(k *kind) tools.Turn {
	home := k.r.Home
	t, ok := d.at[home]
	if !ok {
		wrote, kept := &execpolicy.Policy{Paths: d.v.Paths}, &execpolicy.Policy{}
		for _, r := range d.rules {
			switch {
			case r.Scope == Saved:
				kept.Rules = append(kept.Rules, r.Rule)
			case r.Scope != Project || below(r.Below, home):
				wrote.Rules = append(wrote.Rules, r.Rule)
			}
		}
		t = tools.Turn{Rules: wrote, Kept: func() *execpolicy.Policy { return kept }, Keeps: d.v.Table, Looks: readonly.Known, Home: d.v.Home}
		d.at[home] = t
	}
	t.Shell.User.Path = k.r.Shell
	return t
}

// again is what the door says of k today.
func (d *door) again(k *kind) approval.Request { return d.turn(k).Again(k.r) }

// lets says whether k would run, and nobody be asked, if it was for the user's shell.
func (d *door) lets(k *kind) bool {
	yes, ok := d.said[k]
	if !ok {
		yes = d.turn(k).Lets(k.r)
		d.said[k] = yes
	}
	return yes
}

// runs says whether it would.
func (d *door) runs(k *kind) bool { return !k.other && d.lets(k) }

// below says whether path is folder, or in it.
func below(folder, path string) bool {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

// Questions are those the user would have if the commands of the sessions that are left came once
// more.
type Questions struct {
	Now   int // with the rules as they are
	Fewer int // of these, those that would not come any more
	More  int // and those that come then, and do not now
}

// Again is what becomes of the questions in this project if the rules are then, in the place of now.
func (v *Review) Again(now, then []*Rule) (q Questions) {
	v.prepare()
	a, b := v.door(now), v.door(then)
	for _, l := range v.here {
		if !l.Asked() && !l.Ruled() {
			continue
		}
		was, is := a.runs(l.kind), b.runs(l.kind)
		if !was {
			q.Now++
		}
		if !was && is {
			q.Fewer++
		}
		if was && !is {
			q.More++
		}
	}
	return q
}
