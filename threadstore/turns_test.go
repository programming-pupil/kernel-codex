package threadstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// writeSession writes the file of a session of id under dir, as a
// Recorder would, but for what the test puts in: rng picks how many
// turns, how each ends, how long its items are (some longer than a chunk
// of backward), a line that is not one here and there, blank lines; the
// file ends in half a line, as a writer in the middle of one leaves it.
func writeSession(t *testing.T, dir, id string, rng *rand.Rand) string {
	t.Helper()
	var b strings.Builder
	n := uint64(0)
	add := func(typ string, payload any) {
		p, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		line, _ := json.Marshal(rollout.Line{Timestamp: "2026-12-23T08:00:00.000Z", Ordinal: n, Type: typ, Payload: p})
		b.Write(line)
		b.WriteByte('\n')
		n++
	}
	add(rollout.SessionMetaLine, rollout.SessionMeta{ID: id, SessionID: id})
	add(rollout.ResponseItemLine, map[string]any{"type": "message", "role": "developer"})
	turns := 1 + rng.IntN(40)
	for i := 1; i <= turns; i++ {
		tid := fmt.Sprint(i)
		add(rollout.EventMsgLine, map[string]any{"type": "task_started", "turn_id": tid})
		for range rng.IntN(4) {
			size := rng.IntN(300)
			if rng.IntN(20) == 0 {
				size = chunk + rng.IntN(2*chunk) // longer than a chunk
			}
			add(rollout.ResponseItemLine, map[string]any{"type": "message", "text": strings.Repeat("x", size)})
		}
		if rng.IntN(8) == 0 {
			b.WriteString("{not a line\n")
		}
		if rng.IntN(8) == 0 {
			b.WriteString("\n")
		}
		switch end := rng.IntN(5); {
		case i == turns && end == 0: // the last one still running
		case end == 1:
			add(rollout.EventMsgLine, map[string]any{"type": "turn_aborted", "turn_id": tid})
		case end == 2:
			add(rollout.EventMsgLine, map[string]any{"type": "task_complete", "turn_id": tid, "error": map[string]any{"message": "boom"}})
		default:
			add(rollout.EventMsgLine, map[string]any{"type": "task_complete", "turn_id": tid})
		}
	}
	b.WriteString(`{"timestamp":"2026-12-23T08:00:00.000Z","ordinal":`) // half a line
	path := filepath.Join(dir, "2026", "12", "23", "rollout-2026-12-23T16-00-00-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// pages are all the pages of session id, the cursor of each leading to
// the next, each turn as "id status first-ordinal..last-ordinal".
func pages(t *testing.T, read func(TurnsParams) (*TurnPage, error), p TurnsParams) [][]string {
	t.Helper()
	var all [][]string
	for range 100 {
		page, err := read(p)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, tu := range page.Turns {
			got = append(got, fmt.Sprintf("%s %s %d..%d", tu.ID, tu.Status, tu.Lines[0].Ordinal, tu.Lines[len(tu.Lines)-1].Ordinal))
		}
		all = append(all, got)
		if page.Next == "" {
			return all
		}
		p.Cursor = page.Next
	}
	t.Fatal("more than 100 pages: a cursor that leads nowhere")
	return nil
}

// TestTurnsFromTheFile: Local's pages, read from the file, a chunk at a
// time from the end back, are the pages of the session read whole: for
// sessions of all kinds, pages of all sizes, both ways.
func TestTurnsFromTheFile(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLocal(dir, LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for seed := range uint64(12) {
		rng := rand.New(rand.NewPCG(seed, 43))
		id := ids.NewV7()
		path := writeSession(t, dir, id, rng)
		saved, err := rollout.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, limit := range []int{1, 2, 3, 7, 25} {
			for _, asc := range []bool{false, true} {
				p := TurnsParams{Limit: limit, Asc: asc}
				want := pages(t, func(p TurnsParams) (*TurnPage, error) { return PageTurns(id, saved.Lines, p) }, p)
				got := pages(t, func(p TurnsParams) (*TurnPage, error) { return l.Turns(id, p) }, p)
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("seed %d, limit %d, asc %v:\nfrom the file %q\nread whole    %q", seed, limit, asc, got, want)
				}
			}
		}
	}
}

// TestTurnsCursorChanged: a cursor into a file that has changed under it
// is refused: at its offset there is no longer the turn it names.
func TestTurnsCursorChanged(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLocal(dir, LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := ids.NewV7()
	path := writeSession(t, dir, id, rand.New(rand.NewPCG(7, 43)))
	page, err := l.Turns(id, TurnsParams{Limit: 1})
	if err != nil || page.Next == "" {
		t.Fatalf("Turns = %v, %v: want a page with one after it", page, err)
	}
	writeSession(t, dir, id, rand.New(rand.NewPCG(8, 43))) // another file, the same name
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Turns(id, TurnsParams{Limit: 1, Cursor: page.Next}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("a cursor into a file written anew: %v, want ErrInvalidCursor", err)
	}
}
