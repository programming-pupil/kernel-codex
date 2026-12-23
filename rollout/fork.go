package rollout

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
)

// Lesson 45: a session forked from another starts with the other's
// history. Its file can copy those lines, or point at them: the other
// file is only ever appended to, so its first bytes, up to a point, stay
// what they are. A fork's first line then says where that point is
// (SessionMeta.HistoryBase): which file, the number of the first line it
// leaves out, the byte offset where that line starts. Reading the fork
// back is reading the other file up to there, then the fork's own. Its
// own lines number on from there: the history, read whole, is numbered
// 0, 1, 2, ... with no gap and no line twice. Codex's paginated threads
// fork this way (thread-store's local/paginated_fork.rs).
//
// The other file may be a fork too: LoadHistory goes up the chain, file
// by file, then reads them from the oldest one down. Codex's
// RolloutLineage, its segments ordered "from oldest to newest".

// HistoryPosition is a point in a session's file: the end of what a fork
// takes of it. Codex's HistoryPosition, its names: thread_id is the id of
// the file, which is its session's for its first file; Codex's words,
// "treat its value as a rollout_id": a later file has an id of its own
// (Lesson 46, FileIDFromPath).
type HistoryPosition struct {
	ThreadID string `json:"thread_id"`
	// EndOrdinalExclusive is the number of the first line left out.
	EndOrdinalExclusive uint64 `json:"end_ordinal_exclusive"`
	// EndByteOffset is where that line starts: just past the last line
	// taken.
	EndByteOffset uint64 `json:"end_byte_offset"`
}

// After is the position just past l, a line read back (Load,
// LoadHistory): a fork that takes l and all before it.
func After(l Line) HistoryPosition {
	return HistoryPosition{ThreadID: l.File, EndOrdinalExclusive: l.Ordinal + 1, EndByteOffset: l.End}
}

// ErrBroken: a fork's history cannot be read back as its first line says:
// the file it was forked from is not there, is shorter than what was
// taken, or numbers its lines otherwise.
var ErrBroken = errors.New("rollout: broken fork history")

// LoadHistory reads the file at path back, as Load does; and if it is a
// fork's that points at another file (HistoryBase), that file first, up
// to there, and so on up the chain. The lines come oldest first; the
// first Inherited of them are from the other files. The other files are
// looked for in dir, the sessions folder, and in the archived one beside
// it, by their file ids (FindFile, Lesson 46): a fork can outlive its
// source's being archived.
//
// A chain that comes back to a file it went through, a file that is not
// there, one shorter than the point, one whose line before the point is
// not the one numbered just before it: each is an ErrBroken. Codex
// refuses the same: "cycle detected", "missing source rollout".
func LoadHistory(path, dir string) (*Saved, error) {
	s, err := Load(path)
	if err != nil {
		return nil, err
	}
	return s, s.inherit(dir)
}

// OpenHistory takes the writer lock of the session whose file is at path,
// as Open does, then reads it back as LoadHistory does.
func OpenHistory(path, lockDir, dir string) (*Saved, error) {
	s, err := Open(path, lockDir)
	if err != nil {
		return nil, err
	}
	if err := s.inherit(dir); err != nil {
		s.Release()
		return nil, err
	}
	return s, nil
}

// inherit puts before s's lines those of the files it was forked from,
// each up to where the next one took it.
func (s *Saved) inherit(dir string) error {
	seen := map[string]bool{FileIDFromPath(s.Path): true}
	var parts [][]Line // newest first
	first, base := s.Lines, s.Meta.HistoryBase
	for base != nil {
		if len(first) == 0 || first[0].Ordinal != base.EndOrdinalExclusive {
			return fmt.Errorf("%w: a file forked from %s at line %d does not start there", ErrBroken, base.ThreadID, base.EndOrdinalExclusive)
		}
		if seen[base.ThreadID] {
			return fmt.Errorf("%w: cycle detected at %s", ErrBroken, base.ThreadID)
		}
		seen[base.ThreadID] = true
		path, err := FindFile(dir, base.ThreadID) // by the file's id (Lesson 46)
		if err != nil {
			return err
		}
		if path == "" {
			return fmt.Errorf("%w: forked from %s, whose file is not there", ErrBroken, base.ThreadID)
		}
		part, err := readPrefix(path, *base)
		if err != nil {
			return err
		}
		parts = append(parts, part.Lines)
		first, base = part.Lines, part.Meta.HistoryBase
	}
	if len(parts) == 0 {
		return nil
	}
	slices.Reverse(parts)
	lines := slices.Concat(parts...)
	s.Inherited = len(lines)
	s.Lines = append(lines, s.Lines...)
	return nil
}

// readPrefix reads the file at path up to pos, which must end a line,
// the line numbered just before pos's.
func readPrefix(path string, pos HistoryPosition) (*Saved, error) {
	f, err := OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := &Saved{Path: PlainPath(path)}
	n, err := s.read(io.LimitReader(f, int64(pos.EndByteOffset)), pos.ThreadID)
	if err != nil {
		return nil, err
	}
	if err := s.check(path); err != nil {
		return nil, err
	}
	switch last := len(s.Lines) - 1; {
	case FileIDFromPath(path) != pos.ThreadID:
		err = fmt.Errorf("%w: %s is not the file %s", ErrBroken, path, pos.ThreadID)
	case n < pos.EndByteOffset:
		err = fmt.Errorf("%w: %s is %d bytes, the fork took %d", ErrBroken, path, n, pos.EndByteOffset)
	case s.Lines[last].End != pos.EndByteOffset || s.Lines[last].Ordinal+1 != pos.EndOrdinalExclusive:
		err = fmt.Errorf("%w: in %s, the line before byte %d is not line %d", ErrBroken, path, pos.EndByteOffset, pos.EndOrdinalExclusive-1)
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// ReadMeta reads only the first line of the file at path: whose session
// it is, and whether it was forked (Lesson 45).
func ReadMeta(path string) (SessionMeta, error) {
	s, err := readFirst(path)
	if err != nil {
		return SessionMeta{}, err
	}
	return s.Meta, nil
}

// Inherited reads only the history the fork's file at path points at
// (HistoryBase): the lines of the files up the chain, oldest first, none
// of its own; none if it points at none. The index of the sessions
// titles a fork by them (state).
func Inherited(path, dir string) ([]Line, error) {
	s, err := readFirst(path)
	if err != nil {
		return nil, err
	}
	if err := s.inherit(dir); err != nil {
		return nil, err
	}
	return s.Lines[:s.Inherited], nil
}

// readFirst reads the first line of the file at path, which must be a
// session_meta.
func readFirst(path string) (*Saved, error) {
	f, err := OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	s := &Saved{Path: PlainPath(path)}
	if _, err := s.read(bytes.NewReader(b), FileIDFromPath(path)); err != nil {
		return nil, err
	}
	if len(s.Lines) != 1 || s.Lines[0].Type != SessionMetaLine || s.Meta.ID == "" {
		return nil, fmt.Errorf("rollout: %s: no session_meta line first", path)
	}
	return s, nil
}

// FindAny is the file of session id in dir, the sessions folder, or else
// in the archived folder beside it: "" if in neither.
func FindAny(dir, id string) (string, error) {
	path, err := Find(dir, id)
	if err != nil || path != "" {
		return path, err
	}
	return FindArchived(dir, id)
}
