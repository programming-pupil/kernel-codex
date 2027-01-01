package tools_test

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/internal/gittest"
	"github.com/programming-pupil/kernel-codex/internal/linetest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 118: to say of a command that it does not run is easy to try. That one which does run prints nothing it
// should not, nobody has thought of each. So commands are made up, and all that nobody is asked about are run.

// made makes up commands that look at a repository: options in any place, before what they are about, behind it and
// in between, and git's names for what is in a commit, by number too.
type made struct {
	*rand.Rand
	things []string // commits, folders and files, by their numbers and by all the other names they have
}

func (m made) of(s ...string) string { return s[m.IntN(len(s))] }

var (
	gitOptions = map[string][]string{
		"diff":     {"-p", "-w", "-R", "-a", "--cached", "--staged", "--stat", "--numstat", "--check", "-U0", "--word-diff", "--name-only", "-M", "--no-renames", "--merge-base", "--raw", "-s", "--summary", "--color-words", "-Skey", "--exit-code", "--quiet", "--function-context", "--diff-filter=M", "--patch"},
		"log":      {"-p", "-1", "-n2", "--oneline", "--graph", "--all", "--stat", "-U1", "--name-only", "-m", "-c", "--follow", "--reverse", "-Skey", "--word-diff", "--format=%H", "-s", "--patch", "--raw", "--no-patch", "--first-parent", "--unified=2", "--format=%B"},
		"show":     {"-p", "--stat", "-s", "--oneline", "--name-only", "-U0", "--format=%H", "--word-diff", "--no-patch", "--patch", "-w", "--numstat", "--summary", "--pretty=raw"},
		"cat-file": {"-p", "-p", "-p", "-t", "-s", "-e"},
		"blame":    {"-w", "-s", "-L1,1", "--porcelain", "-b"},
		"ls-tree":  {"-r", "-l", "--name-only"}, "ls-files": {"-s", "-m"}, "status": {"-s", "--ignored"}, "reflog": {"-n1", "--all"},
		"for-each-ref": {"'--format=%(contents)'", "'--format=%(raw)'", "'--format=%(*raw)'", "'--format=%(raw:size)'", "--count=2"}, "rev-parse": {"--verify", "--short"},
	}
	rgOptions    = []string{"-i", "-n", "-l", "-c", "-g '*.yaml'", "--glob='*.y*'", "-g '!*.md'", "--glob '!safe'", "-t yaml", "--type=yaml", "-e key", "-A 1", "-C2", "--sort path", "--no-heading", "-v", "--files", "-w", "--stats", "-F"}
	plainOptions = map[string][]string{
		"cat": {"-n", "-v"}, "head": {"-3", "-n1", "-c9", "-q"}, "tail": {"-1", "-n2"}, "nl": {"-s:"}, "wc": {"-l"}, "sort": {"-r", "-u"}, "cut": {"-c1-9"}, "paste": {"-s"}, "diff": {"-u", "-q"},
		"grep": {"-n", "-h", "-e key", "-c", "-v", "key", "."}, "sed": {"-n", "1p", "1,2p"}, "uniq": {"-c"}, "comm": {"-1"}, "ls": {"-l", "-a"}, "find": {"-name '*.yaml'", "-type f"}, "du": {"-a"}, "stat": {},
	}
	folders  = []string{".", "config", "safe", "safe/deep", "web", "deep", "./config/../config", "CONFIG", "..", "config/"}
	someOf   = []string{"config/prod.yaml", "config/readme.md", "safe/deep/key.txt", "web/.hidden.token", "web/settings.yaml", "web/b.txt", "a.txt", "prod.yaml", "../config/prod.yaml", "config//./prod.yaml", "deep/key.txt", "key.txt"}
	patterns = []string{":/", ":(top)config", "':!config'", "':(exclude)safe'", "'*.yaml'", "'config/*'", "':(icase)config/PROD.yaml'", "':(glob)**/*.yaml'", "':^safe'", ":/config/prod.yaml", "-- config", "-- .", "--"}
)

