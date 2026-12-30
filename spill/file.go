package spill

import (
	"bytes"
	"os"
	"sync"
	"unicode/utf8"
)

// small is how much of an output is held in memory before it gets a file. Most
// commands write a few lines, and nobody wants a file of each.
const small = 64 << 10

// File is an output as it comes in, piece by piece, to be there whole when the
// model is given a part of it. It is a writer that never fails: an output that
// cannot be saved is one that is only cut, as it was before there were files,
// and no reason for anything else to go wrong.
//
// Close it once no more comes; Keep makes sure of the file, and says where it
// is; Drop goes last, and removes what nobody was told of. All of them are safe
// to call at the same time, and on a nil *File, which keeps nothing.
type File struct {
	folder *Folder

	mu    sync.Mutex
	early []byte   // what came before there was a file
	h     *os.File // the file, while it is written
	n     int      // its number; 0: there is none
	told  bool     // somebody knows its name
	over  bool     // closed: no more comes

	size  int64 // bytes in the file
	total int64 // bytes that came
	ends  int   // line ends in the file
	tail  bool  // something follows the last of them
	why   error // why no more goes into the file
}

// New is an output that is about to come in.
func (f *Folder) New() *File {
	if !f.saves() {
		return nil
	}
	return &File{folder: f}
}

// Kept is what there is of an output, for whoever is told of it.
type Kept struct {
	Path  string // the file; "": there is none
	Bytes int64  // in the file
	Lines int
	Of    int64 // how many bytes came; more than Bytes: the file has the start
	Why   error // why it has no more, or why there is none
}

// Whole says whether all that came is in the file.
func (k Kept) Whole() bool { return k.Path != "" && k.Bytes == k.Of }

// Write takes the next piece. It returns once the piece is in the file: on a
// slow disk whoever writes has to wait, as with > file.
func (w *File) Write(p []byte) (int, error) {
	if w == nil {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.over {
		return len(p), nil
	}
	w.total += int64(len(p))
	switch {
	case w.why != nil:
	case w.n == 0 && len(w.early)+len(p) <= small:
		w.early = append(w.early, p...)
	default:
		w.make()
		w.put(p)
	}
	return len(p), nil
}

// make makes the file, with what came so far.
func (w *File) make() {
	if w.n != 0 || w.why != nil {
		return
	}
	early := w.early
	w.early = nil
	w.h, w.n, w.why = w.folder.create()
	if w.why != nil {
		w.n = 0
		return
	}
	w.put(early)
}

// put writes p to the file, as much of it as may go in.
func (w *File) put(p []byte) {
	if w.why != nil || len(p) == 0 {
		return
	}
	room, why := w.folder.take(w.size, int64(len(p)))
	q := p[:room]
	if why != nil {
		for i := 1; i < utf8.UTFMax && len(q) > 0 && len(q) < len(p) && !utf8.RuneStart(p[len(q)]); i++ {
			q = q[:len(q)-1] // no half of a character at the end
		}
	}
	n, err := 0, error(nil)
	if len(q) > 0 {
		n, err = w.folder.write(w.h, q)
	}
	w.folder.give(room - int64(n))
	w.size += int64(n)
	w.ends += bytes.Count(q[:n], []byte("\n"))
	if n > 0 {
		w.tail = q[n-1] != '\n'
	}
	if err != nil {
		w.fail(err)
	} else if why != nil {
		w.why = why
		w.close()
	}
}

func (w *File) close() {
	if w.h != nil {
		h := w.h
		w.h = nil
		if err := h.Close(); err != nil { // some disks say only now that they are full
			w.fail(err)
		}
	}
}

// fail gives the file up, for err: a full disk, a folder that is gone. If
// nobody was told of it, it goes, and makes room; else it stays as it is, the
// start of the output.
func (w *File) fail(err error) {
	if w.why == nil {
		w.why = err
	}
	w.close()
	if !w.told {
		w.remove()
	}
}

func (w *File) remove() {
	if w.n == 0 {
		return
	}
	_ = w.folder.in(func(dir *os.Root) error { return dir.Remove(part(w.n)) })
	w.folder.give(w.size)
	w.n, w.size, w.ends, w.tail = 0, 0, 0, false
}

// Close says that no more comes.
func (w *File) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.over = true
	w.close()
}

// Keep makes the file if there is none, and says what it is called and what is
// in it, for the model to be told. More may come after: the file grows, and
// Keep says so when it is asked again.
func (w *File) Keep() Kept {
	if w == nil {
		return Kept{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.told {
		w.make()
		if w.over {
			w.close()
		}
		if w.n != 0 && w.size == 0 { // no room for a single byte
			w.close()
			w.remove()
		}
		if w.n != 0 {
			// The name goes over to the one that is announced. What is written
			// from now on goes to the same file: it has another name, that is all.
			if err := w.folder.in(func(dir *os.Root) error { return dir.Rename(part(w.n), saved(w.n)) }); err != nil {
				w.fail(err)
			} else {
				w.told = true
			}
		}
	}
	k := Kept{Bytes: w.size, Lines: w.ends, Of: w.total, Why: w.why}
	if w.tail {
		k.Lines++
	}
	if !w.told {
		return k
	}
	if err := w.folder.in(func(dir *os.Root) error { _, err := dir.Lstat(saved(w.n)); return err }); err != nil {
		return Kept{Of: w.total, Why: err} // somebody has removed it since
	}
	k.Path = w.folder.path(w.n)
	return k
}

func (f *Folder) path(n int) string { return f.Dir() + string(os.PathSeparator) + saved(n) }

// Drop lets go of the output: no more is wanted of it. A file somebody was told
// of stays.
func (w *File) Drop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.over, w.early = true, nil
	w.close()
	if !w.told {
		w.remove()
	}
}
