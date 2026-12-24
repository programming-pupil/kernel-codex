package rollout

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/dynamic"
)

// Lesson 67: the host's tools replaced.

func hostTool(name string) []dynamic.Tool {
	return []dynamic.Tool{dynamic.Function(name, "", `{"type":"object"}`)}
}

func toolNames(ts []dynamic.Tool) string {
	var names []string
	for _, t := range ts {
		names = append(names, t.Name)
	}
	return strings.Join(names, " ")
}

// TestToolsReplacedLine: the line as Codex writes it. No tools is [], for
// a null says nothing.
func TestToolsReplacedLine(t *testing.T) {
	for want, ts := range map[string][]dynamic.Tool{
		`{"thread_id":"a","tools":[{"type":"function","name":"refund","description":"","inputSchema":{"type":"object"}}]}`: hostTool("refund"),
		`{"thread_id":"a","tools":[]}`: nil,
	} {
		it := ToolsReplaced("a", ts)
		if b, err := json.Marshal(it.Payload); err != nil || string(b) != want || it.Type != "dynamic_tools_updated" {
			t.Errorf("%s %s, %v\nwant %s", it.Type, b, err, want)
		}
	}
}

// TestHostTools: the last replacement that is the session's own counts,
// else the first line.
func TestHostTools(t *testing.T) {
	id := meta().ID
	raw := func(payload string) Item { return Item{Type: DynamicToolsLine, Payload: json.RawMessage(payload)} }
	other := ToolsReplaced("another session", hostTool("theirs"))
	a, b, none := ToolsReplaced(id, hostTool("a")), ToolsReplaced(id, hostTool("b")), ToolsReplaced(id, nil)
	for _, c := range []struct {
		name  string
		first []dynamic.Tool
		lines []Item
		want  string
	}{
		{"none ever", nil, []Item{message("hi")}, ""},
		{"the first line's", hostTool("first"), []Item{message("hi")}, "first"},
		{"replaced", hostTool("first"), []Item{a, message("hi")}, "a"},
		{"twice", hostTool("first"), []Item{a, message("hi"), b}, "b"},
		{"given later", nil, []Item{a}, "a"},
		{"taken away", hostTool("first"), []Item{a, none}, ""},
		{"and given again", hostTool("first"), []Item{none, b}, "b"},
		{"the other session's do not count", hostTool("first"), []Item{other}, "first"},
		{"nor after ours", hostTool("first"), []Item{a, other}, "a"},
		{"no list says nothing", hostTool("first"), []Item{a, raw(fmt.Sprintf(`{"thread_id":%q}`, id)), raw(fmt.Sprintf(`{"thread_id":%q,"tools":null}`, id))}, "a"},
		{"nor does nonsense", hostTool("first"), []Item{a, raw(`"x"`), raw(fmt.Sprintf(`{"thread_id":%q,"tools":"none"}`, id))}, "a"},
	} {
		dir, m := t.TempDir(), meta()
		m.SetDynamicTools(c.first)
		s, err := Load(written(t, dir, m, c.lines...))
		if err != nil {
			t.Fatal(err)
		}
		if got := toolNames(s.HostTools()); got != c.want || s.Skipped != 0 {
			t.Errorf("%s: %q, want %q; %d lines skipped", c.name, got, c.want, s.Skipped)
		}
	}
}

// TestHostToolsInherited: lines read from an older file of the session,
// which it was rolled back to, name it and do not count: the first line of
// the file it goes on in is newer.
func TestHostToolsInherited(t *testing.T) {
	dir, id := t.TempDir(), meta().ID
	old, err := Load(written(t, dir, meta(), ToolsReplaced(id, hostTool("old")), message("one"), ToolsReplaced(id, hostTool("new")), message("two")))
	if err != nil {
		t.Fatal(err)
	}
	m, base := meta(), After(old.Lines[2])
	m.HistoryBase = &base
	m.SetDynamicTools(old.HostTools())
	for want, own := range map[string][]Item{"new": {message("three")}, "newer": {ToolsReplaced(id, hostTool("newer")), message("three")}} {
		r, err := New(dir, m, Options{Now: clock(), FileID: forkID})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Append(own...); err != nil {
			t.Fatal(err)
		}
		if err := r.Persist(); err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		s, err := LoadHistory(r.Path(), dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := toolNames(s.HostTools()); got != want || s.Inherited != 3 {
			t.Errorf("%q of %d inherited lines, want %q of 3", got, s.Inherited, want)
		}
		dir = t.TempDir() // the next one's
		written(t, dir, meta(), ToolsReplaced(id, hostTool("old")), message("one"), ToolsReplaced(id, hostTool("new")), message("two"))
	}
}