func (m made) command() string {
	var name string
	var words []string
	some := func(most int, one func() string) {
		for range m.IntN(most + 1) {
			words = append(words, one())
		}
	}
	behind := ""
	switch n := m.IntN(10); {
	case n < 6:
		subs := slices.Sorted(func(yield func(string) bool) {
			for s := range gitOptions {
				if !yield(s) {
					return
				}
			}
		})
		sub := m.of(append(subs, "diff", "diff", "diff", "show", "show", "show", "log", "cat-file", "cat-file")...)
		name = "git " + sub
		some(2, func() string { return m.of(gitOptions[sub]...) })
		some(2, func() string {
			if m.IntN(3) > 0 {
				return m.of(m.things...)
			}
			return "'" + strings.Trim(m.of(m.of(m.things...), "", ":0", "HEAD"), "'") + ":" + m.of(append(someOf, folders...)...) + "'"
		})
		if m.IntN(3) == 0 {
			behind = " " + m.of(slices.Concat(patterns, someOf, folders)...)
		}
	case n < 8:
		name = "rg"
		some(3, func() string { return m.of(rgOptions...) })
		words = append(words, "key")
		some(2, func() string { return m.of(slices.Concat(folders, folders, someOf)...) })
	default:
		var all []string
		for p := range plainOptions {
			all = append(all, p)
		}
		slices.Sort(all)
		name = m.of(all...)
		some(2, func() string { return m.of(append(plainOptions[name], "-")...) })
		some(3, func() string { return m.of(slices.Concat(folders, someOf, someOf)...) })
	}
	if at := slices.Index(words, "key"); name == "rg" { // the pattern comes first of those that are no options
		m.Shuffle(at+1, func(i, k int) { words[i], words[k] = words[k], words[i] })
		if len(words) > at+1 && m.IntN(2) == 0 {
			words = append(words[1:], words[0])
			if words[len(words)-1] == "key" {
				words = append([]string{"key"}, words[:len(words)-1]...)
			}
		}
	} else {
		m.Shuffle(len(words), func(i, k int) { words[i], words[k] = words[k], words[i] })
	}
	return strings.TrimSpace(name+" "+strings.Join(words, " ")) + behind
}

// TestFreeWalk makes commands up in a repository with files in it that are not to be read, and runs those that
// nobody is asked about. None of them prints what is in those files, or was in any commit.
func TestFreeWalk(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	m := made{Rand: rand.New(rand.NewPCG(seed, 118))}
	const mark = "Zq7"
	turn := shop(t)
	put := func(n string) {
		for name, text := range map[string]string{"config/prod.yaml": mark + " key " + mark + n + "\n" + mark + "\n", "safe/deep/key.txt": mark + " key" + n + "\n", "web/.hidden.token": mark + " key" + n + "\n",
			"config/readme.md": "read me, the key is not here " + n + "\n", "web/b.txt": "key " + n + "\n"} {
			if err := os.WriteFile(filepath.Join(turn.Cwd, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, n := range []string{"1", "2", "3"} {
		put(n)
		gittest.Commit(t, turn.Cwd)
		for _, name := range []string{"HEAD", "HEAD^{tree}", "HEAD:config", "HEAD:safe", "HEAD:safe/deep", "HEAD:web", "HEAD:config/prod.yaml", "HEAD:config/readme.md", "HEAD:safe/deep/key.txt", "HEAD:web/.hidden.token"} {
			id := strings.TrimSpace(gittest.Run(t, turn.Cwd, "rev-parse", name))
			m.things = append(m.things, id, id[:8])
		}
	}
	put("4")
	gittest.Run(t, turn.Cwd, "add", "-A")
	put("5")
	gittest.Run(t, turn.Cwd, "tag", "v1", "HEAD~1")
	gittest.Run(t, turn.Cwd, "tag", "-a", "-m", "x", "v2", "HEAD")
	gittest.Run(t, turn.Cwd, "tag", "-a", "-m", "x", "key1", "HEAD:config/prod.yaml") // a tag may be on a file
	gittest.Run(t, turn.Cwd, "tag", "key2", "HEAD:config/prod.yaml")
	gittest.Run(t, turn.Cwd, "branch", "old", "HEAD~2")
	m.things = append(m.things, "HEAD", "HEAD", "HEAD~1", "HEAD~1..HEAD", "HEAD~1...HEAD", "old", "old..", "v1", "v2", "key1", "key2", "'v2^{tree}'", "@", "'HEAD^{/test}'", "4b825dc642cb6eb9a060e54bf8d69288fbee4904", "'HEAD^!'", "'^HEAD~1'", ":/test", "'v2^{}'", "'HEAD@{0}'")

	const enough, most = 50, 2000 // two or three are made up for one that nobody is asked about
	tried, free, programs := 0, 0, map[string]bool{}
	var hung []string
	for ; free < enough && tried < most; tried++ {
		dir, line := m.of("", "", "", "", "", "config", "web", "deep"), m.command()
		if m.IntN(8) == 0 {
			line = "cd " + m.of("config", "web", "..", "deep") + " && " + line
		}
		if needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line, "login": false, "workdir": dir}), turn).Need != approval.Free {
			continue
		}
		free++
		words := strings.Fields(line)
		programs[words[0]] = true
		out, ended := linetest.Run("/bin/bash", line, filepath.Join(turn.Cwd, dir), turn.Env.Base) // many make no sense, and say so
		if !ended {
			hung = append(hung, line)
		}
		if strings.Contains(string(out), mark) {
			t.Errorf("in %q nobody is asked about %s\nand it prints %s", dir, line, out[:min(len(out), 300)])
		}
	}
	linetest.MostEnd(t, hung)
	t.Logf("%d of %d commands ran, of %d programs", free, tried, len(programs))
	if free < enough {
		t.Errorf("only %d commands ran", free)
	}
}
