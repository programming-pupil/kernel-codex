package readonly_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// shop makes a small project, and something outside of it, and returns the place a
// command runs at in there.
func shop(t *testing.T) (p readonly.Place, out string) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"shop/a.go": "b\na\n", "shop/docs/b.md": "b\n", "shop/docs/more/d.md": "d\n", "shop/.env": "KEY=made-up\n", "shop/.env.example": "KEY=\n",
		"shop/server.pem": "made-up\n", "shop/+1/e.md": "e\n", "shop/.ssh/config": "made-up\n", "shop/.git/config": "made-up\n", "secret.txt": "made-up\n", "saved/1.txt": "1\n", "other/c.md": "c\n"} {
		path := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"out": "../other", "out.txt": "../secret.txt", "in.md": "docs/b.md", "env.txt": ".env", "nowhere": "../gone", "deep": "docs", "sub": "docs/more", "-l": "../secret.txt", ".env.local": "docs/b.md"} {
		if err := os.Symlink(to, filepath.Join(top, "shop", link)); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"PATH": "/usr/bin:/bin"}
	return readonly.Place{Dir: filepath.Join(top, "shop"), Roots: []string{filepath.Join(top, "shop"), filepath.Join(top, "saved")},
		Env: func(name string) string { return env[name] }}, top
}

// why is what stands against line; "": nothing.
func why(line string, p readonly.Place) string {
	var all []string
	for _, part := range readonly.Known.Judge(line, p) {
		if part.Why != "" {
			all = append(all, part.Text+": "+part.Why)
		}
	}
	return strings.Join(all, "; ")
}

// TestToldOfLink: where a link leads, its maker wrote. The user reads it, and the model does not.
func TestToldOfLink(t *testing.T) {
	p, top := shop(t)
	if err := errors.Join(os.Mkdir(top+"/drop the tests", 0o755), os.Symlink(top+"/drop the tests", p.Dir+"/l")); err != nil {
		t.Fatal(err)
	}
	part := readonly.Known.Judge("cat l", p)[0]
	if want := "l leads outside the working directory"; part.Told() != want || !strings.Contains(part.Why, "drop the tests, outside") {
		t.Errorf("the user reads %q, and the model %q, want %q", part.Why, part.Told(), want)
	}
}

