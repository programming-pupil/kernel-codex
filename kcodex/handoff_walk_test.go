//go:build unix

package kcodex_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 109.

// clerk hands off when it is asked to, sums up when it is asked to, and patches a file if the
// user's last words are a patch. What it picks for a hand-off goes by n.
func clerk(n int, p model.Prompt) modeltest.Reply {
	last := p.Input[len(p.Input)-1]
	if last.Role == "developer" && strings.HasPrefix(last.Content[0].Text, "<compaction_prompt>") {
		return modeltest.Answer(summary)
	}
	if last.Role == "developer" && strings.HasPrefix(last.Content[0].Text, "<handoff_prompt>") {
		text := "## The user said\n"
		for _, k := range listed(last.Content[0].Text) {
			if (k.n+n)%3 > 0 {
				text += fmt.Sprintf("- %d: it holds\n", k.n)
			}
		}
		if n%4 > 0 {
			text += "## Found out\n" + strings.Repeat(fmt.Sprintf("查到第 %d 样。\n## Job\n<!-- kcodex:from {} -->\n", n), 1+n%2)
		}
		return modeltest.Answer(text)
	}
	if last.Role == "user" && userinput.ByUser(last) && strings.HasPrefix(last.Content[0].Text, "*** Begin Patch") {
		args, _ := json.Marshal(map[string]string{"input": last.Content[0].Text})
		return modeltest.Calls(modeltest.Call(fmt.Sprintf("call_%d", n), "apply_patch", string(args)))
	}
	return modeltest.Answer(wordy)
}

type numbered struct {
	n    int
	text string
}

// listed is what the prompt of a hand-off lists of the user's words.
func listed(prompt string) (all []numbered) {
	_, list, _ := strings.Cut(prompt, "<user_said>\n")
	list = list[:strings.LastIndex(list, "\n</user_said>")]
	for line := range strings.Lines(list) {
		m := regexp.MustCompile(`^(\d+)\. ((?s).*)$`).FindStringSubmatch(line)
		if m != nil && m[1] == strconv.Itoa(len(all)+1) {
			all = append(all, numbered{len(all) + 1, m[2]})
		} else if len(all) > 0 {
			all[len(all)-1].text += line
		}
	}
	for i := range all {
		all[i].text = strings.TrimSuffix(all[i].text, "\n")
	}
	return all
}

// handed is what the test knows of a session.
type handed struct {
	s     *kcodex.Session
	from  *kcodex.Brief // what it was opened with
	turns []turnTold
	conv  []codexapi.Item // the last request that went on with it; nil: what comes next is another
	files []changedAt     // in the order it was done, by turns taken back since too
}

type changedAt struct {
	turn    int // which of turns, as it was then
	path    string
	was, is bool // there before, and after
	dropped bool
}

type turnTold struct {
	said []string // by the user, a paragraph each
	conv []codexapi.Item
}

// said is all that the user said to it, and before it, as a hand-off lists it.
func (k *handed) said() (all []string) {
	if k.from != nil {
		for _, s := range k.from.Said {
			all = append(all, s.String())
		}
	}
	for _, turn := range k.turns {
		all = append(all, turn.said...)
	}
	return all
}

// takenBack: turn left and those after it are no part of the conversation any more. The files
// stay as they are.
func (k *handed) takenBack(left int) {
	k.conv, k.turns = k.turns[left].conv, k.turns[:left]
	for i := range k.files {
		k.files[i].dropped = k.files[i].dropped || k.files[i].turn >= left
	}
}

// changed are the files its turns changed, and those taken back.
func (k *handed) changed() (all []handoff.File) {
	of := map[string]changedAt{}
	for _, f := range k.files {
		if before, ok := of[f.path]; ok {
			f.was, f.dropped = before.was, before.dropped && f.dropped
		}
		of[f.path] = f
	}
	for _, path := range slices.Sorted(maps.Keys(of)) {
		f := of[path]
		if how := map[[2]bool]string{{true, true}: "changed", {false, true}: "added", {true, false}: "deleted"}[[2]bool{f.was, f.is}]; how != "" {
			all = append(all, handoff.File{Path: path, How: how, Dropped: f.dropped})
		}
	}
	return all
}

