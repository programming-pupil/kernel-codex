package spill

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestWalk does what sessions do, in any order: outputs of all sizes come in
// piece by piece, some are told of early, some late, some never; the disk fails
// now and then; the process dies, and another goes on. After each step, what was
// announced is there and is what was said of it, nothing else is there, and it
// is no more than it may be.
func TestWalk(t *testing.T) {
	seeds := 60
	if testing.Short() {
		seeds = 10
	}
	for seed := range seeds {
		walk(t, uint64(seed))
	}
}

type walker struct {
	w    *File
	all  string
	at   int
	kept Kept // what was last said of it
}

func walk(t *testing.T, seed uint64) {
	r := rand.New(rand.NewPCG(92, seed))
	limits := Limits{Output: 200_000 + r.Int64N(200_000), Session: 500_000 + r.Int64N(1_000_000)}
	f := Open(filepath.Join(t.TempDir(), SubDir), id, nil, limits)
	failing := 0 // so many of the next writes fail
	hook := func(f *Folder) {
		f.write = func(h *os.File, p []byte) (int, error) {
			if failing > 0 {
				failing--
				n, _ := h.Write(p[:r.IntN(len(p)+1)])
				return n, syscall.EIO
			}
			return h.Write(p)
		}
	}
	hook(f)
	var live []*walker
	said := map[string]*walker{} // by path, all that was announced
	var steps []string
	check := func() {
		t.Helper()
		var sum int64
		es, err := os.ReadDir(f.Dir())
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		parts := 0
		for _, e := range es {
			info, err := e.Info()
			if err != nil {
				t.Fatal(err)
			}
			sum += info.Size()
			path := filepath.Join(f.Dir(), e.Name())
			if strings.HasSuffix(e.Name(), ".part") {
				parts++
			} else if said[path] == nil {
				t.Fatalf("seed %d: %s was never announced\n%s", seed, e.Name(), strings.Join(steps, "\n"))
			}
		}
		if parts > len(live) {
			t.Fatalf("seed %d: %d files nobody writes\n%s", seed, parts-len(live), strings.Join(steps, "\n"))
		}
		if sum > limits.Session || sum != f.used {
			t.Fatalf("seed %d: %d bytes on disk, %d counted, %d allowed\n%s", seed, sum, f.used, limits.Session, strings.Join(steps, "\n"))
		}
		for path, a := range said {
			b, err := os.ReadFile(path)
			if err != nil || int64(len(b)) < a.kept.Bytes || int64(len(b)) > limits.Output || !strings.HasPrefix(a.all, string(b)) {
				t.Fatalf("seed %d: %s: %v, %d bytes, said to be %+v\n%s", seed, path, err, len(b), a.kept, strings.Join(steps, "\n"))
			}
			if a.kept.Whole() && !strings.HasPrefix(string(b), a.all[:a.kept.Of]) {
				t.Fatalf("seed %d: %s is not the whole it was said to be", seed, path)
			}
		}
	}
	keep := func(a *walker) {
		a.kept = a.w.Keep()
		if a.kept.Path != "" {
			said[a.kept.Path] = a
		}
	}
	for range 80 {
		var what string
		switch n := r.IntN(12); {
		case n < 3 || len(live) == 0:
			size := []int{r.IntN(300), r.IntN(small * 2), r.IntN(500_000)}[r.IntN(3)]
			a := &walker{w: f.New(), all: strings.Repeat(fmt.Sprintf("%d 订单🙂 %d\n", len(steps), r.IntN(1000)), size/15+1)}
			live, what = append(live, a), fmt.Sprintf("an output of %d bytes begins", len(a.all))
		case n < 8:
			a := live[r.IntN(len(live))]
			m := min(len(a.all)-a.at, 1+r.IntN(80_000))
			_, _ = a.w.Write([]byte(a.all[a.at : a.at+m]))
			a.at += m
			what = fmt.Sprintf("%d more bytes of one", m)
		case n < 9:
			keep(live[r.IntN(len(live))])
			what = "one is told of"
		case n < 10:
			i := r.IntN(len(live))
			a := live[i]
			a.w.Close()
			if r.IntN(3) > 0 {
				keep(a)
			}
			a.w.Drop()
			live, what = append(live[:i], live[i+1:]...), "one is over"
		case n < 11:
			failing = 1 + r.IntN(2)
			what = "the disk will fail"
		default: // killed: nobody closes anything
			f = Open(f.base, id, nil, limits)
			hook(f)
			live, what = nil, "the process dies, another goes on"
		}
		steps = append(steps, what)
		check()
	}
}