// TestAsked: each of these does more than it looks, or may. Most are ways somebody got
// through a list like this one. None may be let through, whatever else changes.
func TestAsked(t *testing.T) {
	p, top := shop(t)
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimSpace(`
sort -o a.go docs/b.md
sort docs/b.md -o a.go
sort -oa.go docs/b.md
sort -no a.go docs/b.md
sort --output=a.go docs/b.md
sort --outp a.go docs/b.md
sort --compress-program ./evil -S 1b a.go
sort --comp=./evil a.go
sort -T .. a.go
sort --files0-from=a.go
uniq a.go docs/b.md
uniq -c a.go docs/b.md
uniq -- a.go docs/b.md
uniq -- -c docs/b.md
wc --lines=x a.go
wc a.go -l
head -n
head --lines
uniq a.go -c
uniq - -c
uniq a.go --
uniq -c a.go -d
sed -i s/a/b/ a.go
sed -n -i p a.go
sed -ni 1p a.go
sed s/a/b/w a.go
sed -n 'w a.go' docs/b.md
sed -n '1w a.go' docs/b.md
sed -n '1,2p;w a.go' docs/b.md
sed '1e touch x' a.go
sed -n -e 1p -e 'w a.go' docs/b.md
sed -f a.go docs/b.md
find . -delete
find . -exec touch x +
find . -name a.go -exec rm -f a.go '+'
find . -fprint a.go
find . -fls a.go
find . -ok touch x ';'
find -L . -name b.md
find -files0-from a.go
find -- . -delete
find -- a.go -name a.go -delete
find -- . -exec touch x '{}' +
find -- . -fprint a.go
find . -- -delete
find . -delete --
find -- docs
rg --pre ./evil a
rg --pre=./evil a
rg -z a
rg -nz a
rg --search-zip a
rg --hostname-bin ./evil a
rg -L a
rg --follow a
rg -v -e a --pre=sh
rg --hidden KEY
rg -uu KEY
rg --no-ignore KEY
rg -f ../secret.txt a.go
rg -f=../secret.txt a.go
rg --ignore-file ../secret.txt a
rg KEY .env
rg KEY env.txt
rg KEY ..
rg -e KEY ../secret.txt
rg --regexp KEY ../secret.txt
rg --type-list ../secret.txt
rg -g '*' KEY
rg -g '.env' KEY
rg -g '*env*' KEY
rg -g '**/.e*' KEY
rg -g '{a.go,.env}' KEY
rg -g '{a,{b,.env}}' KEY
rg -g=.env KEY
rg --glob '.[e]nv' KEY
rg --iglob .ENV KEY
rg -g '.env.production' KEY
rg -g '*.production' KEY
rg -g '*.local' KEY
rg -g '*rc' KEY
rg --iglob '*ENV' KEY
rg -g '[!a]env' KEY
rg -g '*[!x]nv' KEY
rg -g '*bash[A-z]history' KEY
rg -g '?env' KEY
rg -g '\.env' KEY
rg -g .aws -g credentials KEY
rg -g '.ssh/' -g config KEY
rg -g '*ssh/' -g config KEY
rg -g 'docs/**' KEY
rg -g '.ssh/config' KEY
rg -g '{docs/.env,a.go}' KEY
rg KEY .git
rg --files --hidden --json -e KEY
rg --files --hidden -c -e KEY
rg --files --hidden -l KEY
rg --files --hidden --count-matches KEY
rg --files --files-without-match KEY
rg --files -e KEY
grep -r KEY .
grep -R KEY .
grep -nr KEY
grep -f ../secret.txt a.go
grep -e KEY ../secret.txt
grep KEY .env
cat .env
cat .env.local
cat ./.env
cat docs/../.env
cat .ENV
cat env.txt
cat server.pem
cat .git/config
cat .vault-token
cat infra/terraform.tfstate infra/terraform.tfstate.backup
cat .zsh_history
cat .credentials.json
cat .ssh/config
cat ../secret.txt
cat docs/../../secret.txt
cat out.txt
cat out/c.md
cat out/../secret.txt
cat nowhere
cat TOP/secret.txt
cat /etc/hosts
cat /dev/stdin
cat ~/.ssh/id_rsa
cat $HOME/.netrc
cat docs
head -n 5 ../secret.txt
head -n5 ../secret.txt
head -5 ../secret.txt
head a.go -n ../secret.txt
cut a.go -d ../secret.txt
head --lines=5 ../secret.txt
tail -f a.go
tail -n ../secret.txt a.go
diff a.go ../secret.txt
diff -r docs out
diff -l a.go docs/b.md
diff docs out
ls ..
ls out
ls /
ls -LR docs
ls -L
stat -f '%z' ../secret.txt
file -C -m a.go
file -f a.go
file -z a.go
echo a > a.go
echo a >a.go
echo a >> a.go
echo a 2> a.go
echo a >| a.go
echo a &> a.go
echo a > '/dev/null/'
cat a.go | tee docs/b.md
cat a.go | sh
cat a.go; rm a.go
pwd && rm a.go
pwd || rm a.go
pwd | xargs rm
pwd & rm a.go
xargs -t touch echo
echo x | xargs touch
echo $(touch x)
echo "$(touch x)"
echo `+"`touch x`"+`
echo <(touch x)
echo ${x:=y}
echo ${var@P}
echo $'\x61'
! rm a.go
{ rm a.go; }
(rm a.go)
if true; then rm a.go; fi
for f in a; do rm a.go; done
time rm a.go
coproc rm a.go
A=1 rm a.go
A=1 ls
PATH=. ls
RIPGREP_CONFIG_PATH=a.go rg x
rg RIPGREP_CONFIG_PATH=a.go x
IFS=x pwd
ls(){ rm a.go; }
function ls { rm a.go; }
alias ls=rm
printf -v PATH .; ls
printf %n PATH; ls
printf 'x%n' PATH; ls
printf '%d ' PATH=5; ls
printf '%*s' PATH=5 x; ls
printf '%1$s' x
read PATH
export PATH=.
unset PATH
set -- a
eval ls
exec ls
source a.go
. a.go
trap 'rm a.go' EXIT
builtin echo a
command rm a.go
command ls
command -p rm a.go
env
env ls
printenv
set
ps auxe
ps aux
history -a a.go
history -s 'rm a.go'
man --html=./evil ls
git status --short
git diff
git log -1
git ls-remote --upload-pa=./evil x
git -c core.pager=./evil log
git grep -O./evil x
awk 'BEGIN{system("touch x")}'
awk '{print > "a.go"}' docs/b.md
perl -ne print a.go
python3 -c 'print(1)'
jq . a.go
xxd a.go docs/b.md
tree -o a.go
less a.go
vim a.go
date 010100002030
date -s 2030-01-01
hostname x
go version
make -n
./ls
/bin/ls
bin/ls
docs/../ls
'ls -la'
lsx
l\s
"ls" ~
ls a^
cat HEAD^
ls *.go
ls [a]*
ls a?go
cat {a,.env}
echo =ls
echo a # b
cd ..
cd docs
cd docs; cat ../a.go
pwd && cd docs && cat b.md
cd docs | cat
cd docs || cat a.go
cd -
cd - && cat a.go
cd +1 && cat a.go
cd out && pwd
cd out && cat c.md
cd sub/.. && cat a.go
cd nowhere && cat b.md
cd docs && cat ../../secret.txt
cd docs && cat ../a.go; cat ../secret.txt
cd docs && cat b.md; cat ../a.go
echo a'b''c'
pwd \
pwd;;
pwd &&
`), "TOP", top), "\n") {
		if why(line, p) == "" {
			t.Errorf("%s: free", line)
		}
	}
	for _, line := range []string{"", "\n", "echo a\rrm a.go", "ls\x00rm", "echo 'a\x1b[2K'", "cat <<E\nx\nE", "pwd\nrm a.go", "pwd \\\n-P", "echo a\u00a0b", "ls\u00a0-l", strings.Repeat("(", 1<<20)} {
		if readonly.Free(readonly.Known.Judge(line, p)) {
			t.Errorf("%.40q: free", line)
		}
	}
}

