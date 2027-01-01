package rollout

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Lesson 117: what was decided in all the sessions there are, and not in one. That wants each
// file read once, for what it says itself: a fork's file points at the history of another
// (Lesson 45), and read together with that, as LoadHistory does, whatever somebody agreed to
// before the fork would be there once more for each fork.

// Past is what one file says was decided.
type Past struct {
	Path string
	// Meta is its first line: whose file it is.
	Meta SessionMeta
	// Approvals are those of its own lines. Some may be in another file too: a fork that
	// copied the history has them again, and so does a session that was rolled back
	// (DroppedApprovals).
	Approvals []Approval
	// From and To are when its first line was written, and its last.
	From, To time.Time
	// Unsaid are the calls of a shell command of which it does not say who let them: before Lesson
	// 110 nobody was asked, and with -yolo nobody is. Scripts are the calls of exec (Lesson 70) of which it says
	// nothing either; Cmd is the script. What a script calls for has no line of its own in the file but for what was
	// decided about it: so which commands ran, if any did, only the script says.
	Unsaid, Scripts []Call
	// Skipped are lines that should have said what was decided, and could not be read.
	Skipped int
}

// Call is one call of a shell command, or of exec, as the model made it.
type Call struct {
	ID, Cmd string
	Dir     string // "": where the session works
	At      time.Time
}

// call is the call in l, if it is one of a shell command, or of exec: script.
func (l Line) call() (c Call, script, ok bool) {
	var it struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		CallID    string `json:"call_id"`
		Arguments string `json:"arguments"`
		Input     string `json:"input"`
	}
	var args struct {
		Cmd     string `json:"cmd"`
		Workdir string `json:"workdir"`
		Code    string `json:"code"`
	}
	if l.Type != ResponseItemLine || json.Unmarshal(l.Payload, &it) != nil {
		return c, false, false
	}
	c = Call{ID: it.CallID, At: l.At()}
	switch {
	case it.Type == "custom_tool_call" && it.Name == "exec":
		c.Cmd = it.Input
		return c, true, true
	case it.Type != "function_call" || it.Name != "exec_command" && it.Name != "exec" || json.Unmarshal([]byte(it.Arguments), &args) != nil:
		return c, false, false
	case it.Name == "exec": // to a model that has no free text for a tool
		c.Cmd = args.Code
		return c, true, true
	}
	c.Cmd, c.Dir = args.Cmd, args.Workdir
	return c, false, true
}

// AllFiles are the files of every session below dir, the sessions folder, and of those archived
// (Lesson 44), each by its .jsonl name, whether it is compressed or not. A session may have
// several (Lesson 46): what was decided in an older one was decided.
func AllFiles(dir string) ([]string, error) {
	var all []string
	seen := map[string]bool{}
	for _, folder := range []string{filepath.Join(dir, "*", "*", "*"), ArchivedDir(dir)} {
		for _, ext := range []string{"", CompressedExt} {
			found, err := filepath.Glob(filepath.Join(folder, "rollout-*.jsonl"+ext))
			if err != nil {
				return nil, err
			}
			for _, p := range found {
				if p = PlainPath(p); IDFromPath(p) != "" && !seen[p] { // both may be there, for a moment
					seen[p] = true
					all = append(all, p)
				}
			}
		}
	}
	sortByFile(all)
	return all, nil
}

// ReadPast reads the file at path, compressed or not, a line at a time: of a long session with
// pictures in it, no more than what is asked for stays in memory. A last line that is not whole
// is left out: somebody may be writing it.
func ReadPast(path string) (*Past, error) {
	f, err := OpenRead(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	p := &Past{Path: PlainPath(path)}
	var lines []Line
	var last []byte
	first := true
	err = eachLine(f, func(b []byte) {
		if first {
			var l Line
			if json.Unmarshal(b, &l) == nil && l.Type == SessionMetaLine && json.Unmarshal(l.Payload, &p.Meta) == nil {
				p.From = l.At()
			}
			first = false
		}
		switch {
		case bytes.Contains(b, []byte(`"approval_re`)):
			var l Line
			if json.Unmarshal(b, &l) != nil {
				p.Skipped++
			} else {
				lines = append(lines, l)
			}
		case (bytes.Contains(b, []byte(`"exec_command"`)) || bytes.Contains(b, []byte(`"exec"`))) && bytes.Contains(b, []byte(`_call"`)):
			var l Line
			if json.Unmarshal(b, &l) == nil {
				if c, script, ok := l.call(); ok && script {
					p.Scripts = append(p.Scripts, c)
				} else if ok {
					p.Unsaid = append(p.Unsaid, c)
				}
			}
		}
		last = append(last[:0], b[:min(len(b), 100)]...) // the time comes first
	})
	if err != nil {
		return nil, err
	}
	if p.Meta.ID == "" {
		return nil, errors.New("rollout: " + path + ": no session_meta line")
	}
	p.To = p.From
	if _, rest, ok := bytes.Cut(last, []byte(`"timestamp":"`)); ok {
		at, _, _ := bytes.Cut(rest, []byte(`"`))
		if t, err := time.Parse(time.RFC3339Nano, string(at)); err == nil {
			p.To = t
		}
	}
	p.Approvals = Approvals(lines)
	said := map[string]bool{}
	for _, a := range p.Approvals {
		said[a.CallID] = true
		if i := strings.LastIndexByte(a.CallID, '-'); i >= 0 { // the third call of a script's is call_1-3 (engine.Nested)
			said[a.CallID[:i]] = true
		}
	}
	p.Unsaid = slices.DeleteFunc(p.Unsaid, func(c Call) bool { return said[c.ID] })
	p.Scripts = slices.DeleteFunc(p.Scripts, func(c Call) bool { return said[c.ID] })
	return p, nil
}

// eachLine calls do with each whole line of r that has something in it. The line is do's until
// it returns.
func eachLine(r io.Reader, do func(line []byte)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var long []byte
	for {
		b, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			long = append(long, b...)
			continue
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(long) > 0 {
			long = append(long, b...)
			b = long
		}
		if len(bytes.TrimSpace(b)) > 0 {
			do(b)
		}
		long = long[:0]
	}
}
