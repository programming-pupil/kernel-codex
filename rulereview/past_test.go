package rulereview_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/rulereview"
	"github.com/programming-pupil/kernel-codex/rulereview/reviewtest"
)

var day1 = time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)

// world is one in folders of the test's own.
func world(t *testing.T) *reviewtest.World {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return reviewtest.New(filepath.Join(dir, "home"), filepath.Join(dir, "shop"), day1)
}

func past(t *testing.T, w *reviewtest.World) *rulereview.Past {
	t.Helper()
	p, err := rulereview.Read(w.Store.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Unread) > 0 || p.Skipped > 0 {
		t.Errorf("unread %q, skipped %d", p.Unread, p.Skipped)
	}
	return p
}

// tally is how often each thing was decided about each command: what the files say, or what was said.
func tally(p *rulereview.Past) map[string]int {
	n := map[string]int{}
	for _, l := range p.Lines {
		n[fmt.Sprintf("%s: %s by %s", l.Request.Text, l.Decision, l.By)]++
	}
	return n
}

func told(w *reviewtest.World) map[string]int {
	n := map[string]int{}
	for _, s := range w.Said {
		n[fmt.Sprintf("%s: %s by %s", s.Text, s.Decision, s.By)]++
	}
	return n
}

func sayAll(n map[string]int) string {
	var all []string
	for k, v := range n {
		all = append(all, fmt.Sprintf("%d %s", v, k))
	}
	slices.Sort(all)
	return strings.Join(all, "\n")
}

