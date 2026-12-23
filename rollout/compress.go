package rollout

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Lesson 43: a session not written to for a week is cold: no one is
// likely to go on with it soon, and its file, JSON lines that repeat the
// same keys, shrinks to a fraction compressed. So a maintenance job
// replaces each cold file with its compressed copy:
//
//	rollout-2026-12-16T16-00-00-<id>.jsonl  →  rollout-…-<id>.jsonl.gz
//
// and from then on whoever reads the session reads through it: Load,
// Find, Latest and the index of the sessions (Lesson 42) see the same
// lines either way. Whoever writes on puts the file back first: a
// session resumed takes its writer lock, decompresses its file back to
// .jsonl, and appends there (Recorder.open). The .jsonl name stays the
// session's name: the index keeps it, and a reader asks which of the two
// is there now (Resolve).
//
// Codex does this with zstd (rollout/src/compression.rs, .jsonl.zst),
// behind a feature of its own, local_thread_store_compression, under
// development and off by default. kcodex does it with gzip, which Go's
// standard library has: zstd compresses JSON smaller, and faster.
//
// Replacing a file someone may be reading, or about to write, is the
// hard part. Compress writes the copy beside the file and checks it,
// without holding up anyone; then, for the moment it takes to swap the
// two, it holds off writers: it takes the coordination lock of the writer
// locks (Lesson 39) exclusively, so that no writer can take a session's
// lock meanwhile, and makes sure no writer holds this one's. Before and
// after the swap it checks that the file is as it was when it began: a
// writer between the checks would leave it changed, and the copy is
// dropped. Codex's steps are the same (compress_rollout_if_cold_blocking:
// try_acquire_for_publication, same_file_state).

// CompressedExt ends the name of a compressed session file: the name of
// the file it replaces, and .gz.
const CompressedExt = ".gz"

// ColdAge is how long a file has not been written to before it is cold:
// Codex's MIN_ROLLOUT_AGE, seven days.
const ColdAge = 7 * 24 * time.Hour

// PlainPath is the .jsonl path of a session's file, path that one or its
// compressed copy: the name the session goes by.
func PlainPath(path string) string {
	return strings.TrimSuffix(path, CompressedExt)
}

// Resolve is the file that holds path's session now, path its .jsonl
// path or its compressed copy's: the .jsonl if it is there, else the
// .jsonl.gz, with compressed set. Neither is there: an error, fs.ErrNotExist.
// A file in the middle of being swapped is found: the new one is in place
// before the old one goes, and Resolve looks again, a few times, 50ms
// apart, if it found neither. Codex's open_rollout_line_reader looks again
// the same way: "If the requested path disappears during a representation
// transition, this briefly retries resolution so callers do not need to
// know which representation is on disk."
func Resolve(path string) (file string, compressed bool, err error) {
	plain := PlainPath(path)
	for try := 0; ; try++ {
		if _, err := os.Stat(plain); err == nil {
			return plain, false, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
		if _, err := os.Stat(plain + CompressedExt); err == nil {
			return plain + CompressedExt, true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
		if try == resolveTries-1 {
			return "", false, &fs.PathError{Op: "open", Path: plain, Err: fs.ErrNotExist}
		}
		if resolveMissed != nil {
			resolveMissed(plain)
		}
		time.Sleep(resolveWait)
	}
}

// Stat is the file of path's session, as Resolve, but it looks once: a
// file in the middle of being swapped may be found nowhere. For a caller
// that looks again before it concludes the session is gone.
func Stat(path string) (info fs.FileInfo, compressed bool, err error) {
	plain := PlainPath(path)
	if info, err = os.Stat(plain); !errors.Is(err, fs.ErrNotExist) {
		return info, false, err
	}
	info, err = os.Stat(plain + CompressedExt)
	return info, err == nil, err
}

// How many times Resolve looks, and how long between: Codex's
// MAX_NOT_FOUND_RETRIES and OPEN_ROLLOUT_LINE_READER_RETRY_DELAY.
var (
	resolveTries = 3
	resolveWait  = 50 * time.Millisecond
	// resolveMissed, if set, is called each time Resolve found neither
	// file, before it waits. Tests only: a file comes in there.
	resolveMissed func(path string)
)

// Reader reads the lines of a session's file, compressed or not, as they
// were written: what OpenRead opens.
type Reader struct {
	io.Reader
	// File is the file read: the .jsonl, or its .jsonl.gz.
	File *os.File
	// Compressed says which.
	Compressed bool
	gz         *gzip.Reader
}

// Close closes the file.
func (r *Reader) Close() error {
	if r.gz != nil {
		_ = r.gz.Close()
	}
	return r.File.Close()
}

// OpenRead opens path's session file to read it, whichever of the two is
// there (Resolve): a compressed one is decompressed as it is read. A file
// swapped between Resolve and its opening is looked for again.
func OpenRead(path string) (*Reader, error) {
	for try := 0; ; try++ {
		file, compressed, err := Resolve(path)
		if err != nil {
			return nil, err
		}
		f, err := os.Open(file)
		if errors.Is(err, fs.ErrNotExist) && try < resolveTries {
			continue // swapped since Resolve: look again
		}
		if err != nil {
			return nil, err
		}
		if !compressed {
			return &Reader{Reader: f, File: f}, nil
		}
		gz, err := gzip.NewReader(bufio.NewReader(f))
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("rollout: %s: %w", file, err)
		}
		return &Reader{Reader: gz, File: f, Compressed: true, gz: gz}, nil
	}
}

// decompress puts path's session back in its .jsonl file, if only its
// compressed copy is there, before anything is appended: the caller holds
// the session's writer lock. The copy is decompressed into a file beside
// it, which gets its time of last change, then linked in under the
// .jsonl name, which it takes only if no file has it; then the copy goes.
// The session looks as cold as it was until something is appended to it.
// Codex puts a file back the same way, holding the writer lock
// (materialize_rollout_for_append).
func decompress(path string) error {
	plain := PlainPath(path)
	if _, err := os.Stat(plain); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err // there already, or no telling
	}
	gzPath := plain + CompressedExt
	in, err := os.Open(gzPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // a new session: no file yet
	}
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(plain), ".rollout-decompress-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone once linked in, or if anything failed
	err = func() error {
		defer tmp.Close()
		gz, err := gzip.NewReader(bufio.NewReader(in))
		if err != nil {
			return err
		}
		if _, err := io.Copy(tmp, gz); err != nil {
			return err
		}
		return tmp.Sync()
	}()
	if err == nil {
		err = os.Chtimes(tmp.Name(), time.Time{}, info.ModTime())
	}
	if err == nil {
		err = os.Link(tmp.Name(), plain) // only if no file is called that
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("rollout: decompress %s: %w", gzPath, err)
	}
	return os.Remove(gzPath)
}

