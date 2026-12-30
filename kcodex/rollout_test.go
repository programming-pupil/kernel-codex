package kcodex_test

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestSessionsDir: with Config.SessionsDir, a session writes itself down
// below it, where RolloutPath says, named with its id, the first line
// what SessionMeta says and the session's own; without, RolloutPath is
// "". The same at every layer. Lesson 38.
func TestSessionsDir(t *testing.T) {
	for _, l := range kcodextest.Layers {
		t.Run(l.String(), func(t *testing.T) {
			dir := t.TempDir()
			h := kcodextest.NewWith(t, kcodextest.Options{
				Layer: l,
				Config: kcodex.Config{SessionsDir: dir, Cwd: "/work",
					SessionMeta: kcodex.SessionMeta{Originator: "myapp", Source: "library", CLIVersion: "1.0"}},
			}, modeltest.Answer("好。"))
			if _, err := h.Run("你好"); err != nil {
				t.Fatal(err)
			}
			path := h.Session.RolloutPath()
			if rel, err := filepath.Rel(dir, path); err != nil || strings.HasPrefix(rel, "..") ||
				!strings.HasSuffix(path, "-"+h.Session.ID()+".jsonl") {
				t.Fatalf("RolloutPath = %q: not below %q, or not named with %s", path, dir, h.Session.ID())
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			var types []string
			var first struct {
				Payload kcodex.SessionMeta `json:"payload"`
			}
			for sc.Scan() {
				var line struct{ Type string }
				if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
					t.Fatal(err)
				}
				if len(types) == 0 {
					_ = json.Unmarshal(sc.Bytes(), &first)
				}
				types = append(types, line.Type)
			}
			// The session, the turn's start and settings, the user's words,
			// the answer, what it cost (Lesson 89), the turn's end.
			if got, want := strings.Join(types, " "), "session_meta event_msg turn_context response_item response_item token_usage_record event_msg"; got != want {
				t.Errorf("lines: %s, want %s", got, want)
			}
			m := first.Payload
			if m.ID != h.Session.ID() || m.Cwd != "/work" || m.Originator != "myapp" || m.Source != "library" || m.CLIVersion != "1.0" {
				t.Errorf("first line: %+v", m)
			}
		})
	}
	h := kcodextest.New(t, kcodextest.Engine)
	if p := h.Session.RolloutPath(); p != "" {
		t.Errorf("RolloutPath without SessionsDir = %q, want \"\"", p)
	}
}