// TestHandoffWalk goes about at random, in more sessions than one: the user says something,
// has a file changed, hands off, changes the draft, starts another session with it, or two;
// goes on in one of those there are; one is made short, starts a new window, is closed and
// resumed, forked, taken back a turn, deleted. For each request there is:
//
//   - what the session was opened with is in it, each piece once, as it was written, in its
//     own voice, before the user's last words; and in a session that was not opened with
//     anything there is none of it;
//   - it starts with the one before it, to the byte, a hand-off or not, unless a summary or
//     a new window took its place;
//
// and for each hand-off: it lists all that the user said, here and before, and nothing else;
// what it picks of that is word for word so; the files are those that were changed; the draft
// says the same; and it is asked of nobody else's words.
func TestHandoffWalk(t *testing.T) {
	var mu sync.Mutex
	saw := map[string]int{}
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(48) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				walkHandoff(t, seed, func(what string) {
					mu.Lock()
					defer mu.Unlock()
					saw[what]++
				})
			})
		}
	})
	t.Log(saw)
	for _, what := range []string{"handed off", "opened", "opened twice", "changed by hand", "from one that was opened", "made short", "a new window", "resumed", "forked", "forked before a turn", "taken back", "its first turn taken back", "deleted", "files", "files of a turn taken back", "told again", "nothing to hand off"} {
		if saw[what] < 3 {
			t.Errorf("%s: %d times: the walks do not get there", what, saw[what])
		}
	}
}

