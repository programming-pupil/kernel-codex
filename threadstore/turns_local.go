package threadstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// Turns reads a page of session id's turns from its file, and no more of
// it than the page: newest first, from the end of the file back, a chunk
// at a time; Asc, from the start of the page on. The cursor says where in
// the file the page starts, by offset: a page deep in a long session
// costs what the first one does.
//
// Only whole lines are read: a line a writer is in the middle of, at the
// end of the file, is left for the next read, as the index of the
// sessions leaves it (Lesson 42). A line that cannot be read is skipped,
// and counted.
//
// Codex pages from a database instead, its thread_history: each line of
// the file is projected into it as it is written, a row for each turn and
// each item, and a page is a query by ordinal. kcodex has no such
// database, and needs none to read a page: its files are only ever
// appended to, so an offset into one stays where it was.
func (l *Local) Turns(id string, p TurnsParams) (*TurnPage, error) {
	c, err := parseCursor(id, p)
	if err != nil {
		return nil, err
	}
	path, err := l.find(id)
	if err != nil {
		return nil, err
	}
	if meta, err := rollout.ReadMeta(path); err == nil && meta.HistoryBase != nil {
		// A fork that points at another file (Lesson 45): its turns start
		// in that one. It is read whole, the chain of files, and paged in
		// memory. Codex pages such a thread segment by segment, from its
		// database (thread_history's lineage).
		saved, err := rollout.LoadHistory(path, l.dir)
		if err != nil {
			return nil, err
		}
		return PageTurns(id, saved.Lines, p)
	}
	f, err := rollout.OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if f.Compressed {
		// A compressed file cannot be read from the middle: it is read
		// all, decompressed, and the page read from that. Its offsets are
		// those of the file it replaced, so a cursor is good either way.
		// Codex decompresses a compressed file once per call the same
		// way. Lesson 43.
		b, err := io.ReadAll(f)
		if err != nil {
			return nil, err
		}
		return pageFile(id, bytes.NewReader(b), int64(len(b)), c, p)
	}
	info, err := f.File.Stat()
	if err != nil {
		return nil, err
	}
	return pageFile(id, f.File, info.Size(), c, p)
}

// pageFile is a page of turns of session id, from r, size bytes of its
// file, at c (nil: the first page).
func pageFile(id string, r io.ReaderAt, size int64, c *cursor, p TurnsParams) (*TurnPage, error) {
	if c != nil {
		// The cursor must name a turn's start in this file: a line there,
		// a task_started, with its ordinal.
		l, err := lineAt(r, size, c.Offset)
		if _, ok := startOf(l); err != nil || !ok || l.Ordinal != c.Ordinal {
			return nil, fmt.Errorf("%w: no turn starts at line %d, offset %d", ErrInvalidCursor, c.Ordinal, c.Offset)
		}
	}
	if p.Asc {
		from := int64(0)
		if c != nil {
			from = c.Offset
		}
		return pageForward(id, r, size, from, p.limit())
	}
	end := size
	if c != nil {
		end = c.Offset
	}
	return pageBackward(id, r, end, p.limit())
}