// Lesson 117: what the user said is counted as often as they said it, whatever was made of the
// session since. The forks have it, one way or the other, and the file from before the rollback.
func TestReadOnce(t *testing.T) {
	w := world(t)
	s := w.Open("")
	s.Run("make test", reviewtest.Yes)
	s.Run("make test", reviewtest.Yes)
	s.Run("git push", reviewtest.No)
	s.Turn()
	s.Run("make ship", reviewtest.Yes)
	w.Write(filepath.Join(w.Root, "go.mod"), "module shop\n")
	if by := s.Run("cat go.mod", ""); by != approval.ByReadOnly {
		t.Fatalf("it only looks, and is decided by %s", by)
	}
	s.End()

	w.Now = w.Now.Add(time.Hour)
	for _, copied := range []bool{false, true, true} {
		f := s.Fork(copied)
		f.Turn()
		f.Run("make lint", reviewtest.Yes)
		f.End()
		g := f.Fork(true) // and a fork of the fork
		g.End()
	}
	w.Now = w.Now.Add(time.Hour)
	b := s.RollBack(1)
	b.Turn()
	b.Run("make ship", reviewtest.No) // the same words, in a turn of the same number, and another call
	b.End()
	b = b.RollBack(1)
	b.End()
	must(t, w.Store.Archive(b.ID))

	p := past(t, w)
	if got, want := sayAll(tally(p)), sayAll(told(w)); got != want {
		t.Errorf("the files say\n%s\nand it was\n%s", got, want)
	}
	if len(p.Sessions) != 7 {
		t.Errorf("there are %d sessions", len(p.Sessions))
	}
	for _, l := range p.Lines {
		if l.Request.Text == "make test" && !l.At.Before(day1.Add(time.Minute)) {
			t.Errorf("make test was %v, and not when somebody copied it", l.At)
		}
	}
	// Who adds up what the files say has far more.
	files, err := rollout.AllFiles(w.Store.Dir())
	must(t, err)
	n := 0
	for _, f := range files {
		one, err := rollout.ReadPast(f)
		must(t, err)
		n += len(one.Approvals)
	}
	if n < len(p.Lines)*2 {
		t.Errorf("the files have %d lines, and %d were decided: the copies are not there", n, len(p.Lines))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The same call, and the same words, may come more than once in truth: a script makes them. In a copy they are
// there as often, and that is all they are.
func TestReadTwiceInTruth(t *testing.T) {
	r := approval.Request{Kind: approval.Command, Tool: "exec_command", Text: "make test", Dir: "/w", Home: "/w"}
	yes, no := approval.Answer{Decision: approval.Approved, By: approval.ByUser}, approval.Answer{Decision: approval.Denied, By: approval.ByUser}
	dir := filepath.Join(t.TempDir(), "sessions")
	at := day1
	put := func(id, from string, items ...rollout.Item) {
		rec, err := rollout.New(dir, rollout.SessionMeta{ID: id, ForkedFromID: from, Cwd: "/w"}, rollout.Options{Now: func() time.Time { return at }})
		must(t, err)
		must(t, rec.Append(items...))
		must(t, rec.Persist())
		must(t, rec.Close())
		at = at.Add(time.Hour)
	}
	ask := func(id string) rollout.Item { return rollout.ApprovalRequested("1", id, "call_1", r) }
	said := func(id string, a approval.Answer) rollout.Item {
		return rollout.ApprovalResolved("1", id, "call_1", r, a)
	}
	put("s-1", "", ask("a"), said("a", yes), ask("b"), said("b", yes), ask("c"))
	put("s-2", "s-1", ask("a"), said("a", yes), ask("b"), said("b", yes), ask("c"), said("c", no)) // the third was open when it was copied, and was answered in the fork
	put("s-3", "gone", ask("a"), said("a", yes))                                                   // of one that was deleted
	put("s-4", "gone", ask("a"), said("a", yes))                                                   // and another one of it: the same yes
	// Some providers call each call the same.
	other := func(turn, text string) rollout.Item {
		r := r
		r.Text = text
		return rollout.ApprovalResolved(turn, "", "call_1", r, yes)
	}
	put("s-5", "", ask("a"), said("a", yes))
	put("s-6", "s-5", ask("a"), said("a", yes), ask("b"), said("b", no), other("1", "make lint")) // a copy, and it went on
	put("s-7", "s-5", other("1", "make ship"), other("2", "make test"))                           // one that says where the lines are, and went on, too
	p, err := rulereview.Read(dir)
	must(t, err)
	var got []string
	for _, l := range p.Lines {
		got = append(got, fmt.Sprintf("%s %s %s %d", l.Session, l.Request.Text, l.Decision, int(l.At.Sub(day1).Hours())))
	}
	if want := []string{"s-1 make test approved 0", "s-1 make test approved 0", "s-2 make test denied 1", "s-3 make test approved 2", "s-5 make test approved 4", "s-6 make test denied 5", "s-6 make lint approved 5", "s-7 make ship approved 6", "s-7 make test approved 6"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// Of a session it is known where it worked, and whether it says who let its commands run. What was said to a patch is no
// command.
func TestReadSessions(t *testing.T) {
	dir, n := filepath.Join(t.TempDir(), "sessions"), 0
	put := func(items ...rollout.Item) {
		n++
		rec, err := rollout.New(dir, rollout.SessionMeta{ID: fmt.Sprint("s-", n), Cwd: "/w"}, rollout.Options{Now: func() time.Time { return day1.Add(time.Duration(n) * time.Hour) }})
		must(t, err)
		must(t, rec.Append(items...))
		must(t, rec.Persist())
		must(t, rec.Close())
	}
	said := func(r approval.Request) rollout.Item {
		return rollout.ApprovalResolved("1", "", "call_1", r, approval.Answer{Decision: approval.Approved, By: approval.ByUser})
	}
	script := func(code string) rollout.Item {
		return rollout.Item{Type: rollout.ResponseItemLine, Payload: codexapi.Item{Type: "custom_tool_call", Name: "exec", CallID: "call_2", Input: code}}
	}
	put(said(approval.Request{Kind: approval.Command, Text: "make test", Dir: "/w", Home: "/w"}), said(approval.Request{Kind: approval.Command, Text: "make lint", Dir: "/v/web", Home: "/v"}), script("await tools.exec_command({cmd: 'make ship'})"))
	put(said(approval.Request{Kind: approval.Patch, Text: "a.txt", Home: "/w"}))
	put(script("text(1 + 1)"))
	put(script("await tools.exec_command({cmd: 'make ship'})"))
	p, err := rulereview.Read(dir)
	must(t, err)
	var got []string
	for _, s := range p.Sessions {
		got = append(got, fmt.Sprint(s.ID, s.Homes, s.Silent))
	}
	if want := []string{"s-1[/w /v] false", "s-2[/w] false", "s-3[/w] false", "s-4[/w] true"}; !slices.Equal(got, want) || len(p.Lines) != 2 {
		t.Errorf("%q, want %q; %d commands", got, want, len(p.Lines))
	}
}

// What is not there, or cannot be read, is said, and the rest is read.
func TestReadLeftOut(t *testing.T) {
	w := world(t)
	if p := past(t, w); len(p.Lines)+len(p.Sessions) > 0 {
		t.Errorf("%+v", p)
	}
	s := w.Open("")
	s.Run("make test", reviewtest.Yes)
	s.End()
	y := w.Open("")
	y.Yolo = true
	y.Run("make test", "")
	y.End()
	q := w.Open("")
	q.Turn()
	q.End()
	files, err := rollout.AllFiles(w.Store.Dir())
	must(t, err)
	must(t, os.WriteFile(files[len(files)-1]+rollout.CompressedExt, []byte("not that"), 0o600)) // the .jsonl is there too: that one is read
	bad := filepath.Join(filepath.Dir(files[0]), "rollout-2026-10-05T08-00-00-0198a000-0000-7000-8000-000000000001.jsonl")
	must(t, os.WriteFile(bad, []byte("{}\n"), 0o600))
	p, err := rulereview.Read(w.Store.Dir())
	must(t, err)
	if !slices.Equal(p.Unread, []string{bad}) || len(p.Lines) != 1 || len(p.Sessions) != 3 {
		t.Errorf("%+v", p)
	}
	for _, one := range p.Sessions {
		if one.Silent != (one.ID == y.ID) {
			t.Errorf("%+v", one)
		}
	}
	must(t, os.Remove(bad))
	w.Compress()
	if p := past(t, w); len(p.Lines) != 1 || len(p.Sessions) != 3 {
		t.Errorf("compressed: %+v", p)
	}
}
