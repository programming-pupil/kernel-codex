package remember

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/internal/editfile"
)

// A Keeper keeps what the user says yes to from now on, for a session, and for those to come.
// Several calls may be at it at once.
// File is one; a program that embeds kcodex may have a place of its own for it.
type Keeper interface {
	// Rules are those that were kept before the session began, and by Keep since.
	Rules() *execpolicy.Policy
	// Keep adds a rule for each of words, and says in which place, for the user to read. What is
	// kept already it does not keep twice. An error, and none of them is kept.
	Keep(words [][]string, from From) (place string, err error)
}

// From is what the user was asked as they said yes: where to look if they want to know later
// what it was about.
type From struct{ Session, Call string }

// File is a Keeper: a file with rules (package execpolicy), which kcodex alone writes, one for
// each project. What the user writes by hand is in other files, and nothing here touches them.
//
// One for each project, for the words mean something else in another: make test is whatever the
// Makefile there says. It is not in the project either: what lies there, whoever it is from
// wrote, and the model writes too.
type File struct {
	path, project string
	now           func() time.Time

	mu   sync.Mutex
	kept *execpolicy.Policy
}

// Path is where the file for project is, below dir, the folder with the user's own rules. It
// has the project's name in it, for who looks at the folder, and a hash of its path.
func Path(dir, project string) string {
	sum := sha256.Sum256([]byte(project))
	name := strings.Map(func(r rune) rune {
		if r == '-' || r == '.' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return '-'
	}, filepath.Base(project))
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	return filepath.Join(dir, SavedDir, strings.TrimLeft(name, ".-")+"-"+hex.EncodeToString(sum[:4])+".rules")
}

// SavedDir is the folder, next to the files the user writes, with those kcodex writes.
const SavedDir = "saved"

// Open reads the file at path, which is for project. There need not be one.
func Open(path, project string) (*File, error) {
	f := &File{path: path, project: project, now: time.Now}
	edit, err := editfile.Read(path)
	if err == nil {
		f.kept, err = execpolicy.Read(path, edit.Text)
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Path is where the file is, or will be.
func (f *File) Path() string { return f.path }

// Rules are those of the file as Open found it, and what Keep was given since. Not what others
// wrote there meanwhile: the model may have been one of them.
func (f *File) Rules() *execpolicy.Policy {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.kept.Clone()
}

// Keep adds the rules for words to the file, if they are not in it. Another kcodex may be about
// to do the same: each waits for the other, and reads what that one wrote.
//
// The new text is read back, as a whole, before it takes the place of the old one: a file with a
// mistake in it would keep kcodex from starting.
func (f *File) Keep(words [][]string, from From) (place string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at, err := f.add(words, from)
	if err != nil {
		return "", err
	}
	for i, w := range words {
		if same(f.kept, w) == nil {
			r := Rule(w)
			r.File, r.Line = f.path, at[i]
			f.kept.Rules = append(f.kept.Rules, r)
		}
	}
	return f.path, nil
}

// add writes them to the file, and says in which lines they are.
func (f *File) add(words [][]string, from From) (at []int, err error) {
	at = make([]int, len(words))
	err = change(f.path, func(text string, rules *execpolicy.Policy) (string, error) {
		for i, w := range words {
			text, at[i] = f.with(text, rules, w, f.note(from))
		}
		return text, nil
	})
	return at, err
}

// with is text, the file, with the rule for words in it, and in which line: at the end, below the line note, if
// it is not there already. rules are those of text, and then those of what it returns.
func (f *File) with(text string, rules *execpolicy.Policy, words []string, note string) (string, int) {
	if r := same(rules, words); r != nil {
		return text, r.Line
	}
	if text == "" {
		text = "# What you said yes to from now on, in " + oneLine(f.project) + ". kcodex adds to it as you do.\n" +
			"# It takes them for a little less than they say: for nothing outside of the project, for no other thing\n" +
			"# to do (make test deploy), nor with options like go test -exec. To take one back: kcodex execpolicy remove.\n" +
			"# What you write yourself goes in another file: default.rules, in the folder above.\n"
	}
	text += "\n" + note + "\n" + Text(words) + "\n"
	r := Rule(words)
	r.Line = strings.Count(text, "\n")
	rules.Rules = append(rules.Rules, r)
	return text, r.Line
}

// same is the rule in p for just these words; nil: there is none. One for fewer does not take
// their place, for it lets less run than it says: Table.Allowed.
func same(p *execpolicy.Policy, words []string) *execpolicy.Rule {
	want := Rule(words).String()
	for _, r := range p.Rules {
		if r.Decision == execpolicy.Allow && r.String() == want {
			return r
		}
	}
	return nil
}

// note is the line above a rule: who reads the file is to know where it came from. The command
// is not in it, for there may be a key in that, and it is in the session's file already.
func (f *File) note(from From) string {
	s := noted + f.now().Format(time.DateOnly)
	if from.Session != "" {
		s += ", in session " + oneLine(from.Session)
	}
	if from.Call != "" {
		s += ", asked about " + oneLine(from.Call)
	}
	return s
}

// noted is how the line above a rule begins that kcodex wrote.
const noted = "# yes from now on: "

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
}

// change has with make another text of the file at path, and puts that in its place if it is one
// with rules, and with just those that with says there are to be.
func change(path string, with func(text string, rules *execpolicy.Policy) (string, error)) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The folder is what is locked: the file is another one after each change.
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close() // and lets go
	if err := lockFile(lock); err != nil {
		return fmt.Errorf("lock %s: %w", dir, err)
	}
	f, err := editfile.Read(path)
	if err != nil {
		return err
	}
	rules, err := execpolicy.Read(path, f.Text)
	if err != nil {
		return err
	}
	text, err := with(f.Text, rules)
	if err != nil || text == f.Text {
		return err
	}
	got, err := execpolicy.Read(path, text)
	if err != nil {
		return fmt.Errorf("what would be written is no good, and was not: %w", err)
	}
	if !slices.EqualFunc(got.Rules, rules.Rules, func(a, b *execpolicy.Rule) bool {
		return a.String() == b.String() && a.Decision == b.Decision && a.Line == b.Line
	}) {
		return errors.New("what would be written says something else, and was not")
	}
	return f.Write(text)
}

