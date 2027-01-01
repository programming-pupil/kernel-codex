package remember

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/internal/editfile"
)

// Lesson 117: some of what was kept goes, and some comes, all at once. The file as it was before stays
// next to it, for who pressed the wrong key.

// Before is where the file at path is, as it was before the last Swap.
func Before(path string) string { return path + ".before" }

// was is how the first line of that begins; the sum of what Swap wrote in its place follows.
const was = "# how it was before kcodex execpolicy review changed it; then it had the sum "

// Swap takes the rules for the words in take out of f's file, as Remove does, and adds those for
// the words in add, as Keep does, all at once or not at all. What the file was before is in Before,
// for Undo, in the place of what was there: there is one step back, and no more. What of take is gone
// already, somebody took out meanwhile.
func (f *File) Swap(add []Counted, take [][]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	err := change(f.path, func(text string, rules *execpolicy.Policy) (string, error) {
		old := text
		for _, words := range take {
			next, _, err := without(text, rules, words)
			switch {
			case errors.Is(err, ErrNotKept):
			case err != nil:
				return "", err
			default:
				text = next
			}
		}
		for _, c := range add {
			text, _ = f.with(text, rules, c.Words, f.counted(c.Times))
		}
		if text == old {
			return text, nil
		}
		b, err := editfile.Read(Before(f.path))
		if err == nil {
			err = b.Write(was + sum(text) + "\n" + old)
		}
		if err != nil {
			return "", fmt.Errorf("nothing was changed, for it cannot be written down how it was: %w", err)
		}
		return text, nil
	})
	if err != nil {
		return err
	}
	return f.reread()
}

// Counted is a rule to add because the user said yes to what it is about Times times.
type Counted struct {
	Words []string
	Times int
}

func (f *File) counted(times int) string {
	return fmt.Sprintf("%s%s, for you had said yes to it %d times", noted, f.now().Format(time.DateOnly), times)
}

// ErrNoBefore: there is nothing to go back to.
var ErrNoBefore = errors.New("there is no change to take back")

// Undo puts the file back as it was before the last Swap. If it was written to since, it is left as it
// is, and the error says so: what the user said yes to meanwhile would be lost.
func (f *File) Undo() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := Before(f.path)
	err := change(f.path, func(text string, rules *execpolicy.Policy) (string, error) {
		b, err := editfile.Read(before)
		if err != nil {
			return "", err
		}
		first, old, ok := strings.Cut(b.Text, "\n")
		then, ok2 := strings.CutPrefix(first, was)
		if !ok || !ok2 {
			return "", ErrNoBefore
		}
		if text == old { // it was written down, and then nothing was changed
			return text, nil
		}
		if then != sum(text) {
			return "", fmt.Errorf("%s was written to since: what it was before is in %s, take from that what you want", f.path, before)
		}
		p, err := execpolicy.Read(f.path, old)
		if err != nil {
			return "", err
		}
		rules.Rules = p.Rules
		return old, nil
	})
	if err != nil {
		return err
	}
	if err := os.Remove(before); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return f.reread()
}

// reread has f go by what its file says now.
func (f *File) reread() error {
	edit, err := editfile.Read(f.path)
	if err != nil {
		return err
	}
	kept, err := execpolicy.Read(f.path, edit.Text)
	if err != nil {
		return err
	}
	f.kept = kept
	return nil
}

func sum(text string) string {
	s := sha256.Sum256([]byte(text))
	return hex.EncodeToString(s[:])
}
