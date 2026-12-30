//go:build unix

package kcodex_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tools"
)

// keeper is an Agent that keeps its sessions, and their outputs, in home. Its
// model does what the user says: "run" calls a tool with a long output, "read
// PATH" looks for the order that failed there. Its answer is what it was told.
func keeper(t *testing.T, home string, change ...func(*kcodex.Config)) *kcodex.Agent {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	own := tools.New(codexapi.FunctionTool("own", "x", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
		func(context.Context, struct{}) (string, error) { return bigLog + "ORD-7 FAILED\n" + bigLog, nil })
	m := modeltest.NewFunc(t, func(_ int, p model.Prompt) modeltest.Reply {
		last := p.Input[len(p.Input)-1]
		if last.IsToolOutput() {
			return modeltest.Answer(last.Output)
		}
		said := last.Content[0].Text
		if path, ok := strings.CutPrefix(said, "read "); ok {
			return modeltest.Calls(modeltest.Call("c", "read_file", `{"path":"`+path+`","find":"FAILED"}`))
		}
		return modeltest.Calls(modeltest.Call("c", "own", `{}`))
	})
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: filepath.Join(home, "sessions"),
		OutputsDir: filepath.Join(home, "tool_outputs"), Tools: []kcodex.Tool{own, kcodex.ReadFile(root)}}
	for _, f := range change {
		f(&cfg)
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	return a
}

// closedAtEnd closes what is open on a when the test is over, and waits for it,
// before the test's folders are removed: a session that is still closing then
// writes its lock file into them.
func closedAtEnd(t *testing.T, a *kcodex.Agent) {
	t.Cleanup(func() { a.Shutdown(context.Background()) })
}

func asked(t *testing.T, s *kcodex.Session, prompt string) string {
	t.Helper()
	r, err := s.Run(t.Context(), prompt, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r.LastMessage
}

const (
	foundIt = "3401: ORD-7 FAILED\n\n(1 line has it.)"
	itsGone = "error: the saved output is not there any more: somebody deleted it."
)

// TestOutputsLiveWithTheSession follows one saved output through all that is
// done with the session: the history names the file for good, so the file stays
// where it is, as long as there is a history that does.
func TestOutputsLiveWithTheSession(t *testing.T) {
	home := t.TempDir()
	a := keeper(t, home)
	s := a.Start(t.Context())
	id := s.ID()
	path := saidPath.FindStringSubmatch(asked(t, s, "run"))[1]
	reads := func(what string, s *kcodex.Session, want string) {
		t.Helper()
		if got := asked(t, s, "read "+path); !strings.HasPrefix(got, want) {
			t.Errorf("%s: %.300s", what, got)
		}
	}
	there := func(what string, want bool) {
		t.Helper()
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s: %v", what, err)
		}
	}
	reads("as it was saved", s, foundIt)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	there("closed", true)

	// Another day, another process.
	a = keeper(t, home)
	s, err := a.ResumeID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	reads("resumed", s, foundIt)
	if second := saidPath.FindStringSubmatch(asked(t, s, "run"))[1]; filepath.Dir(second) != filepath.Dir(path) || second == path {
		t.Errorf("the next one is %s", second)
	}
	if err := errors.Join(a.Archive(id), a.Unarchive(id)); err != nil {
		t.Fatal(err)
	}
	there("archived, and back", true)

	// A fork goes on from the same words, and so does a fork of that.
	f, err := a.Fork(t.Context(), id, kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	reads("forked", f, foundIt)
	g, err := a.Fork(t.Context(), f.ID(), kcodex.ForkParams{Copy: true})
	if err != nil {
		t.Fatal(err)
	}
	reads("a fork of the fork", g, foundIt)
	if other := a.Start(t.Context()); !strings.HasPrefix(asked(t, other, "read "+path), "error: that is an output another session saved") {
		t.Error("a session that has nothing to do with it reads it")
	}

	// It cannot be deleted while a fork points at it, nor can the file go.
	if err := a.Delete(id); !errors.Is(err, threadstore.ErrReferenced) {
		t.Fatal(err)
	}
	there("a fork points at it", true)
	forkDir := filepath.Join(home, "tool_outputs", f.ID())
	asked(t, f, "run")
	if es, err := os.ReadDir(forkDir); err != nil || len(es) != 1 {
		t.Errorf("the fork's own: %v, %v", es, err)
	}
	if err := errors.Join(a.Delete(f.ID()), a.Delete(id)); err != nil {
		t.Fatal(err)
	}
	there("deleted", false)
	for _, dir := range []string{forkDir, filepath.Dir(path)} {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %v", dir, err)
		}
	}
	// The one that copied the history has the path in it still.
	reads("of a session that was deleted", g, itsGone)
}

// TestOutputsOfAnyStore: a store other than the sessions folder knows nothing of
// the files: they go all the same.
func TestOutputsOfAnyStore(t *testing.T) {
	home := t.TempDir()
	a := keeper(t, home, func(c *kcodex.Config) { c.SessionsDir, c.Store = "", threadstore.NewMemory(nil) })
	s := a.Start(t.Context())
	path := saidPath.FindStringSubmatch(asked(t, s, "run"))[1]
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	if got := asked(t, f, "read "+path); !strings.HasPrefix(got, foundIt) {
		t.Errorf("forked: %s", got)
	}
	if err := a.Delete(s.ID()); err != nil { // the fork in memory has a history of its own
		t.Fatal(err)
	}
	if got := asked(t, f, "read "+path); !strings.HasPrefix(got, itsGone) {
		t.Errorf("deleted: %s", got)
	}
	if es, err := os.ReadDir(filepath.Join(home, "tool_outputs")); err != nil || len(es) != 0 {
		t.Errorf("%v, %v", es, err)
	}
}

// TestOutputsOfAnOldSession: one started before outputs were saved says nothing of
// a folder in its first line; it saves some once it is resumed, and a fork of it
// finds them.
func TestOutputsOfAnOldSession(t *testing.T) {
	home := t.TempDir()
	a := keeper(t, home, func(c *kcodex.Config) { c.OutputsDir = "" })
	s := a.Start(t.Context())
	if got := asked(t, s, "run"); saidPath.MatchString(got) {
		t.Fatalf("%s", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	a = keeper(t, home)
	s, err := a.ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	path := saidPath.FindStringSubmatch(asked(t, s, "run"))[1]
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{})
	if err != nil {
		t.Fatal(err)
	}
	if got := asked(t, f, "read "+path); !strings.HasPrefix(got, foundIt) {
		t.Errorf("%s", got)
	}
}

// TestOutputsBelowHere: a folder given from where the program runs is the same
// one later, wherever it runs then: the history has the path in it.
func TestOutputsBelowHere(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	a := keeper(t, home, func(c *kcodex.Config) { c.OutputsDir = "tool_outputs" })
	s := a.Start(t.Context())
	path := saidPath.FindStringSubmatch(asked(t, s, "run"))[1]
	t.Chdir(t.TempDir())
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Copy: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := asked(t, f, "read "+path); !strings.HasPrefix(got, foundIt) {
		t.Errorf("%s", got)
	}
	if err := errors.Join(s.Close(), a.Delete(s.ID())); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("deleted: %v", err)
	}
}

// TestOutputsAfterRollback: a session rolled back does not speak of the output
// any more; it stays, and goes with the session.
func TestOutputsAfterRollback(t *testing.T) {
	home := t.TempDir()
	a := keeper(t, home)
	s := a.Start(t.Context())
	path := saidPath.FindStringSubmatch(asked(t, s, "run"))[1]
	if _, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	if err := a.Delete(s.ID()); err != nil {
		t.Fatal(err)
	}
	if es, err := os.ReadDir(filepath.Join(home, "tool_outputs")); err != nil || len(es) != 0 {
		t.Errorf("%v, %v", es, err)
	}
}
