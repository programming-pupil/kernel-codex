package state

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// project reads the file at path into r: the lines from r.Offset on, up
// to the last whole line, each applied to r in turn (apply). A line not
// ended yet is left for the next time: it may be half of one a writer is
// in the middle of. A line that cannot be read is skipped, and counted, as
// rollout.Load skips it. Codex's projection of a thread's history reads
// the same way: from where it stopped, only "the newline-terminated
// prefix", "leave a trailing partial record for the next pass"
// (thread-store's local/thread_history_materialization.rs).
//
// The file r was read from may not be this one any more: shorter than
// what was read of it, or with another session's first line. Then r is
// read again, from the first line.
//
// The file may be compressed (Lesson 43): path its .jsonl name or its
// .jsonl.gz, project reads whichever is there, and the row names the
// .jsonl, the session's name. A compressed file is read all, from the
// first line: it cannot be read from the middle, and it is cold, read
// again only if it was put back, and written to.
//
// A fork's file may point at the history of another (Lesson 45): its
// title is then the first message from the user in that history, if
// there is one there, as a fork that copies the history has it. Codex
// gives a fork its source's preview the same way. The other files are
// looked for in dir, the sessions folder, and the archived one beside it.
// So may a file a rollback left (Lesson 46), with no turn of its own yet:
// the folder, model and reasoning effort are then those the history it
// points at last ran with (inherit), as they were before the rollback.
//
// The tokens are those of the session's own requests, wherever their lines
// are (spend.Reader, Lesson 89): what the session a fork was made from used
// is not the fork's, and what a rollback dropped was used all the same.
func project(r *Row, path, dir string) error {
	f, err := rollout.OpenRead(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.File.Stat()
	if err != nil {
		return err
	}
	var src io.Reader = f
	if f.Compressed {
		*r = Row{}
	} else {
		size := info.Size()
		if r.Offset > size || (r.Offset > 0 && firstID(f.File) != r.ID) {
			*r = Row{} // not the file read: read it all
		}
		if _, err := f.File.Seek(r.Offset, io.SeekStart); err != nil {
			return err
		}
		// Up to the size it had: what is written after Stat is for the
		// next time, with the time it is written at.
		src = io.LimitReader(f.File, size-r.Offset)
	}
	br := bufio.NewReader(src)
	var used *spend.Reader
	for {
		b, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break // b, if any, is half a line: for the next time
		}
		if err != nil {
			return err
		}
		r.Offset += int64(len(b))
		if len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		var l rollout.Line
		if json.Unmarshal(b, &l) != nil || l.Type == "" || len(l.Payload) == 0 {
			r.Skipped++
			continue
		}
		first := r.ID == ""
		apply(r, l)
		if first && r.ID != "" {
			inherit(r, path, dir)
		}
		if used == nil && r.ID != "" {
			used = spend.NewReader(r.ID)
		}
		if used != nil {
			r.use(used.Read(l))
		}
	}
	r.RolloutPath = rollout.PlainPath(path)
	r.UpdatedAt = info.ModTime().UTC()
	r.Archived = rollout.IsArchived(path)
	return nil
}

// firstID is the session id the first line of f says, "" if it says
// none. It reads from the start of f; project seeks after it.
func firstID(f *os.File) string {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	return lineID(f)
}

// lineID is the session id the line r starts with says, "" if it says
// none.
func lineID(r io.Reader) string {
	b, err := bufio.NewReader(r).ReadBytes('\n')
	if err != nil {
		return ""
	}
	var l rollout.Line
	var m rollout.SessionMeta
	if json.Unmarshal(b, &l) != nil || l.Type != rollout.SessionMetaLine || json.Unmarshal(l.Payload, &m) != nil {
		return ""
	}
	return m.ID
}

// apply applies a line of a session's file to its row: Codex's
// apply_rollout_item (state's extract.rs), for the lines kcodex writes.
func apply(r *Row, l rollout.Line) {
	switch l.Type {
	case rollout.SessionMetaLine:
		// The first is the file's own; a session forked from another
		// copies the other's too.
		var m rollout.SessionMeta
		if r.ID != "" || json.Unmarshal(l.Payload, &m) != nil || m.ID == "" {
			return
		}
		r.ID, r.CreatedAt, r.Cwd = m.ID, m.Timestamp, m.Cwd
		r.Source, r.ModelProvider, r.CLIVersion, r.Originator = m.Source, m.ModelProvider, m.CLIVersion, m.Originator
		if m.HandedOff != nil {
			r.HandedOffFrom = m.HandedOff.From.Session
		}
	case rollout.TurnContextLine:
		var c struct {
			Cwd    string `json:"cwd"`
			Model  string `json:"model"`
			Effort string `json:"effort"`
		}
		if json.Unmarshal(l.Payload, &c) != nil {
			return
		}
		r.Model, r.ReasoningEffort = c.Model, c.Effort
		if c.Cwd != "" {
			r.Cwd = c.Cwd
		}
	case rollout.EventMsgLine:
		var e struct {
			Type     string `json:"type"`
			Settings struct {
				Model  string `json:"model"`
				Effort string `json:"reasoning_effort"`
				Cwd    string `json:"cwd"`
			} `json:"thread_settings"`
		}
		if json.Unmarshal(l.Payload, &e) != nil {
			return
		}
		if e.Type == "thread_settings_applied" {
			r.Model, r.ReasoningEffort = e.Settings.Model, e.Settings.Effort
			if e.Settings.Cwd != "" {
				r.Cwd = e.Settings.Cwd
			}
		}
	case rollout.ResponseItemLine:
		if r.Title == "" {
			r.Title, _ = userText(l)
		}
	}
}

// use adds what a request used, if there was one and it is known.
func (r *Row) use(e spend.Entry, ok bool) {
	if ok && e.Counts != nil {
		r.TokensUsed += e.Counts.Total()
	}
}

// userText is the text of l, if it is a message from the user: what the
// user said, without the labels around the pictures; "[Image]" for a
// message of pictures alone, as Codex shows it (user_message_preview in
// protocol/src/protocol.rs). Lesson 60.
func userText(l rollout.Line) (string, bool) {
	if l.Type != rollout.ResponseItemLine {
		return "", false
	}
	var m codexapi.Filed
	if json.Unmarshal(l.Payload, &m) != nil || m.Type != "message" || m.Role != "user" {
		return "", false
	}
	words, pictures := userinput.SaidIn(codexapi.Item(m)) // by the notes (Lesson 87)
	text := strings.TrimSpace(strings.Join(words, "\n"))
	if text == "" && pictures > 0 {
		text = "[Image]"
	}
	return text, true
}

// inherit applies to r what the history the fork's file at path points
// at says: its title, the first message from the user there; the folder,
// model and reasoning effort it last ran with (Lesson 46); and of its
// tokens, those the session itself used, before a rollback. Nothing if it points at none, or it cannot be read (the file
// it points at is gone, say: the fork is still listed, with its own).
func inherit(r *Row, path, dir string) {
	lines, err := rollout.Inherited(path, dir)
	if err != nil {
		return
	}
	for _, l := range lines {
		if t, ok := userText(l); ok && r.Title == "" {
			r.Title = t
		}
		if l.Type == rollout.TurnContextLine || l.Type == rollout.EventMsgLine {
			apply(r, l)
		}
	}
	for _, e := range spend.In(r.ID, lines) {
		r.use(e, true)
	}
}