// pageBackward reads turns back from end, newest first, until it has n,
// then on until it finds the start of one more: the page after starts
// there. It stops at the start of the file.
func pageBackward(id string, r io.ReaderAt, end int64, n int) (*TurnPage, error) {
	b := &backward{r: r, pos: end}
	page := &TurnPage{}
	var lines []rollout.Line // the turn being read, last line first
	var at int64             // the offset of the last line read
	for {
		raw, off, ok, err := b.prev()
		if err != nil {
			return nil, err
		}
		if !ok {
			return page, nil // the start of the file: what is left is no turn's
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		l, good := parseLine(raw)
		if !good {
			page.Skipped++
			continue
		}
		tid, start := startOf(l)
		if start && len(page.Turns) == n {
			// One more turn starts before the page: the next page's.
			page.Next = cursor{Thread: id, Ordinal: page.Turns[n-1].Lines[0].Ordinal, Offset: at}.String()
			return page, nil
		}
		lines = append(lines, l)
		if start {
			slices.Reverse(lines)
			page.Turns = append(page.Turns, turn(tid, lines))
			lines, at = nil, off
		}
	}
}

// pageForward reads turns on from from, until it has n, and the start of
// one more: the page after starts there. It stops at the last whole line.
func pageForward(id string, r io.ReaderAt, size, from int64, n int) (*TurnPage, error) {
	br := bufio.NewReader(io.NewSectionReader(r, from, size-from))
	page := &TurnPage{}
	var cur []rollout.Line // the turn being read; nil before the first
	var tid string
	off := from
	done := func() {
		if cur != nil {
			page.Turns = append(page.Turns, turn(tid, cur))
		}
	}
	for {
		raw, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			done() // raw, if any, is half a line: not read yet
			return page, nil
		}
		if err != nil {
			return nil, err
		}
		at := off
		off += int64(len(raw))
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		l, good := parseLine(raw)
		if !good {
			page.Skipped++
			continue
		}
		if id2, start := startOf(l); start {
			done()
			if len(page.Turns) == n {
				page.Next = cursor{Thread: id, Ordinal: l.Ordinal, Offset: at, Asc: true}.String()
				return page, nil
			}
			cur, tid = []rollout.Line{}, id2
		}
		if cur != nil { // the lines before the first turn are no turn's
			cur = append(cur, l)
		}
	}
}

// parseLine reads a line of a file: false if it is not one, as
// rollout.Load reads them.
func parseLine(raw []byte) (rollout.Line, bool) {
	var l rollout.Line
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &l) != nil || l.Type == "" || len(l.Payload) == 0 {
		return l, false
	}
	return l, true
}

// lineAt reads the whole line at offset off of r.
func lineAt(r io.ReaderAt, size, off int64) (rollout.Line, error) {
	if off < 0 || off >= size {
		return rollout.Line{}, io.ErrUnexpectedEOF
	}
	raw, err := bufio.NewReader(io.NewSectionReader(r, off, size-off)).ReadBytes('\n')
	if err != nil {
		return rollout.Line{}, err // no newline: not a whole line
	}
	l, ok := parseLine(raw)
	if !ok {
		return l, io.ErrUnexpectedEOF
	}
	return l, nil
}

// backward reads the whole lines of r before an offset, last first, a
// chunk at a time. Codex reads the end of a file back the same way, to
// find its last line (rollout/src/reverse_jsonl_scanner.rs).
type backward struct {
	r   io.ReaderAt
	pos int64  // where buf starts: what is before it is not read yet
	buf []byte // read, not handed out yet
	// ended is set once buf is known to end with a whole line: at first,
	// the bytes after the last newline are half a line, left out.
	ended bool
}

// chunk is how much backward reads at a time.
const chunk = 64 << 10

// prev is the line before the last one handed out (at first, the last
// whole line): its bytes, without the newline, and its offset. ok is
// false at the start of r.
func (b *backward) prev() (line []byte, off int64, ok bool, err error) {
	for {
		if !b.ended {
			// Leave out what follows the last newline: half a line.
			if i := bytes.LastIndexByte(b.buf, '\n'); i >= 0 {
				b.buf, b.ended = b.buf[:i+1], true
				continue
			}
			if b.pos == 0 {
				return nil, 0, false, nil // not one whole line
			}
		} else {
			if len(b.buf) == 0 && b.pos == 0 {
				return nil, 0, false, nil
			}
			if len(b.buf) > 0 {
				if i := bytes.LastIndexByte(b.buf[:len(b.buf)-1], '\n'); i >= 0 {
					line, off = b.buf[i+1:len(b.buf)-1], b.pos+int64(i+1)
					b.buf = b.buf[:i+1]
					return line, off, true, nil
				}
				if b.pos == 0 {
					line = b.buf[:len(b.buf)-1]
					b.buf = b.buf[:0]
					return line, 0, true, nil
				}
			}
		}
		// Read the chunk before buf.
		n := min(int64(chunk), b.pos)
		nb := make([]byte, int(n)+len(b.buf))
		if _, err := b.r.ReadAt(nb[:n], b.pos-n); err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, false, err
		}
		copy(nb[n:], b.buf)
		b.buf, b.pos = nb, b.pos-n
	}
}