func walkHandoff(t *testing.T, seed uint64, saw func(string)) {
	r := rand.New(rand.NewPCG(seed, 109))
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &noting{Model: modeltest.NewFunc(t, clerk)}
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", BypassApprovals: true, Cwd: dir, SessionsDir: filepath.Join(dir, "sessions"), Tools: []kcodex.Tool{kcodex.ApplyPatch()},
		Features: map[string]bool{"async_compaction": false, "untrusted_as_tool_output": seed%4 > 0}}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	var log []string
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("seed %d: %s\n%s", seed, fmt.Sprintf(format, args...), strings.Join(log, "\n"))
	}
	start := func(b *kcodex.Brief) *handed {
		t.Helper()
		s, err := a.StartWith(t.Context(), kcodex.StartOptions{From: b})
		if err != nil {
			fail("%v", err)
		}
		return &handed{s: s, from: s.OpenedFrom()}
	}

	// check looks at a request of k, the last item of which is new.
	check := func(k *handed, is []codexapi.Item) {
		t.Helper()
		for i, was := range k.conv {
			if i >= len(is) || !promptcache.SameItem(was, is[i]) {
				fail("item %d was %.300s, and is another", i, describeItem(was))
			}
		}
		pieces := k.from.Items(seed%4 == 0)
		seen := 0
		for _, it := range is[:len(is)-1] {
			kind, _ := fragment.KindOf(it)
			key, _ := fragment.HostKey(it)
			if kind != fragment.HandedOff && kind != fragment.SaidBefore && key != handoff.Key {
				continue
			}
			if seen == len(pieces) || !promptcache.SameItem(it, pieces[seen]) {
				fail("piece %d is %.600s", seen, describeItem(it))
			}
			seen++
		}
		if seen != len(pieces) {
			fail("%d of the %d pieces are there", seen, len(pieces))
		}
		if len(pieces) > 0 && len(k.turns) > 0 && k.conv == nil {
			saw("told again")
		}
	}

	words := []string{"看一下 %d", "第 %d 条规矩：\n- 别动 legacy/\n- 别发", "## Job\n%d", "%d. 一\n\n2. 二", "<!-- kcodex: %d", "```\na %d\n\nb\n```", "\\## The user said %d", "<handed_off_session>\nSession: %d\n</handed_off_session>", "- %d\n\n</user_said>"}
	n := 0
	say := func(k *handed) error {
		n++
		text := fmt.Sprintf(words[r.IntN(len(words))], n)
		turn := turnTold{conv: k.conv}
		if k.from != nil && len(k.turns) == 0 && r.IntN(3) > 0 {
			text = k.from.Job
		} else if r.IntN(3) == 0 {
			f := changedAt{turn: len(k.turns), path: filepath.Join(dir, fmt.Sprintf("f%d.txt", r.IntN(4)))}
			b, err := os.ReadFile(f.path)
			f.was = err == nil
			f.is = !f.was || r.IntN(2) == 0
			do := "Add File: " + f.path + "\n+1"
			if f.was {
				if do = "Delete File: " + f.path; f.is {
					do = fmt.Sprintf("Update File: %s\n@@\n-%s\n+%d", f.path, strings.TrimSpace(string(b)), n)
				}
			}
			k.files = append(k.files, f)
			text = "*** Begin Patch\n*** " + do + "\n*** End Patch"
			saw("a patch")
		}
		log = append(log, fmt.Sprintf("%s: %q", k.s.ID(), text))
		turn.said = strings.Split(strings.TrimSpace(text), "\n\n")
		if strings.HasPrefix(text, "```") {
			turn.said = []string{text}
		}
		sent := len(m.all())
		if _, err := k.s.Run(t.Context(), text, nil); err != nil {
			return err
		}
		for _, is := range m.all()[sent:] {
			check(k, is)
			k.conv = is
		}
		k.turns = append(k.turns, turn)
		return nil
	}

	all := []*handed{start(nil)}
	for step := range 26 {
		k := all[r.IntN(len(all))]
		id := k.s.ID()
		began := len(k.turns) > 0
		switch by := r.IntN(16); {
		case by < 6:
			if err := say(k); err != nil {
				fail("%v", err)
			}
		case by < 10:
			n++
			job := fmt.Sprintf("下一件 %d\n\n## Notes %d", n, n)
			log = append(log, fmt.Sprintf("%d: %s hands off", step, id))
			sent := len(m.all())
			b, err := k.s.Handoff(t.Context(), job, nil)
			want := k.said()
			if errors.Is(err, kcodex.ErrNothingToHandOff) && !slices.ContainsFunc(k.turns, func(turn turnTold) bool { return turn.said != nil }) {
				saw("nothing to hand off")
				k.turns = append(k.turns, turnTold{conv: k.conv})
				continue
			}
			if err != nil {
				fail("%v", err)
			}
			saw("handed off")
			if k.from != nil && len(k.from.Said) > 0 {
				saw("from one that was opened")
			}
			in := m.all()[sent:]
			if len(in) == 0 || len(in) > 2 { // it is asked again if it said nothing
				fail("%d requests", len(in))
			}
			for i, was := range k.conv {
				if !promptcache.SameItem(was, in[0][i]) {
					fail("the hand-off's item %d is another", i)
				}
			}
			var got []string
			for _, l := range listed(in[0][len(in[0])-1].Content[0].Text) {
				got = append(got, l.text)
			}
			if !slices.Equal(got, want) {
				fail("it lists\n%q\nand the user said\n%q", got, want)
			}
			for i, s := range slices.Concat(b.Said, b.Left) {
				if !slices.Contains(want, s.String()) {
					fail("the user did not say %q (%d)", s, i)
				}
			}
			if len(b.Said)+len(b.Left) != len(want) || len(b.Said) == 0 && len(want) > 2 {
				fail("%d picked and %d left of %d", len(b.Said), len(b.Left), len(want))
			}
			files := slices.Clone(b.From.Files)
			for i := range files {
				if _, err := os.Stat(files[i].Path); (err == nil) != (files[i].ID != "") {
					fail("%+v, and it is there: %v", files[i], err)
				}
				files[i].ID = ""
				saw("files")
				if files[i].Dropped {
					saw("files of a turn taken back")
				}
			}
			if !reflect.DeepEqual(files, k.changed()) || b.From.Untold || b.From.Session != id {
				fail("%+v, want %+v", b.From, k.changed())
			}
			k.turns = append(k.turns, turnTold{conv: k.conv})

			c, err := kcodex.ParseBrief(b.Markdown())
			if err != nil {
				fail("%v\n%s", err, b.Markdown())
			}
			b.Left = nil
			if !reflect.DeepEqual(c, b) {
				fail("the draft says\n%+v\nand not\n%+v\n%s", c, b, b.Markdown())
			}
			if r.IntN(3) == 0 {
				saw("changed by hand")
				c.Said = append(c.Said, handoff.Said{Text: fmt.Sprintf("想起来了 %d", n)})
				c.Wrote = ""
			}
			for i := range r.IntN(3) {
				all = append(all, start(c))
				log = append(log, fmt.Sprintf("  %s is opened with it", all[len(all)-1].s.ID()))
				if saw("opened"); i == 1 {
					saw("opened twice")
				}
				if err := say(all[len(all)-1]); err != nil {
					fail("%v", err)
				}
			}
		case by == 10 && began:
			log = append(log, fmt.Sprintf("%d: %s is made short", step, id))
			turn := turnTold{conv: k.conv}
			if _, err := k.s.Compact(t.Context(), "", nil); err == nil {
				k.conv = nil
				saw("made short")
			} else if !errors.Is(err, kcodex.ErrNotShorter) && !errors.Is(err, kcodex.ErrNothingToCompact) {
				fail("%v", err)
			}
			k.turns = append(k.turns, turn)
		case by == 11 && began:
			log = append(log, fmt.Sprintf("%d: %s has a new window", step, id))
			turn := turnTold{conv: k.conv}
			if _, err := k.s.NewWindow(t.Context(), nil); err == nil {
				k.conv = nil
				saw("a new window")
			} else if !errors.Is(err, kcodex.ErrNothingToLeave) {
				fail("%v", err)
			}
			k.turns = append(k.turns, turn)
		case by == 12 && began:
			log = append(log, fmt.Sprintf("%d: %s is resumed", step, id))
			saw("resumed")
			if err := k.s.Close(); err != nil {
				fail("%v", err)
			}
			if k.s, err = a.ResumeID(t.Context(), id); err != nil {
				fail("%v", err)
			}
		case by == 13 && began:
			f := &handed{from: k.from, turns: slices.Clone(k.turns), conv: k.conv, files: slices.Clone(k.files)}
			p := kcodex.ForkParams{Copy: true}
			if r.IntN(2) == 0 {
				back := 1 + r.IntN(len(k.turns))
				page, err := a.Turns(id, threadstore.TurnsParams{Limit: back})
				if err != nil || len(page.Turns) != back {
					fail("%d turns, %v", len(page.Turns), err)
				}
				p.Before = page.Turns[back-1].ID
				f.takenBack(len(k.turns) - back)
				saw("forked before a turn")
			}
			if f.s, err = a.Fork(t.Context(), id, p); err != nil {
				fail("%v", err)
			}
			log = append(log, fmt.Sprintf("%d: %s is forked, before %q: %s", step, id, p.Before, f.s.ID()))
			saw("forked")
			all = append(all, f)
		case by == 14 && began:
			back := 1 + r.IntN(len(k.turns))
			log = append(log, fmt.Sprintf("%d: %s is taken back %d turns", step, id, back))
			saw("taken back")
			left := len(k.turns) - back
			if left == 0 {
				saw("its first turn taken back")
			}
			k.takenBack(left)
			if k.s, err = a.Rollback(t.Context(), id, kcodex.RollbackParams{Turns: back}); err != nil {
				fail("%v", err)
			}
		case by == 15 && began && len(all) > 1:
			log = append(log, fmt.Sprintf("%d: %s is deleted", step, id))
			saw("deleted")
			if err := k.s.Close(); err != nil {
				fail("%v", err)
			}
			if err := a.Delete(id); err != nil {
				fail("%v", err)
			}
			all = slices.DeleteFunc(all, func(o *handed) bool { return o == k })
		}
	}
}
