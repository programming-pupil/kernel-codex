package kcodex_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 119. filesReader makes of a conversation what the model would: what it may do with a file, by the last it
// was told. It knows the words, and nothing of tables, doors or the disk.
type filesReader struct{ tables []fileTable }

type fileTable struct {
	silent bool // of what it does not name it says nothing
	lines  []fileLine
}

type fileLine struct {
	at, pattern string
	may         int // 0: nothing, 1: read, 2: change too
}

func readFiles(input []codexapi.Item) (r filesReader) {
	// Told nothing of files, it takes it that it may read all, and change what is in the folder it works in.
	usual := filesReader{[]fileTable{{lines: []fileLine{{at: "/", may: 1}, {at: ".", may: 2}}}}}
	r = usual
	for body := range fragment.Told(input, fragment.Permissions) {
		if !strings.Contains(body, " files ") && !strings.Contains(body, "Every file") || strings.Contains(body, "has agreed to this too") {
			continue
		}
		r = filesReader{}
		for _, line := range strings.Split(body, "\n") {
			said, isLine := strings.CutPrefix(line, "  ")
			switch {
			case strings.HasPrefix(line, "Every file may be read and changed."):
				r.tables = append(r.tables, fileTable{silent: true})
			case strings.HasPrefix(line, "Which files you may read"), strings.HasPrefix(line, "And only what these let as well."):
				r.tables = append(r.tables, fileTable{})
			case strings.HasPrefix(line, "These take something away"):
				r.tables = append(r.tables, fileTable{silent: true})
			case isLine:
				at, what, _ := strings.Cut(said, ": ")
				l := fileLine{may: map[string]int{"shut": 0, "read only": 1, "read and change": 2}[what]}
				if pattern, below, ok := strings.Cut(at, " below "); ok {
					_ = json.Unmarshal([]byte(pattern), &l.pattern)
					at = below
				}
				switch at {
				case "everything":
					l.at = "/"
				case "the working directory":
					l.at = "."
				default:
					_ = json.Unmarshal([]byte(at), &l.at)
				}
				last := &r.tables[len(r.tables)-1]
				last.lines = append(last.lines, l)
			}
		}
	}
	return r
}

// may is what it may do with file, below the folder it works in.
func (r filesReader) may(file string) int {
	least := 2
	for _, t := range r.tables {
		best, may := -1, 0
		if t.silent {
			may = 2
		}
		for _, l := range t.lines {
			switch {
			case l.pattern != "":
				if ok, _ := path.Match(strings.TrimPrefix(l.pattern, "**/"), path.Base(file)); ok {
					best, may = 100, 0
				}
			case l.at == "/" && best < 0:
				best, may = 0, l.may
			case l.at == "." && best < 1:
				best, may = 1, l.may
			case file == l.at || strings.HasPrefix(file, l.at+"/"):
				if n := 2 + strings.Count(l.at, "/"); best < n {
					best, may = n, l.may
				}
			}
		}
		least = min(least, may)
	}
	return least
}

