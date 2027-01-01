package rollout

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
)

// Lesson 117: a file is read for what was decided in it, whatever else is in there: a line that is longer than any
// buffer, one that somebody is writing, one that is broken.
func TestReadPast(t *testing.T) {
	at := time.Date(2026, 10, 3, 8, 0, 0, 0, time.UTC)
	line := func(typ string, payload any) string {
		p, err := Payload(payload)
		if err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Minute)
		b, err := json.Marshal(Line{Timestamp: Stamp(at), Type: typ, Payload: p})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	item := func(it Item) string { return line(it.Type, it.Payload) }
	r := approval.Request{Kind: approval.Command, Tool: "exec_command", Text: "make test", Dir: "/w"}
	yes := approval.Answer{Decision: approval.Approved, By: approval.ByUser}
	long := r
	long.Text = "cat > notes.md <<'E'\n" + strings.Repeat("a line of it\n", 10_000) + "E"
	call := func(id, args string) string {
		return line(ResponseItemLine, map[string]string{"type": "function_call", "name": "exec_command", "call_id": id, "arguments": args})
	}
	script := func(id, typ, field, text string) string {
		return line(ResponseItemLine, map[string]string{"type": typ, "name": "exec", "call_id": id, field: text})
	}
	lines := []string{
		line(SessionMetaLine, SessionMeta{ID: "s-1", Cwd: "/w", ForkedFromID: "s-0", HistoryBase: &HistoryPosition{ThreadID: "s-0", EndOrdinalExclusive: 7}}),
		call("c1", `{"cmd":"make test"}`),
		item(ApprovalRequested("1", "q1", "c1", r)),
		item(ApprovalResolved("1", "q1", "c1", r, yes)),
		"",
		line(ResponseItemLine, map[string]string{"type": "message", "text": strings.Repeat("a long picture ", 20_000) + `"name":"exec_command","type":"function_call"`}),
		call("c5", `{"cmd":"rm -rf dist\necho","workdir":"web"}`),
		call("c6", `not that`),
		script("e1", "custom_tool_call", "input", "text(await tools.exec_command({cmd: 'make docs'}))"),
		script("e2", "function_call", "arguments", `{"code":"1 + 1"}`),
		script("e3", "custom_tool_call", "input", "await tools.exec_command({cmd: 'make ship'})"),
		item(ApprovalResolved("1", "", "e3-2", r, approval.Answer{Decision: approval.Denied, By: approval.ByNobody})),
		`{"timestamp":"` + Stamp(at) + `","type":"event_msg","payload":{"type":"approval_resolved", broken`,
		item(ApprovalResolved("1", "", "c2", r, approval.Answer{Decision: approval.Approved, By: approval.ByRule})),
		item(ApprovalResolved("1", "", "c7", long, yes)),
	}
	last := at
	half := item(ApprovalResolved("1", "", "c3", r, yes))
	text := strings.Join(lines, "\n") + "\n"
	dir := t.TempDir()
	for name, file := range map[string]string{"whole": text, "half a line more": text + half[:len(half)-2], "a line with no end": text + half} {
		for _, packed := range []bool{false, true} {
			path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".jsonl")
			b := []byte(file)
			if packed {
				os.Remove(path)
				var gz bytes.Buffer
				w := gzip.NewWriter(&gz)
				if _, err := w.Write(b); err != nil || w.Close() != nil {
					t.Fatal(err)
				}
				b, path = gz.Bytes(), path+CompressedExt
			}
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
			p, err := ReadPast(PlainPath(path))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if p.Path != PlainPath(path) || p.Meta.ID != "s-1" || p.Meta.ForkedFromID != "s-0" || p.Skipped != 1 || len(p.Unsaid) != 1 {
				t.Errorf("%s, packed %v: %+v", name, packed, p)
			}
			if c := p.Unsaid[0]; c.ID != "c5" || c.Cmd != "rm -rf dist\necho" || c.Dir != "web" || !c.At.Equal(time.Date(2026, 10, 3, 8, 6, 0, 0, time.UTC)) {
				t.Errorf("%s: %+v", name, c)
			}
			if len(p.Scripts) != 2 || p.Scripts[0].ID != "e1" || p.Scripts[0].Cmd != "text(await tools.exec_command({cmd: 'make docs'}))" || p.Scripts[1].Cmd != "1 + 1" || p.Scripts[1].At.IsZero() {
				t.Errorf("%s: %+v", name, p.Scripts)
			}
			if !p.From.Equal(time.Date(2026, 10, 3, 8, 1, 0, 0, time.UTC)) || !p.To.Equal(last) {
				t.Errorf("%s: from %v to %v, want to %v", name, p.From, p.To, last)
			}
			if len(p.Approvals) != 4 || p.Approvals[3].Request.Text != long.Text || p.Approvals[0].By != approval.ByUser || p.Approvals[0].Asked.IsZero() || p.Approvals[1].CallID != "e3-2" || p.Approvals[2].By != approval.ByRule || p.Approvals[2].CallID != "c2" {
				t.Errorf("%s: %+v", name, p.Approvals)
			}
		}
	}
	for name, file := range map[string]string{"empty": "", "no first line": lines[2] + "\n", "one that is not whole": lines[0]} {
		path := filepath.Join(dir, "bad.jsonl")
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		if p, err := ReadPast(path); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if _, err := ReadPast(filepath.Join(dir, "none.jsonl")); err == nil {
		t.Error("there is no such file, and no error")
	}
}

// All files are found: of a session that was rolled back both, an archived one, a compressed one; each once,
// and nothing that is no session's.
func TestAllFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	if all, err := AllFiles(dir); err != nil || len(all) != 0 {
		t.Fatalf("there are no sessions yet: %q, %v", all, err)
	}
	var want []string
	put := func(path string, ours bool) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if p := PlainPath(path); ours && !slices.Contains(want, p) {
			want = append(want, p)
		}
	}
	const a, a2, b, c = "0198a000-0000-7000-8000-000000000001", "0198a000-0000-7000-8000-000000000002", "0198a000-0000-7000-8000-000000000003", "0198a000-0000-7000-8000-000000000004"
	put(filepath.Join(dir, "2026", "10", "02", "rollout-2026-10-02T08-00-00-"+a+".jsonl"), true)
	put(filepath.Join(dir, "2026", "10", "03", "rollout-2026-10-03T08-00-00-"+a+"_"+a2+".jsonl"), true) // it was rolled back
	put(filepath.Join(ArchivedDir(dir), "rollout-2026-10-04T08-00-00-"+b+".jsonl"), true)
	put(filepath.Join(dir, "2026", "10", "05", "rollout-2026-10-05T08-00-00-"+c+".jsonl.gz"), true)
	put(filepath.Join(dir, "2026", "10", "05", "rollout-2026-10-05T08-00-00-"+c+".jsonl"), true) // being unpacked
	put(filepath.Join(dir, "2026", "10", "05", ".rollout-2026-10-05T08-00-00-"+c+".tmp"), false)
	put(filepath.Join(dir, "2026", "10", "05", "rollout-notes.jsonl"), false)
	put(filepath.Join(dir, "names.jsonl"), false)
	all, err := AllFiles(dir)
	if err != nil || !slices.Equal(all, want) {
		t.Errorf("%v\n%s\nwant\n%s", err, strings.Join(all, "\n"), strings.Join(want, "\n"))
	}
}
