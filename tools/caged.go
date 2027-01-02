package tools

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// Lesson 120: a command that the user agreed to reads what it likes, once it runs: go test reads config/secrets.yaml,
// and there was no word of it in the question. So it runs in a cage (package cage), and the system holds it, and all it
// starts, to what nobody can agree to. What only looks runs in a narrower one: it was let run because of what it looks
// like, and if that was wrong, nothing comes of it.
//
// What the user types themselves behind a !, their shell's startup files and the programs they have in their config
// run as they always did.

const (
	// noneYet is for the user, on a system that kcodex has no cage for.
	noneYet = "%v: what is denied is denied to kcodex itself, and to a command that names it, " +
		"but not to what a command opens once it runs"
	// noneRuns is for the model, and for the user with it: there is a cage for this system, and it does not open.
	noneRuns = "the permissions shut something that nobody can agree to, and there is no sandbox to hold a command " +
		"to that, so none runs: %w. The user can start kcodex outside of it; or, if that one is to hold kcodex too, " +
		"give it a profile with type = \"external\""
)

// kindOf is which cage is for the command that ctx is about. A rule says that nobody need be asked about go test, and
// not that go test may read the keys. Codex says so too: a rule "does not authorize removing filesystem restrictions",
// where its table has a file that is not to be read (core/src/tools/sandboxing.rs); where it has none, what a rule lets
// run runs in no sandbox there, and in none here.
func (t Turn) kindOf(ctx context.Context) cage.Kind {
	r := approval.Of(ctx)
	if !t.Unasked && r.Kind == approval.Command && r.Need == approval.Free && len(r.Rules) == 0 {
		return cage.Look
	}
	return cage.Agreed
}

// caged puts c into the cage that is for it. An error: it has to be in one, and there can be none.
func (t Turn) caged(ctx context.Context, c *unifiedexec.Command) error {
	if t.Door == nil || t.Door.Profile().Kind == access.External { // whoever runs all of kcodex in a cage needs none of ours
		return nil
	}
	kind := t.kindOf(ctx)
	p := cage.Of(t.Door, kind)
	if p == nil {
		return nil
	}
	here := cage.Here
	if t.Cages != nil {
		here = t.Cages
	}
	sys := here()
	if sys.Err != nil {
		if kind == cage.Look && cage.Of(t.Door, cage.Agreed) == nil {
			return nil // it was looked at, as before there were cages
		}
		if errors.Is(sys.Err, cage.ErrNone) {
			t.tell(fmt.Sprintf(noneYet, sys.Err))
			return nil
		}
		return fmt.Errorf(noneRuns, sys.Err)
	}
	if path, err := filepath.EvalSymlinks(c.Snapshot.Path()); c.Snapshot != nil && err == nil && !t.Door.Ask(path, access.Read).OK {
		p.Starts = append(p.Starts, path) // what is in it the command has anyway, for its shell reads it
	}
	args, err := sys.Args(p)
	if err != nil {
		return fmt.Errorf("the sandbox cannot be told all that the permissions say, so no command runs: %w", err)
	}
	for _, s := range p.Notes() {
		t.tell(s)
	}
	c.Cage = &unifiedexec.Caged{Args: args, Name: sys.Name, NoNetwork: !p.Network, Said: func(text string, failed bool) string {
		b := p.Blocked(text, c.Dir, failed, t.Door)
		for _, s := range b.Tells(kind, c.Line) {
			t.tell(s)
		}
		return b.Says(kind)
	}}
	return nil
}

func (t Turn) tell(s string) {
	if t.Tell != nil {
		t.Tell(s)
	}
}