// Kept is a rule in a file of Keep's, and where it came from.
type Kept struct {
	*execpolicy.Rule
	// Note is the line above it that kcodex wrote, without the # ; "": there is none, somebody
	// wrote it by hand.
	Note string
	// Ours: kcodex wrote it, and it stands there as it did. Lesson 117.
	Ours bool
}

// List is what is kept in the file at path, in its order.
func List(path string) ([]Kept, error) {
	f, err := editfile.Read(path)
	if err != nil {
		return nil, err
	}
	rules, err := execpolicy.Read(path, f.Text)
	if err != nil {
		return nil, err
	}
	return kept(f.Text, rules), nil
}

func kept(text string, rules *execpolicy.Policy) (all []Kept) {
	lines := strings.Split(text, "\n")
	for _, r := range rules.Rules {
		k := Kept{Rule: r}
		if i := r.Line - 2; i >= 0 && strings.HasPrefix(lines[i], noted) {
			k.Note = strings.TrimPrefix(lines[i], "# ")
			if words, _ := r.Commands(1); len(words) == 1 {
				k.Ours = !r.AnyCase && strings.TrimSpace(lines[r.Line-1]) == Text(words[0])
			}
		}
		all = append(all, k)
	}
	return all
}

// ErrNotKept: there is no such rule in the file.
var ErrNotKept = errors.New("nothing of the kind is kept")

// Remove takes the rule for words out of the file at path, and the line above it that says
// where it came from, and returns it. What else is in the file stays as it is.
//
// A rule that is not written as Keep writes it, somebody changed, and they may mean more by it
// than kcodex knows: it is left for them to take out.
func Remove(path string, words []string) (gone Kept, err error) {
	err = change(path, func(text string, rules *execpolicy.Policy) (string, error) {
		var next string
		next, gone, err = without(text, rules, words)
		return next, err
	})
	return gone, err
}

// without is text, the file, without the rule for words and the line above it. rules are those of text, and
// then those of what it returns.
func without(text string, rules *execpolicy.Policy, words []string) (next string, gone Kept, err error) {
	all, want := kept(text, rules), Rule(words).String()
	i := slices.IndexFunc(all, func(k Kept) bool { return k.Decision == execpolicy.Allow && k.String() == want })
	if i < 0 {
		return "", gone, ErrNotKept
	}
	gone = all[i]
	lines := strings.SplitAfter(text, "\n")
	first, last := gone.Line-1, gone.Line // in lines, last is not
	if strings.TrimSpace(lines[first]) != Text(words) {
		return "", gone, fmt.Errorf("%s was changed by hand: take it out there", gone.At())
	}
	if gone.Note != "" {
		first--
		if first > 0 && strings.TrimSpace(lines[first-1]) == "" { // and the empty line Keep put in front
			first--
		}
	}
	rules.Rules = slices.Delete(rules.Rules, i, i+1)
	for _, r := range rules.Rules[i:] {
		r.Line -= last - first
	}
	return strings.Join(slices.Delete(lines, first, last), ""), gone, nil
}