// TestProfilesWalk goes through sessions at random, which come to go by other permissions, are made short, opened
// again, forked, taken back a turn; in some of them nobody is asked about anything. Each time the model calls, it
// has read, in the request that it answers, whether it may read that file, or write there: and that is what comes
// of it.
func TestProfilesWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(40) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				walkProfiles(t, seed, func(what string) {
					mu.Lock()
					defer mu.Unlock()
					saw[what]++
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"read: 0", "read: 1", "read: 2", "write: 0", "write: 1", "write: 2", "others", "no such", "made short", "resumed", "forked", "taken back", "told nothing of files", "told again", "nobody asked"} {
		if saw[what] < 10 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkProfiles(t *testing.T, seed uint64, saw func(string)) {
	r := rand.New(rand.NewPCG(seed, 119))
	yolo := seed%4 == 3
	dir := t.TempDir()
	folders := []string{"a", "a/b", "keys", "docs"}
	for _, d := range folders {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"x.txt", "x.env"} {
			if err := os.WriteFile(filepath.Join(dir, d, name), []byte("text\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	table := func(name string) access.Profile {
		p := access.Profile{Name: name}
		if r.IntN(4) > 0 {
			p.Files = append(p.Files, access.Line{At: access.Root, Mode: access.Read})
		}
		for _, at := range append([]string{""}, folders...) {
			if r.IntN(3) > 0 {
				p.Files = append(p.Files, access.Line{At: access.Workspace, Sub: at, Mode: []access.Mode{access.Deny, access.Read, access.Write}[r.IntN(3)]})
			}
		}
		if r.IntN(3) == 0 {
			p.Files = append(p.Files, access.Line{At: access.Workspace, Sub: "**/*.env", Mode: access.Deny})
		}
		return p
	}
	all := map[string]*kcodex.Permissions{":workspace": {Profile: kcodex.Workspace()}}
	for _, name := range []string{"one", "two", "three", "all"} {
		p := &kcodex.Permissions{Profile: table(name)}
		if name == "all" {
			p.Profile = access.Profile{Name: name, Kind: access.Disabled}
		}
		for range r.IntN(3) {
			l := table("limit")
			l.Partial = r.IntN(2) == 0
			p.Limits = append(p.Limits, l)
		}
		all[name] = p
	}
	find := func(name string) (*kcodex.Permissions, error) {
		if p := all[name]; p != nil {
			return p, nil
		}
		return nil, fmt.Errorf("no permissions %s", name)
	}

	type call struct {
		file        string
		write       bool
		may         int // what the model read
		asked, over bool
		out         string
	}
	var mu sync.Mutex
	var log []string
	calls := map[string]*call{}
	left := 0
	m := modeltest.NewFunc(t, func(n int, p model.Prompt) modeltest.Reply {
		if last := p.Input[len(p.Input)-1]; last.Role == "developer" && len(last.Content) > 0 && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
			return modeltest.Answer(summary)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, it := range p.Input {
			if c := calls[it.CallID]; c != nil && it.IsToolOutput() {
				c.out = it.Output
			}
		}
		if left == 0 {
			return modeltest.Answer("好。")
		}
		left--
		told := 0
		for body := range fragment.Told(p.Input, fragment.Permissions) {
			if strings.Contains(body, "files you may read") || strings.Contains(body, "Every file may be read") {
				told++
			}
		}
		if told == 0 {
			saw("told nothing of files")
		} else if told > 1 {
			saw("told again")
		}
		now := readFiles(p.Input)
		var items []codexapi.Item
		for range 1 + r.IntN(3) {
			id := fmt.Sprintf("c%d", len(calls)+1)
			c := &call{file: folders[r.IntN(len(folders))] + "/" + []string{"x.txt", "x.env"}[r.IntN(2)], write: r.IntN(2) == 0}
			if c.write {
				c.file = path.Dir(c.file) + "/" + id + path.Ext(c.file)
			}
			c.may = now.may(c.file)
			calls[id] = c
			log = append(log, fmt.Sprintf("%s: %s, write %v: it read %d", id, c.file, c.write, c.may))
			args, _ := json.Marshal(map[string]string{"path": c.file})
			name := "read_file"
			if c.write {
				args, _ = json.Marshal(map[string]string{"input": "*** Begin Patch\n*** Add File: " + c.file + "\n+x\n*** End Patch"})
				name = "apply_patch"
			}
			items = append(items, modeltest.Call(id, name, string(args)))
		}
		return modeltest.Calls(items...)
	})
	st, err := threadstore.NewLocal(t.TempDir(), threadstore.LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: st, Cwd: dir, Tools: []kcodex.Tool{kcodex.ReadFile(root), kcodex.ApplyPatch()},
		Permissions: all[":workspace"], PermissionsFor: find, BypassApprovals: yolo,
		Approve: func(_ context.Context, q kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
			mu.Lock()
			defer mu.Unlock()
			calls[q.CallID].asked, calls[q.CallID].over = true, len(q.Beyond) > 0
			return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	fail := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("seed %d: "+format+"\n%s", append(append([]any{seed}, args...), strings.Join(log, "\n"))...)
	}
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		log = append(log, what)
	}
	s := agent.Start(t.Context())
	defer func() { _ = s.Close() }()
	for step := range 14 {
		switch by := r.IntN(10); {
		case step == 0 || by < 6:
			var change kcodex.SettingsUpdate
			if r.IntN(2) == 0 {
				name := []string{"one", "two", "three", "all", ":workspace", "none"}[r.IntN(6)]
				change.Permissions = &name
				note("it is to go by " + name)
			}
			mu.Lock()
			left = 1 + r.IntN(2)
			mu.Unlock()
			was := s.Settings().Permissions
			_, err := s.RunWith(t.Context(), fmt.Sprintf("第 %d 步", step), change, nil)
			if change.Permissions != nil && *change.Permissions == "none" {
				if !errors.Is(err, kcodex.ErrSettings) || s.Settings().Permissions != was {
					fail("no such permissions: %v, and it goes by %s", err, s.Settings().Permissions)
				}
				saw("no such")
				continue
			}
			if err != nil {
				fail("%v", err)
			}
			if change.Permissions != nil {
				saw("others")
			}
		case by == 6:
			if _, err := s.Compact(t.Context(), "", nil); err == nil {
				note("made short")
				saw("made short")
			}
		default:
			_ = s.Close()
			next, what, err := (*kcodex.Session)(nil), "resumed", error(nil)
			switch by {
			case 7:
				next, err = agent.ResumeID(t.Context(), s.ID())
			case 8:
				what = "forked"
				next, err = agent.Fork(t.Context(), s.ID(), kcodex.ForkParams{})
			default:
				what = "taken back"
				if next, err = agent.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 1}); errors.Is(err, threadstore.ErrTooFewTurns) {
					what = "resumed"
					next, err = agent.ResumeID(t.Context(), s.ID())
				}
			}
			if err != nil {
				fail("%s: %v", what, err)
			}
			s = next
			note(what)
			saw(what)
		}
		mu.Lock()
		done := map[string]*call{}
		for id, c := range calls {
			if !strings.HasSuffix(c.file, "!") {
				done[id] = c
			}
		}
		mu.Unlock()
		for id, c := range done {
			_, err := os.Stat(filepath.Join(dir, c.file))
			wrote := c.write && err == nil
			ok := !c.write && strings.HasPrefix(c.out, "text") == (c.may > 0) || c.write && wrote == (c.may > 0) && c.asked == (c.may > 0 && !yolo) && c.over == (c.may == 1 && !yolo)
			if !ok {
				fail("%s: %+v, written %v", id, *c, wrote)
			}
			if yolo && wrote {
				saw("nobody asked")
			}
			if wrote {
				_ = os.Remove(filepath.Join(dir, c.file))
			}
			saw(fmt.Sprintf("%s: %d", map[bool]string{true: "write", false: "read"}[c.write], c.may))
			mu.Lock()
			c.file += "!" // looked at
			mu.Unlock()
		}
	}
}