// CompressOptions are Compress's settings.
type CompressOptions struct {
	// MinAge is how long a file has not been written to before it is
	// compressed: 0, ColdAge.
	MinAge time.Duration
	// Now tells the time: nil, time.Now.
	Now func() time.Time
	// beforeSwap, if set, is called once a copy is made and checked,
	// before the swap. Tests only: a writer comes in there.
	beforeSwap func(path string)
}

// CompressReport says what Compress did, file by file.
type CompressReport struct {
	// Compressed files were replaced by their compressed copy; Before and
	// After are their sizes, in bytes, all of them.
	Compressed    int
	Before, After int64
	// Busy files had a writer, and were left: the next run tries again.
	Busy int
	// Changed files were written to while they were being compressed,
	// and were left.
	Changed int
	// Failed files could not be compressed: Errors says why.
	Failed int
	Errors []error
}

// ErrMaintenance: another job that replaces session files is running in
// the same kcodex home.
var ErrMaintenance = errors.New("rollout: maintenance is already running")

// MaintenanceLockFile is the lock held by whoever replaces session files
// in a kcodex home, in its .tmp folder: Codex's rollout-maintenance.lock.
const MaintenanceLockFile = "rollout-maintenance.lock"

// Maintain runs job holding the maintenance lock of the kcodex home whose
// sessions folder is sessionsDir: held by another job, in this process or
// another, it returns ErrMaintenance at once, and runs nothing. Each job
// that replaces whole session files takes it, so that two do not replace
// the same file at once. Compress is kcodex's only one; Codex's is one of
// two, the other its migration of old files to its paginated format
// (rollout/src/maintenance.rs: "Rollout compression and legacy rollout
// migration both publish by renaming a replacement over an existing
// rollout path. They must not do that at the same time for one Codex
// home").
func Maintain(sessionsDir string, job func() error) error {
	dir := filepath.Join(filepath.Dir(filepath.Clean(sessionsDir)), ".tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, MaintenanceLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() // lets go of the lock
	ok, err := tryLock(f, true)
	if err != nil {
		return err
	}
	if !ok {
		return ErrMaintenance
	}
	return job()
}

// Compress compresses the cold files of the sessions folder dir, holding
// the maintenance lock (Maintain): each .jsonl not written to for
// o.MinAge is replaced by its .jsonl.gz. A file a writer holds, or one
// written to meanwhile, is left as it is. Copies a run that died left
// behind are removed first. It stops between two files once ctx ends.
func Compress(ctx context.Context, dir string, o CompressOptions) (CompressReport, error) {
	if o.MinAge == 0 {
		o.MinAge = ColdAge
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	var rep CompressReport
	err := Maintain(dir, func() error {
		var files []string
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if path == dir && errors.Is(err, fs.ErrNotExist) {
					return filepath.SkipAll // no sessions yet
				}
				return err
			}
			switch name := d.Name(); {
			case d.IsDir():
			case strings.HasPrefix(name, ".rollout-compress-") && strings.HasSuffix(name, ".tmp"):
				_ = os.Remove(path) // a copy a run that died left: no run holds it
			case strings.HasSuffix(name, ".jsonl") && IDFromPath(path) != "":
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, path := range files {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			before, after, outcome, err := compressFile(path, LockDir(dir), o)
			switch {
			case err != nil:
				rep.Failed++
				rep.Errors = append(rep.Errors, fmt.Errorf("%s: %w", path, err))
			case outcome == compressed:
				rep.Compressed++
				rep.Before += before
				rep.After += after
			case outcome == busy:
				rep.Busy++
			case outcome == changed:
				rep.Changed++
			}
		}
		return nil
	})
	return rep, err
}

type outcome int

const (
	notCold outcome = iota
	compressed
	busy
	changed
)

// fileState is what Compress checks a file has not changed: its size,
// its time of last change, its permissions. Codex checks its ctime too,
// which an owner or ACL change moves.
type fileState struct {
	size int64
	mod  time.Time
	mode fs.FileMode
}

func stateOf(path string) (fileState, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileState{}, err
	}
	return fileState{info.Size(), info.ModTime(), info.Mode()}, nil
}

// same: the file at path is still as it was.
func same(path string, was fileState) bool {
	now, err := stateOf(path)
	return err == nil && now == was
}

// compressFile replaces path, if it is cold, by its compressed copy: the
// copy made and checked first, beside it; the swap with no writer of the
// session in, the file checked before and after.
func compressFile(path, lockDir string, o CompressOptions) (before, after int64, _ outcome, _ error) {
	was, err := stateOf(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, notCold, nil // gone since the walk
	}
	if err != nil {
		return 0, 0, notCold, err
	}
	if !was.mode.IsRegular() || o.Now().Sub(was.mod) < o.MinAge {
		return 0, 0, notCold, nil
	}
	gzPath := path + CompressedExt
	if _, err := os.Stat(gzPath); err == nil {
		return 0, 0, notCold, nil // a copy is there already: the .jsonl is read first
	}

	// The copy, beside the file: made and checked holding up no one.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rollout-compress-*.tmp")
	if err != nil {
		return 0, 0, notCold, err
	}
	defer os.Remove(tmp.Name()) // gone once linked in, or if anything failed
	if err := writeCompressed(tmp, path); err != nil {
		return 0, 0, notCold, err
	}
	if !same(path, was) {
		return 0, 0, changed, nil
	}
	if err := os.Chtimes(tmp.Name(), time.Time{}, was.mod); err != nil {
		return 0, 0, notCold, err
	}
	if err := checkCompressed(tmp.Name(), was.size); err != nil {
		return 0, 0, notCold, err
	}
	info, err := os.Stat(tmp.Name())
	if err != nil {
		return 0, 0, notCold, err
	}
	if o.beforeSwap != nil {
		o.beforeSwap(path)
	}

	// The swap: no writer may take the session's lock meanwhile, and none
	// holds it.
	release, ok, err := holdWriters(lockDir, IDFromPath(path))
	if err != nil {
		return 0, 0, notCold, err
	}
	if !ok {
		return 0, 0, busy, nil
	}
	defer release()
	if !same(path, was) {
		return 0, 0, changed, nil
	}
	if err := os.Link(tmp.Name(), gzPath); err != nil { // only if no file is called that
		if errors.Is(err, fs.ErrExist) {
			return 0, 0, notCold, nil
		}
		return 0, 0, notCold, err
	}
	if !same(path, was) {
		_ = os.Remove(gzPath)
		return 0, 0, changed, nil
	}
	if err := os.Remove(path); err != nil {
		return 0, 0, notCold, err
	}
	return was.size, info.Size(), compressed, nil
}

// writeCompressed writes the file at path, compressed, to tmp, and closes
// tmp, once all of it is on the disk.
func writeCompressed(tmp *os.File, path string) error {
	defer tmp.Close()
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	gz := gzip.NewWriter(tmp)
	if _, err := io.Copy(gz, in); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return tmp.Sync()
}

// checkCompressed reads the copy at path back, all of it: it must be
// gzip whose checksum holds, size bytes once decompressed.
func checkCompressed(path string, size int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return err
	}
	n, err := io.Copy(io.Discard, gz) // checks the CRC at the end
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("rollout: the compressed copy has %d bytes, the file %d", n, size)
	}
	return nil
}