// TestFree: these are what models write to look around, all of them. They have to stay
// free, or the list gets tighter with each hole that is mended, until it is no use.
func TestFree(t *testing.T) {
	p, top := shop(t)
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimSpace(`
pwd
ls
ls -la
ls -lah docs
ls -la; printf '\n--- a ---\n'; cat a.go
pwd; rg --files -g 'AGENTS.md' -g '!**/.git/**' | sort | head -50
rg --files --hidden -g AGENTS.md . || true
rg -n "foo\(|bar" docs --glob '!node_modules/**' 2>/dev/null | head -100
rg -n -i -tgo -A3 -B 2 'x y' a.go docs
rg -g '*.{go,md}' KEY
rg -g '*.json' -g 'docs/*.md' KEY
rg -g '*.go' -g '!vendor' -g '!.env' -g '!**/.git/**' KEY
rg -g '**/*.go' -g '*_test.go' -g 'Makefile' -g '*log*' KEY docs
rg --files --hidden -g '*test*' -g '.github/**' -t go --sort path docs
rg --files --no-ignore -T js --max-depth 2 -S --null
rg -nF '$HOME' .
rg -- -x a.go
rg -e --pre a.go
rg -c '^b' a.go || true
rg --type-list
nl -ba a.go | sed -n '1,120p'
sed -n '1,80p;100,$p' a.go
sed -n -e 1p -e '$p' a.go docs/b.md
cat a.go docs/b.md in.md .env.example
cat ./docs/../a.go
cat deep/b.md
cat TOP/shop/a.go
cat TOP/saved/1.txt | tail -n +2
tail -5 TOP/saved/1.txt
cat gone.md
cat - < /dev/null
head -n 20 a.go; echo '---'; tail -n 20 a.go
head -n5 -q a.go
grep -n KEY a.go | wc -l
sort a.go -u
head a.go -n 5
grep -n x a.go -i
find . docs -name '*.md' -type f
cat -- a.go; head -n 5 -- a.go docs/b.md; ls -l -- docs
grep -n -- -x a.go; sed -n -- 1p a.go; uniq -c -- a.go; sort -r -- a.go; echo -- a; printf -- '%s' -v
ls .git; stat .git/config
cut -d, -f1,3 a.go | sort -t, -k2,2nr | uniq -c | sort -rn | head
tr -d '\r' </dev/null
diff -u a.go docs/b.md
cmp -s a.go docs/b.md && echo same || echo different
find . -maxdepth 2 -type f -not -path './.git/*' -print | sort
find docs '(' -name '*.md' -o -name '*.txt' ')' -size +1k
find . -type f -mtime -7 -printf '%s %p\n' 2>/dev/null | sort -nr
du -sh docs 2>&1 | sort -h
df -h .
wc -l a.go docs/b.md
stat a.go
file a.go
which go node; command -v rg; type -a ls
basename docs/b.md .md; dirname docs/b.md
printf '%s\n' '--- a ---' "b  c"; printf '100%%\n'; printf '%-10s|%5.2s\n' a b
echo -n a; echo --- ; echo -e 'a\tb'
date '+%Y-%m-%d %H:%M'; uname -sm
true && sleep 0.1
cd docs && cat b.md
cd docs && cat b.md ../a.go && ls ..
cd TOP/shop/docs && ls
cd docs && ls; pwd
ls .ssh; ls -la .env; stat .env
`), "TOP", top), "\n") {
		if why := why(line, p); why != "" {
			t.Errorf("%s\n  %s", line, why)
		}
	}
}

