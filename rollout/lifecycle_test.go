package rollout

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLifecycleLock: forks hold it together; Delete, alone. One that
// waits takes it as soon as it is let go of, and gives up after
// lifecycleWait.
func TestLifecycleLock(t *testing.T) {
	dir := t.TempDir()
	defer func(d time.Duration) { lifecycleWait = d }(lifecycleWait)
	lifecycleWait = 200 * time.Millisecond
	a, err := HoldLifecycle(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := HoldLifecycle(dir, false)
	if err != nil {
		t.Fatalf("a second fork, while one holds it: %v", err)
	}
	start := time.Now()
	if _, err := HoldLifecycle(dir, true); err == nil || !strings.Contains(err.Error(), "timed out waiting for the lifecycle lock") {
		t.Fatalf("Delete, while forks hold it: %v, want a timeout", err)
	}
	if d := time.Since(start); d < lifecycleWait {
		t.Errorf("gave up after %v, before lifecycleWait", d)
	}
	a.Release()
	time.AfterFunc(100*time.Millisecond, b.Release)
	x, err := HoldLifecycle(dir, true)
	if err != nil {
		t.Fatalf("Delete, once the forks let go: %v", err)
	}
	if _, err := HoldLifecycle(dir, false); err == nil {
		t.Fatal("a fork, while Delete holds it: taken")
	}
	x.Release()
	x.Release() // again: nothing
	if c, err := HoldLifecycle(dir, false); err != nil {
		t.Fatalf("a fork, once Delete let go: %v", err)
	} else {
		c.Release()
	}
}

// TestReferences: the forks that point at a session, in the sessions
// folder and in the archived one, compressed or not; not those that copy
// its lines, nor those that point at another.
func TestReferences(t *testing.T) {
	dir := t.TempDir()
	parent := written(t, dir, meta(), message("one"))
	p, err := Load(parent)
	if err != nil {
		t.Fatal(err)
	}
	base := After(p.Lines[1])
	idN := func(n int) string { return "019b4a2e-0000-7000-8000-00000000001" + string(rune('0'+n)) }
	forked(t, dir, idN(1), base) // points at it
	archived := forked(t, dir, idN(2), base)
	moved, _, err := Move(archived, ArchivedDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	week := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(moved, week, week); err != nil {
		t.Fatal(err)
	}
	if rep, err := Compress(context.Background(), ArchivedDir(dir), CompressOptions{}); err != nil || rep.Compressed != 1 {
		t.Fatalf("Compress: %+v, %v", rep, err)
	}
	c := meta()
	c.ID, c.ForkedFromID = idN(3), meta().ID // copies: points at nothing
	written(t, dir, c, message("one"))
	otherBase := base
	otherBase.ThreadID = idN(1)
	forked(t, dir, idN(5), otherBase) // points at the first fork

	refs, err := References(dir, meta().ID)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(refs)
	if want := []string{idN(1), idN(2)}; !slices.Equal(refs, want) {
		t.Errorf("References = %q, want %q", refs, want)
	}
	if refs, err := References(dir, idN(1)); err != nil || !slices.Equal(refs, []string{idN(5)}) {
		t.Errorf("References of the first fork = %q, %v, want %q", refs, err, idN(5))
	}
}
