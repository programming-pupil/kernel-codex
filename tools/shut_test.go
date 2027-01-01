package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/internal/gittest"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 118: what is not to be read, and the commands that would.

// shop is a repository with what nobody is to read in it: a folder, a file, and a file that git leaves out.
func shop(t *testing.T) tools.Turn {
	t.Helper()
	turn := looker(t, usershell.Bash, nil, "PATH="+fakeRg(t)+":/usr/bin:/bin")
	for name, text := range map[string]string{"config/prod.yaml": "key: made up\n", "config/readme.md": "read me\n", "safe/deep/key.txt": "made up\n", "web/.hidden.token": "made up\n"} {
		path := filepath.Join(turn.Cwd, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../config/prod.yaml", filepath.Join(turn.Cwd, "web", "settings.yaml")); err != nil {
		t.Fatal(err)
	}
	gittest.Commit(t, turn.Cwd)
	turn.Door = doorFor(t, turn.Cwd, map[string]any{".": "write", "config/prod.yaml": "deny", "safe": "deny", "**/*.token": "deny"})
	return turn
}

// fakeRg is a folder with a program called rg in it. It searches as rg does, and says with --files what it would
// read: all but what has a dot in front. What -g and -t leave out it reads too, and says so.
func fakeRg(t *testing.T) string {
	t.Helper()
	const script = `#!/bin/sh
files= known= text= n=$#
next() { a=$1; n=$((n-1)); }
for a; do case $a in -e|--regexp|--files) known=1;; esac; done
while [ $n -gt 0 ]; do
	next "$1"; shift
	case $a in
	--files) files=1 known=1;;
	--) while [ $n -gt 0 ]; do
			next "$1"; shift
			if [ "$known" ]; then set -- "$@" "$a"; else text=$a known=1; fi
		done;;
	-e|--regexp) next "$1"; shift; text=$a known=1;;
	-[ABCMTdgjmrt]|--glob|--iglob|--type|--type-not|--sort|--sortr|--color|--context|--max-count|--max-depth|--max-columns) next "$1"; shift;;
	-*) ;;
	*) if [ "$known" ]; then set -- "$@" "$a"; else text=$a known=1; fi;;
	esac
done
[ $# -gt 0 ] || set -- .
for at; do
	if [ -f "$at" ]; then
		if [ "$files" ]; then printf '%s\0' "$at"; else grep -Hn -e "$text" "$at"; fi
	elif [ "$files" ]; then
		find "$at/." -name '.?*' -prune -o -type f -print0
	else
		find "$at/." -name '.?*' -prune -o -type f -exec grep -Hn -e "$text" {} +
	fi
done
exit 0
`
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestShut: a command that reads what is shut does not run, whoever agrees and whatever rule lets it; one that may
// is asked about, with the file in the question, and "from now on" is not to be had; and the others are as before.
func TestShut(t *testing.T) {
	turn := shop(t)
	change := func(n string) { // in each commit another key, and another word in what may be read
		for name, text := range map[string]string{"config/prod.yaml": "key: made up " + n + "\n", "config/readme.md": "read me " + n + "\n"} {
			if err := os.WriteFile(filepath.Join(turn.Cwd, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	change("2")
	gittest.Commit(t, turn.Cwd)
	gittest.Run(t, turn.Cwd, "tag", "-a", "-m", "the second", "v1")
	gittest.Run(t, turn.Cwd, "tag", "-a", "-m", "a file", "key1", "HEAD:config/prod.yaml")
	change("3")
	blob := strings.TrimSpace(gittest.Run(t, turn.Cwd, "rev-parse", "HEAD:config/prod.yaml"))
	folder := strings.TrimSpace(gittest.Run(t, turn.Cwd, "rev-parse", "HEAD:config"))
	head := strings.TrimSpace(gittest.Run(t, turn.Cwd, "rev-parse", "HEAD"))
	rules := rulesOf(t, "prefix_rule(pattern = [\"cat\"], decision = \"allow\")\nprefix_rule(pattern = [\"python3\"], decision = \"allow\")\n")
	const free, no, told, plain = "runs", "does not run", "asked, and told which", "asked"
	cases := []struct{ cmd, dir, want string }{
		{"cat config/readme.md", "", free},
		{"cat config/prod.yaml", "", no},
		{"cat config/readme.md | head -1; head -3 ./config//../config/prod.yaml", "", no},
		{"cat web/settings.yaml", "", no}, // a link to it
		{"cat CONFIG/readme.md prod.yaml", "config", no},
		{"cd config && cat prod.yaml", "", no},
		{"ls safe", "", no},
		{"ls config", "", free},
		{"wc -l safe/deep/key.txt", "", no},
		{"grep -n key config/prod.yaml", "", no},
		{"cat missing.token", "", no},
		{"rg key config", "", no},
		{"rg key", "", no},
		{"rg key deep -g '!*.token'", "", free},
		{"rg key -i", "", no}, // an option behind what is searched for is no folder
		{"rg key -g '*.yaml'", "", no},
		{"rg -i key --glob='*.yaml' -n", "", no},
		{"rg key config -t yaml", "", no},
		{"rg key -t yaml config", "", no},
		{"rg key web -i", "", free},
		{"rg key -i", "web", free},
		{"rg key -i", "safe", no},
		{"rg key web", "", free}, // what it would come by begins with a dot, and rg says so
		{"rg key deep", "", free},
		{"echo a | rg key", "", free},
		{"grep -rn key .", "", told}, // -r is not on the list
		{"grep -rn key web", "", told},
		{"grep -rn key deep", "", plain},
		{"find . -name '*.yaml'", "", free}, // names alone
		{"find . -name '*.yaml' -exec cat {} +", "", told},
		{"cat config/*", "", told},
		{"cp config/prod.yaml /dev/stdout", "", told},
		{"cp config/readme.md /dev/stdout", "", plain},
		{"cp -r config out", "", told}, // who takes along a folder takes what is in it
		{"tar czf - .", "", told},
		{"cd safe && tar cf - deep", "", told},
		{"rsync -a $PWD/config/ out", "", told},
		{"git mv config conf", "", told},
		{"cp a.txt config", "", plain}, // what is there already is not read
		{"cp -t config a.txt", "", plain},
		{"cp -rt out config", "", told}, // where it goes comes first, and the last word is what is taken
		{"cp -rtout config", "", told},
		{"mv -t out config", "", told},
		{"cp --target-directory=out -r config", "", told},
		{"cp -r --target-directory out config", "", told},
		{"cp -S .tt -r deep config", "", plain},
		{"rsync -rt config out", "", told}, // times, here
		{"rsync -rt deep config", "", plain},
		{"cp -r deep out", "", plain},
		{"npm install .", "", plain},
		{"go vet .", "", plain},
		{"grep -fconfig/prod.yaml a.txt", "", told},
		{"make -fconfig/prod.yaml", "", told}, // of a program that is not on the list
		{"curl file://$PWD/config/prod.yaml", "", told},
		{"curl \"file://${PWD}/config/prod.yaml\"", "", told},
		{"python3 -c \"print(open('config/prod.yaml').read())\"", "", told},
		{"python3 x.py --key=safe/deep/key.txt", "", told},
		{"ls && cd safe/deep && tac key.txt", "", told},
		{"ls; cd config; cat prod.yaml", "", told},
		{"(cd config; cat prod.yaml)", "", told},
		{"ls", "safe", no},
		{"ls -la", "safe/deep", no},
		{"rg key", "safe/deep", no},
		{"cd safe/deep && rg key", "", no},
		{"git log --oneline", "safe", no},
		{"make", "safe", told},
		{"cat < config/prod.yaml", "", told},
		{"A=1 cat config/prod.yaml", "", told},
		{"cat config/{prod,app}.yaml", "", told},
		{"cat con\"fig/prod\".yaml $X", "", told},
		{"cat con\"fig/prod\".yaml", "", no},
		{"cat \"$PWD/config/prod.yaml\"", "", told},
		{"bash -c 'cd config && cat prod.yaml'", "", told},
		{"cd web && ls; cat config/prod.yaml", "", no}, // and if there is no web
		{"cd web && cat b.txt config", "", free},       // another config, and there is none
		{"cat $(echo config/prod.yaml)", "", told},
		{"make", "", plain},
		{"git status --short", "", free},
		{"git log --oneline", "", free},
		{"git show HEAD:config/readme.md", "", free},
		{"git show HEAD:config/prod.yaml", "", no},
		{"git show HEAD:./prod.yaml", "config", no},
		{"git show :/config/prod.yaml", "web", no},
		{"git blame config/prod.yaml", "", no},
		{"git diff -- config/prod.yaml", "", no},
		{"git show", "", no}, // the commit that had it
		{"git log -p", "", no},
		{"git log -p -- config ':(exclude)config/prod.yaml' ':!*.token'", "", free},
		{"git show --stat", "", free},
		{"git cat-file -p " + blob, "", told},
		{"git show " + blob, "", told},
		{"git cat-file -p " + head, "", free},
		{"git show key1", "", told}, // a tag may be on a file
		{"git for-each-ref '--format=%(refname) %(*raw)'", "", told},
		{"git for-each-ref '--format=%(refname) %(contents)'", "", free},
		{"git show " + folder, "", free}, // names alone
		{"git show " + folder + ":prod.yaml", "", told},
		{"git cat-file -p " + folder + ":prod.yaml", "", told},
		{"git show 'HEAD^{tree}:config/prod.yaml'", "", no},
		{"git diff " + blob + " HEAD:config/readme.md", "", told},
		{"git diff HEAD:config/readme.md " + blob, "", told},
		{"git diff HEAD~1:config HEAD:config", "", told},
		{"git diff 'HEAD~1^{tree}' 'HEAD^{tree}'", "", no}, // from the top, so that the names say it
		{"git diff 4b825dc642cb6eb9a060e54bf8d69288fbee4904 HEAD:config", "", told},
		{"git diff --stat HEAD~1 HEAD", "", free},
		{"git diff HEAD~1 HEAD", "", no}, // a commit by any name is one
		{"git diff HEAD~1..HEAD", "", no},
		{"git diff HEAD~1...HEAD -- config/readme.md", "", free},
		{"git log -p '^HEAD~1' HEAD -- config/readme.md", "", free},
		{"git show 'HEAD^!' -- config/readme.md", "", free},
		{"git show v1 -- config/readme.md", "", free},
		{"git diff", "config", no},
		{"git show --stat " + head[:9], "", free},
	}
	t.Run("all", func(t *testing.T) { // which ends when those in it have
		for _, tt := range cases {
			t.Run(tt.cmd, func(t *testing.T) {
				t.Parallel()
				for _, listed := range []bool{true, false} {
					turn := turn
					if !listed {
						turn.Looks = nil
					}
					turn.Rules = rules
					r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": tt.cmd, "login": false, "workdir": tt.dir}), turn)
					got := plain
					switch {
					case r.Need == approval.Free && len(r.Shut) == 0:
						got = free
					case r.Need == approval.Forbidden && len(r.Shut) > 0 && r.Shut[0].Sure:
						got = no
					case r.Need == approval.Must && len(r.Shut) > 0 && !r.Shut[0].Sure:
						got = told
					}
					want := tt.want
					if !listed && want == free && !strings.HasPrefix(tt.cmd, "cat") {
						want = plain // as without the list, but for what a rule lets
					}
					if got != want || len(r.Shut) > 0 && (!r.Once || r.Keys() != nil || r.Keep != nil) {
						t.Errorf("%s (list %v): %s, want %s\n%+v\n%+v", tt.cmd, listed, got, want, r.Shut, r.Parts)
					}
				}
			})
		}
	})
	turn.Door = nil
	for _, cmd := range []string{"cat config/prod.yaml", "rg key", "git show HEAD:config/prod.yaml"} {
		if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": cmd, "login": false}), turn); r.Need != approval.Free {
			t.Errorf("%s, and nothing is shut: %+v", cmd, r)
		}
	}
}

// TestShutWords: what the model reads names the file, the line, and who can say otherwise.
func TestShutWords(t *testing.T) {
	turn := shop(t)
	need := func(cmd string) approval.Request {
		return needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": cmd, "login": false}), turn)
	}
	path := filepath.Join(turn.Cwd, "config", "prod.yaml")
	line := access.Line{At: access.Workspace, Sub: "config/prod.yaml", Mode: access.Deny}.String()
	for _, tt := range []struct {
		cmd  string
		by   approval.By
		want []string
		not  string
	}{
		{"cat config/prod.yaml", approval.ByPermissions, []string{"did not run", path, line, "Nobody can be asked"}, "Leave out"},
		{"git log -p", approval.ByPermissions, []string{"did not run", path, line, "Nobody can be asked", "Leave out by name"}, "go-ahead"},
		{"cat config/*", approval.ByPermissions, []string{"did not run", path, line, "Nobody is asked about anything here"}, "can be asked"},
		{"cat config/*", approval.ByNobody, []string{"nobody is here to give it", path, line}, "Nobody can be asked"},
	} {
		said := approval.Answer{Decision: approval.Denied, By: tt.by}.Refusal(need(tt.cmd))
		if slices.ContainsFunc(tt.want, func(w string) bool { return !strings.Contains(said, w) }) || strings.Contains(said, tt.not) {
			t.Errorf("%s, by %s: %s", tt.cmd, tt.by, said)
		}
	}
}