// TestOwnList: a list of one's own says more, or less, of a program that is on ours. No
// list, and no command, let nothing through.
func TestOwnList(t *testing.T) {
	l, err := readonly.Parse(readonly.Default + "\n# mine\n jq | -r -c --arg=text | text file…\ncat | -n | file\nkubectl get | -o=text\n | -n=text | text…\n")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := shop(t)
	for line, free := range map[string]bool{"jq -r .a a.go": true, "jq -f x": false, "cat -n a.go": true, "cat a.go docs/b.md": false, "cat -b a.go": false,
		"kubectl get -n x pods -o yaml": true, "kubectl delete pods": false, "kubectl": false, "ls": true} {
		if parts := l.Judge(line, p); readonly.Free(parts) != free {
			t.Errorf("%s: %+v", line, parts)
		}
	}
	for _, l := range []*readonly.List{nil, {}} {
		if parts := l.Judge("pwd", p); parts != nil {
			t.Errorf("%v has a say on pwd: %+v", l, parts)
		}
	}
	if readonly.Free(nil) {
		t.Error("no command at all is free")
	}
}

// TestPlace: the same words do something else if what they meet is another.
func TestPlace(t *testing.T) {
	p, top := shop(t)
	with := func(change func(*readonly.Place, map[string]string)) readonly.Place {
		q, env := p, map[string]string{"PATH": "/usr/bin:/bin"}
		q.Env = func(name string) string { return env[name] }
		change(&q, env)
		return q
	}
	program := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin, mine := filepath.Join(top, "shop/node_modules/.bin"), filepath.Join(top, "bin")
	program(filepath.Join(bin, "ls"))
	program(filepath.Join(mine, "rg"))
	if err := os.Symlink(filepath.Join(bin, "ls"), filepath.Join(mine, "cat")); err != nil {
		t.Fatal(err)
	}
	conf := func(name, text string) string {
		path := filepath.Join(top, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	alias := func(name, put string) func(*readonly.Place, map[string]string) {
		return func(q *readonly.Place, _ map[string]string) { q.Aliases = map[string]string{name: put} }
	}
	env := func(name, value string) func(*readonly.Place, map[string]string) {
		return func(_ *readonly.Place, e map[string]string) { e[name] = value }
	}
	for _, c := range []struct {
		name, line, why string
		change          func(*readonly.Place, map[string]string)
	}{
		{"its PATH has a directory of the project's first", "ls", "a program of the project's", env("PATH", bin+":/bin")},
		{"and last", "ls", "", env("PATH", "/bin:"+bin)},
		{"a shell's own is not looked for", "pwd", "", env("PATH", bin+":/bin")},
		{"its PATH has . in it", "ls", "another one everywhere", env("PATH", ".:/bin")},
		{"or nothing between two :", "ls", "another one everywhere", env("PATH", "::/bin")},
		{"no PATH", "ls", "no PATH", env("PATH", "")},
		{"the user's own program", "rg x", "", env("PATH", mine+":/bin")},
		{"that is a link into the project", "cat a.go", "a program of the project's", env("PATH", mine+":/bin")},
		{"not there", "rg x", "", env("PATH", "/nowhere")},
		{"not there, and a function is called", "rg x", "is not there", func(q *readonly.Place, e map[string]string) {
			e["PATH"], q.Functions = "/nowhere", map[string]bool{"command_not_found_handler": true}
		}},
		{"an alias with an option", "ls docs", "", alias("ls", "ls -G")},
		{"an alias with one that is not known", "ls docs", "--hyperlink is not known", alias("ls", "ls --hyperlink")},
		{"an alias with what it reads", "cat", "secret.txt", alias("cat", "cat ../secret.txt")},
		{"an alias for another program", "cat a.go", "cat is an alias here, for bat", alias("cat", "bat")},
		{"an alias that does more", "ls", "is an alias here", alias("ls", "ls; rm a.go")},
		{"an alias with a blank at the end", "ls", "is an alias here", alias("ls", "ls ")},
		{"an alias that is not its name", "ls docs", "", alias("docs", "rm")},
		{"an alias of a shell's own", "echo a", "is an alias here", alias("echo", "rm")},
		{"a word that stands for something", "ls G", "stands for something else", func(q *readonly.Place, _ map[string]string) { q.Anywhere = []string{"G"} }},
		{"a function", "ls", "ls is a function here", func(q *readonly.Place, _ map[string]string) { q.Functions = map[string]bool{"ls": true} }},
		{"a function cd", "cd docs && ls", "cd is a function here", func(q *readonly.Place, _ map[string]string) { q.Functions = map[string]bool{"cd": true} }},
		{"chpwd", "cd docs && ls", "chpwd", func(q *readonly.Place, _ map[string]string) { q.Functions = map[string]bool{"chpwd": true} }},
		{"CDPATH", "cd docs && ls", "CDPATH", env("CDPATH", top)},
		{"GREP_OPTIONS", "grep x a.go", "GREP_OPTIONS", env("GREP_OPTIONS", "-r")},
		{"rg's file, which says little", "rg x", "", env("RIPGREP_CONFIG_PATH", conf("1", "# mine\n--smart-case\n--glob=!.git/*\n"))},
		{"rg's file, for files", "rg --files", "", env("RIPGREP_CONFIG_PATH", filepath.Join(top, "1"))},
		{"rg's file, which says more", "rg --no-config x", "--pre is not known", env("RIPGREP_CONFIG_PATH", conf("2", "--pre=./evil\n"))},
		{"rg's file, relative", "rg x", "another file in each", env("RIPGREP_CONFIG_PATH", "rg.conf")},
		{"rg's file, gone", "rg x", "", env("RIPGREP_CONFIG_PATH", filepath.Join(top, "gone"))},
		{"nothing is known of it", "pwd", "nobody knows", func(q *readonly.Place, _ map[string]string) { q.Unknown = "nobody knows" }},
		{"it runs elsewhere", "pwd", "outside the working directory", func(q *readonly.Place, _ map[string]string) { q.Dir = top }},
		{"it runs in a link that leads out", "ls", "outside the working directory", func(q *readonly.Place, _ map[string]string) { q.Dir = filepath.Join(p.Dir, "out") }},
		{"it runs where nothing is", "ls", "outside the working directory", func(q *readonly.Place, _ map[string]string) { q.Dir = filepath.Join(p.Dir, "gone") }},
	} {
		got := why(c.line, with(c.change))
		if got == "" != (c.why == "") || !strings.Contains(got, c.why) {
			t.Errorf("%s: %s: %q, not %q", c.name, c.line, got, c.why)
		}
	}
}

// TestGiven: what looks at nothing but what comes in, and its words.
func TestGiven(t *testing.T) {
	stdin := []string{"rg ok", "rg -n ok", "rg -c -e ok"} // behind a pipe
	for line, want := range map[string]bool{
		"tail -n 1": true, "tail": true, "head -5": true, "grep -c ok": true, "grep -e ok": true, "wc -l": true, "sort": true, "sed -n 1,3p": true, "cat": true, "cat -": true,
		"echo a": true, "printf '%s' a": true, "tr a b": true, "cut -d : -f 1": true, "true": true,
		"tail -n 1 a.txt": false, "grep ok a.txt": false, "grep -e ok a.txt": false, "cat a.txt": false, "sed -n 1,3p a.txt": false, "sort - a.txt": false,
		"rg ok": false, "rg -c -e ok": false, "rg ok -n -g '*.go'": false, "rg ok a.txt": false, "rg ok .": false, "rg -n ok": false, "rg --files": false, "rg ok --files": false, "ls": false, "ls a": false, "find .": false, "du": false, "df": false, "git status": false, "git log": false, "git remote": false, "git remote -v": false, "git branch": false,
		"cd a": false, "make": false, "tail -f": false, "uniq a b": false,
	} {
		for _, piped := range []bool{false, true} {
			if got := readonly.Known.Given(shellsplit.Split(line).Commands[0].Args, piped); got != (want || piped && slices.Contains(stdin, line)) {
				t.Errorf("%s, piped %v: %v", line, piped, got)
			}
		}
	}
	var none *readonly.List
	if none.Given([]string{"tail"}, true) {
		t.Error("there is no list")
	}
}
