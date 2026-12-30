package threadstore_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// TestDeleteOutputs: the outputs a session saved go first, so that however far
// Delete got, none are left of a session nobody finds any more; and if they
// cannot go, the session is all there.
func TestDeleteOutputs(t *testing.T) {
	outputs := filepath.Join(t.TempDir(), spill.SubDir)
	l, err := threadstore.NewLocal(filepath.Join(t.TempDir(), "sessions"), threadstore.LocalOptions{OutputsDir: outputs})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := kept(t, l)
	b, _ := kept(t, l)
	of := map[string]string{}
	for _, id := range []string{a, b} {
		of[id] = spill.Open(outputs, id, nil, spill.Limits{}).Save("token=…\n").Path
	}
	there := func(id string) (session, output bool) {
		page, err := l.List(threadstore.ListParams{})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range page.Items {
			session = session || it.ID == id
		}
		_, err = os.Stat(of[id])
		return session, err == nil
	}

	// The folder of all of them is not ours any more: nothing goes.
	if os.Getuid() != 0 {
		if err := os.Chmod(outputs, 0o500); err != nil {
			t.Fatal(err)
		}
		if err := l.Delete(a); err == nil {
			t.Error("deleted, though the outputs could not go")
		}
		if session, output := there(a); !session {
			t.Errorf("the session is gone, the output is there: %v", output)
		}
		if err := os.Chmod(outputs, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	crash := errors.New("crash")
	restore := threadstore.SetDeleteStep(func(step string) error {
		if step == "cleanup" {
			return crash
		}
		return nil
	})
	if err := l.Delete(a); !errors.Is(err, crash) {
		t.Fatal(err)
	}
	restore()
	if session, output := there(a); !session || output {
		t.Errorf("stopped after the first step: the session is there: %v, its output: %v", session, output)
	}
	if err := l.Delete(a); err != nil {
		t.Fatal(err)
	}
	if session, output := there(a); session || output {
		t.Errorf("deleted: the session is there: %v, its output: %v", session, output)
	}
	if session, output := there(b); !session || !output {
		t.Errorf("the other one: the session is there: %v, its output: %v", session, output)
	}
}

// TestForkKnowsTheOutputs: a fork's first line names the folders of all whose
// words it goes on from, once each, whichever way it was made.
func TestForkKnowsTheOutputs(t *testing.T) {
	for _, meta := range []*rollout.SessionMeta{{}, {ToolOutputs: &[]string{"/k/a", "/k/b"}}} {
		before := len(meta.OutputFolders())
		m := *meta
		m.AddToolOutputs("/k/b", "", "/k/c")
		if got := len(m.OutputFolders()); got != before+2-before/2 {
			t.Errorf("%v", m.OutputFolders())
		}
		if len(meta.OutputFolders()) != before {
			t.Error("the session it was copied from has changed")
		}
	}
	// Two forks of one: what the second adds is not in the first.
	src := rollout.SessionMeta{}
	src.AddToolOutputs("/k/a", "/k/b", "/k/c") // append leaves room for more
	first, second := src, src
	first.AddToolOutputs("/k/first")
	second.AddToolOutputs("/k/second")
	if got := first.OutputFolders(); got[3] != "/k/first" {
		t.Errorf("%v", got)
	}
}
