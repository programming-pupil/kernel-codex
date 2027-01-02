package cage_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/internal/gittest"
)

// TestUsual: what people do all day goes on in a cage as it does without one, to the letter: no line more that says what
// is not permitted, and no other exit code. Each of the rules in base.go is here for something in here.
func TestUsual(t *testing.T) {
	here(t)
	for name, tt := range map[string]struct {
		program, line string // what it takes, and what runs
	}{
		"a pipe":                       {"sh", "printf 'b\\na\\n' | sort | head -n 1"},
		"here documents":               {"bash", "cat <<EOF\none $((1+1))\nEOF\ncat <<<two"},
		"and in zsh":                   {"zsh", "cat <<EOF\none $((1+1))\nEOF\ncat <<<two; print -l *(.N) >/dev/null"},
		"a process given":              {"bash", "diff <(echo a) <(echo a) && echo same"},
		"in the background":            {"sh", "sleep 5 & kill $!; wait $! 2>/dev/null; echo $?"},
		"nowhere":                      {"sh", "echo x >/dev/null 2>&1; head -c 4 /dev/zero | wc -c; head -c 4 /dev/urandom | wc -c; echo x >/dev/stderr"},
		"temporary":                    {"sh", "f=$(mktemp $TMPDIR/x.XXXX) && echo x >$f && cat $f && rm $f; d=$(mktemp -d $TMPDIR/x.XXXX) && rmdir $d && echo ok"},
		"make and move":                {"sh", "mkdir -p new/er && echo x >new/er/a && mv new/er/a new/b && ln -s b new/c && cat new/c && chmod 600 new/b && touch -t 203001010000 new/b && rm -r new && echo ok"},
		"who and where":                {"sh", "id -un; pwd; hostname >/dev/null && uname && date -r 0 +%Y; ls -la src | wc -l"},
		"ls of what is not to be read": {"sh", "ls -l config | wc -l; test -f config/secrets.yaml && echo there; stat -f %z config/secrets.yaml"},
		"git":                          {"git", "echo more >>src/main.go; git status --short; git add -A && git commit -qm two && git log --format=%s; echo more >>src/plain; git stash -q && git stash pop -q; git diff --stat; git checkout -q -b b && git branch"},
		"python":                       {"python3", "python3 -c 'import os, subprocess, tempfile, hashlib, sqlite3, datetime\nprint(subprocess.run([\"echo\", \"hi\"], capture_output=True).stdout, os.path.exists(\"config/secrets.yaml\"), os.cpu_count() > 0)\nwith tempfile.TemporaryDirectory() as d: print(len(os.listdir(d)))'"},
		"python, in many":              {"python3", "python3 -c 'import multiprocessing as m\nif __name__ == \"__main__\":\n with m.get_context(\"fork\").Pool(2) as p: print(p.map(abs, [-1, -2]))\n print(m.Lock())'"},
		"python, and a terminal":       {"python3", "python3 -c 'import os, pty\nm, s = pty.openpty()\nos.write(s, b\"hi\"); print(os.read(m, 9))\nf = os.open(os.ttyname(s), os.O_RDWR | os.O_NOCTTY); os.write(f, b\"ho\"); print(os.read(m, 9), os.get_terminal_size(f))'"},
		"node":                         {"node", "node -e 'const c=require(\"child_process\"),f=require(\"fs\"),o=require(\"os\");console.log(c.execSync(\"echo hi\").toString(),f.existsSync(\"config/secrets.yaml\"),o.cpus().length>0)'"},
		"perl":                         {"perl", "perl -e 'print \"ok\\n\"'"},
	} {
		if _, err := exec.LookPath(tt.program); err != nil || (tt.program == "git" || tt.program == "python3") && strings.HasPrefix(where(tt.program), "/usr/bin/") {
			continue // macOS's own asks to install something
		}
		said := map[cage.Kind]string{}
		for _, kind := range []cage.Kind{"", cage.Agreed, cage.Whole} {
			dir := shop(t)
			if tt.program == "git" {
				must(t, os.RemoveAll(dir+"/.git"))
				// Git looks into what was changed as it was last told of, for it cannot tell which came first.
				for _, name := range []string{"config/secrets.yaml", "deep/er/shop.env", "shared/keys/k1"} {
					must(t, os.Chtimes(dir+"/"+name, time.Unix(1e9, 0), time.Unix(1e9, 0)))
				}
				gittest.Commit(t, dir)
			}
			args := []string{tt.program, "-c", tt.line}
			if !strings.HasSuffix(tt.program, "sh") {
				args[0] = "sh"
			}
			if kind != "" {
				d := shopTable(t, dir, access.Line{At: access.Workspace, Sub: ".git", Mode: access.Write}, access.Line{At: access.SlashTmp, Mode: access.Write})
				args = append(before(t, cage.Of(d, kind)), args...)
			}
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Dir, cmd.Env = dir, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Dir(dir) + "/elsewhere", "TMPDIR=" + filepath.Dir(dir) + "/elsewhere",
				"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@shop.test", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@shop.test"}
			out, _ := cmd.CombinedOutput()
			said[kind] = strings.ReplaceAll(string(out), dir, "DIR") + cmd.ProcessState.String()
			if said[kind] != said[""] {
				t.Errorf("%s: in the cage %s\n%s\nand without\n%s", name, kind, said[kind], said[""])
			}
		}
		t.Logf("%s: %q", name, said[""])
	}
}

func where(program string) string {
	path, _ := exec.LookPath(program)
	return path
}
