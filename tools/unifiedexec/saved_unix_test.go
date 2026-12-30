//go:build unix

package unifiedexec

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
)

// A real command that writes 6 MB: all of it is in the file, and no more in
// memory than before.
func TestRealBigOutputIsSaved(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	m := realManager(t)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	out, err := m.Run(t.Context(), Command{Line: "yes 0123456789abcdef | head -n 360000; echo end", Dir: t.TempDir(), Log: folder.New()}, 30*time.Second)
	if err != nil || out.SessionID != 0 {
		t.Fatal(out.SessionID, err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if grown := int64(after.HeapAlloc) - int64(before.HeapAlloc); grown > 4<<20 {
		t.Errorf("%d bytes more are held", grown)
	}
	s := report(out)
	want := "All of it (360,001 lines, 6,120,004 bytes) is in " + filepath.Join(folder.Dir(), "1.txt")
	if !strings.Contains(s, "\n"+want) {
		t.Errorf("%s", s[max(0, len(s)-400):])
	}
	b, err := os.ReadFile(filepath.Join(folder.Dir(), "1.txt"))
	if err != nil || string(b) != strings.Repeat("0123456789abcdef\n", 360_000)+"end\n" {
		t.Errorf("%v, %d bytes", err, len(b))
	}
}

// One that does not stop by itself: the file has a megabyte, says so, and the
// command is none the wiser: it runs on.
func TestRealEndlessOutput(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{Output: 1 << 20})
	m := realManager(t)
	// It ends by itself all the same, should the test not end it.
	out, err := m.Run(t.Context(), Command{Line: "for i in $(seq 1 300); do yes too-much | head -n 30000; sleep 0.1; done", Dir: t.TempDir(), Log: folder.New()}, 1500*time.Millisecond)
	if err != nil || out.SessionID == 0 {
		t.Fatal(out.SessionID, err)
	}
	if s := report(out); !strings.Contains(s, "\nOnly the start of it (116,509 lines, 1,048,576 bytes) is in ") ||
		!strings.Contains(s, "no more than 1 MiB of an output is saved") {
		t.Errorf("%s", s[max(0, len(s)-400):])
	}
	m.Close()
	info, err := os.Stat(filepath.Join(folder.Dir(), "1.txt"))
	if err != nil || info.Size() > 1<<20 {
		t.Errorf("%v, %v", info, err)
	}
}

// What the user runs: Cut says where all of it is, and Done leaves nothing if it
// did not.
func TestCaptureIsSaved(t *testing.T) {
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	for i, n := range []int{3, 40_000} {
		c := NewCapture()
		c.Save(folder.New(), spill.ByShell)
		for from := 1; from <= n; from += 1000 {
			_, _ = c.Write([]byte(rows(from, min(n, from+999))))
		}
		s := c.Cut("exit 1\n", excerpt.InTokens(2000))
		if said := strings.Contains(s, "All of it (40,000 lines, "); said != (i == 1) {
			t.Errorf("%d lines: %s", n, s[max(0, len(s)-300):])
		}
		if again := c.Cut("exit 1\n", excerpt.InTokens(2000)); again != s {
			t.Error("asked again, it says something else")
		}
		if !excerpt.Fits(s, excerpt.Gate(excerpt.InTokens(2000))) {
			t.Errorf("%d tokens", excerpt.Tokens(s))
		}
		c.Done()
		if got := files(t, folder); len(got) != i {
			t.Errorf("%d lines: %v", n, got)
		}
	}
	b, err := os.ReadFile(filepath.Join(folder.Dir(), "1.txt"))
	if err != nil || string(b) != rows(1, 40_000) {
		t.Errorf("%v, %d bytes", err, len(b))
	}
}
