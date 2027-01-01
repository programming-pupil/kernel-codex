//go:build unix

package rollout

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	idA = "019b4a2e-0000-7000-8000-00000000000a"
	idB = "019b4a2e-0000-7000-8000-00000000000b"
	idC = "019b4a2e-0000-7000-8000-00000000000c"
)

func lock(t *testing.T, dir, id string) *WriterLock {
	t.Helper()
	l, err := Lock(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Release)
	return l
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestLock: one writer for each session: a second Lock of the same
// session is refused at once, another session's is not; once Release
// lets go, the next Lock takes it, and the lock file is gone.
func TestLock(t *testing.T) {
	dir := t.TempDir()
	a := lock(t, dir, idA)
	_, err := Lock(dir, idA)
	if !errors.Is(err, ErrLocked) || err.Error() != "thread "+idA+" already has an active writer" {
		t.Fatalf("second Lock: %v, want ErrLocked", err)
	}
	lock(t, dir, idB)
	a.Release()
	a.Release() // again: nothing
	if exists(filepath.Join(dir, idA+".lock")) {
		t.Error("the lock file is still there after Release")
	}
	lock(t, dir, idA)
	if _, err := Lock(dir, "../x"); err == nil {
		t.Error("Lock of no session id: no error")
	}
}

// TestReleaseWithACopy: a process that is being started has a copy of the open files, the lock
// file's too, until it runs its program. Once let go of, the lock is free all the same.
func TestReleaseWithACopy(t *testing.T) {
	dir := t.TempDir()
	a := lock(t, dir, idA)
	copied, err := syscall.Dup(int(a.f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Close(copied) }()
	c, err := os.Open(filepath.Join(dir, coordinationFile)) // another session takes its lock: the file stays
	if err != nil {
		t.Fatal(err)
	}
	defer letGo(c)
	if ok, err := tryLock(c, false); !ok || err != nil {
		t.Fatal(ok, err)
	}
	a.Release()
	if !exists(filepath.Join(dir, idA+".lock")) {
		t.Fatal("the lock file is gone: this tests nothing")
	}
	lock(t, dir, idA)
}

// holdFile locks path, as another process that holds it would: flock on
// a file of its own.
func holdFile(t *testing.T, path string, exclusive bool) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := tryLock(f, exclusive); !ok || err != nil {
		t.Fatalf("tryLock %s: %v, %v", path, ok, err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// TestLockSweeps: the first Lock in a folder removes the lock files no
// one holds, left by a process that died before it removed its own; one
// that is held stays.
func TestLockSweeps(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, idA+".lock")
	if err := os.WriteFile(stale, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(dir, idB+".lock")
	holdFile(t, held, true)
	lock(t, dir, idC)
	if exists(stale) {
		t.Error("the stale lock file is still there")
	}
	if !exists(held) {
		t.Error("the held lock file was removed")
	}
}

// TestReleaseWhileCoordinating: someone is taking a lock right now (holds
// the coordination lock): Release lets go, but leaves the file, which it
// may not remove now. The next Lock takes it all the same.
func TestReleaseWhileCoordinating(t *testing.T) {
	dir := t.TempDir()
	a := lock(t, dir, idA)
	c := holdFile(t, filepath.Join(dir, coordinationFile), false)
	a.Release()
	if !exists(filepath.Join(dir, idA+".lock")) {
		t.Error("Release removed the lock file while someone coordinated")
	}
	_ = c.Close()
	lock(t, dir, idA)
}

// TestLockWaitsForCoordination: someone holds the coordination lock
// exclusively, sweeping: Lock waits for it, and gives up after
// coordinationWait.
func TestLockWaitsForCoordination(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	holdFile(t, filepath.Join(dir, coordinationFile), true)
	defer func(d time.Duration) { coordinationWait = d }(coordinationWait)
	coordinationWait = 200 * time.Millisecond
	start := time.Now()
	_, err := Lock(dir, idA)
	if err == nil || !strings.Contains(err.Error(), "timed out waiting for the writer coordination lock") {
		t.Fatalf("Lock: %v, want a timeout", err)
	}
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Errorf("gave up after %v, before coordinationWait", d)
	}
}

// TestRecorderLocks: a new session's Recorder takes the lock as it makes
// the file, not before; Close lets go.
func TestRecorderLocks(t *testing.T) {
	dir, locks := t.TempDir(), t.TempDir()
	r, err := New(dir, meta(), Options{Now: clock(), LockDir: locks})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Append(message("waits")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(locks); len(entries) != 0 {
		t.Errorf("before Persist: %d entries in the lock folder", len(entries))
	}
	if err := r.Persist(); err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(locks, meta().ID); !errors.Is(err, ErrLocked) {
		t.Errorf("Lock while the Recorder writes: %v, want ErrLocked", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	lock(t, locks, meta().ID)
}

// TestRecorderLockHeld: the session's lock is held by another writer as
// the Recorder makes the file: it writes nothing, and says why; the lines
// wait. Once the other lets go, the next write makes the file.
func TestRecorderLockHeld(t *testing.T) {
	dir, locks := t.TempDir(), t.TempDir()
	other := lock(t, locks, meta().ID)
	r, err := New(dir, meta(), Options{Now: clock(), LockDir: locks})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Append(message("one")); err != nil {
		t.Fatal(err)
	}
	if err := r.Persist(); !errors.Is(err, ErrLocked) {
		t.Fatalf("Persist: %v, want ErrLocked", err)
	}
	if exists(r.Path()) {
		t.Fatal("the file was made without the lock")
	}
	other.Release()
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := len(lines(t, r.Path())); got != 2 {
		t.Errorf("%d lines, want 2: the first line and the one that waited", got)
	}
}

// TestOpen: Open holds the lock while it reads, and after: a second Open
// is refused. Resume hands it to the Recorder, whose Close lets go;
// Release lets go of a Saved no Recorder took over.
func TestOpen(t *testing.T) {
	dir, locks := t.TempDir(), t.TempDir()
	path := written(t, dir, meta(), message("hi"))
	s, err := Open(path, locks)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, locks); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Open: %v, want ErrLocked", err)
	}
	r, err := Resume(s, Options{Now: clock()})
	if err != nil {
		t.Fatal(err)
	}
	s.Release() // the Recorder's: nothing
	if _, err := Open(path, locks); !errors.Is(err, ErrLocked) {
		t.Fatalf("Open while the Recorder writes: %v, want ErrLocked", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, locks)
	if err != nil {
		t.Fatal(err)
	}
	s.Release()
	if s, err = Open(path, locks); err != nil {
		t.Fatal(err)
	}
	s.Release()
}

// TestOpenRefuses: a file whose name says no session, or another session
// than its first line: nothing is read, and the lock is let go of.
func TestOpenRefuses(t *testing.T) {
	dir, locks := t.TempDir(), t.TempDir()
	path := written(t, dir, meta(), message("hi"))
	renamed := filepath.Join(filepath.Dir(path), "rollout-2026-12-23T16-00-00-"+idB+".jsonl")
	if err := os.Rename(path, renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(renamed, locks); err == nil || !strings.Contains(err.Error(), "first line says") {
		t.Fatalf("Open: %v", err)
	}
	lock(t, locks, idB) // let go of
	if _, err := Open(filepath.Join(dir, "notes.jsonl"), locks); err == nil {
		t.Error("Open of no session's file: no error")
	}
}

// TestLockAcrossProcesses: another process holds the lock: Open is
// refused. Killed with kill -9, it lets go with its files: the session
// can be opened at once.
func TestLockAcrossProcesses(t *testing.T) {
	dir, locks := t.TempDir(), t.TempDir()
	path := written(t, dir, meta(), message("hi"))
	cmd := exec.Command(os.Args[0], "-test.run=^TestHoldLockHelper$")
	cmd.Env = append(os.Environ(), "ROLLOUT_HOLD_LOCK="+path, "ROLLOUT_LOCK_DIR="+locks)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("helper said %q, %v", line, err)
	}
	if _, err := Open(path, locks); !errors.Is(err, ErrLocked) {
		t.Fatalf("Open while another process holds it: %v, want ErrLocked", err)
	}
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	s, err := Open(path, locks)
	if err != nil {
		t.Fatalf("Open after kill -9: %v", err)
	}
	s.Release()
}

// TestHoldLockHelper is the other process of TestLockAcrossProcesses: it
// opens the session, says so, and waits to be killed.
func TestHoldLockHelper(t *testing.T) {
	path := os.Getenv("ROLLOUT_HOLD_LOCK")
	if path == "" {
		t.Skip("run by TestLockAcrossProcesses")
	}
	if _, err := Open(path, os.Getenv("ROLLOUT_LOCK_DIR")); err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("locked\n")
	time.Sleep(time.Minute)
}
