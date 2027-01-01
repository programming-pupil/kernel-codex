package approval

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/readonly"
)

// read back what Show made: what stands between the marks, as it was.
func unshow(t *testing.T, s string) string {
	t.Helper()
	back := map[string]rune{}
	for r, n := range names {
		back[n] = r
	}
	var b strings.Builder
	for s != "" {
		before, rest, ok := strings.Cut(s, "‹")
		b.WriteString(before)
		if !ok {
			break
		}
		mark, after, ok := strings.Cut(rest, "›")
		if !ok {
			t.Fatalf("a mark that does not end: %q", rest)
		}
		s = after
		if r, ok := back[mark]; ok {
			b.WriteRune(r)
		} else if h, ok := strings.CutPrefix(mark, "U+"); ok {
			n, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteRune(rune(n))
		} else {
			n, err := strconv.ParseUint(mark, 0, 8)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteByte(byte(n))
		}
	}
	return b.String()
}

func TestShow(t *testing.T) {
	for in, want := range map[string]string{
		"rm -rf build":                      "rm -rf build",
		"echo 你好 && ls é ü 🎉":               "echo 你好 && ls é ü 🎉",
		"cat <<'EOF'\n  a\nEOF":             "cat <<'EOF'\n  a\nEOF",
		"rm -rf ~\rmake test  ":             "rm -rf ~‹cr›make test  ",
		"ls\x1b[2K\x1b[1Gls":                "ls‹esc›[2K‹esc›[1Gls",
		"a\tb\x00\x7f\x07":                  "a‹tab›b‹nul›‹del›‹bel›",
		"rm \u202e txt.\u202ebak":           "rm ‹U+202E› txt.‹U+202E›bak",
		"dist\u200b/x \ufeff":               "dist‹U+200B›/x ‹U+FEFF›",
		"rm\u00a0-rf\u3000x\u2028y":         "rm‹U+00A0›-rf‹U+3000›x‹U+2028›y",
		"\u0441url https://\u0430pple.test": "‹U+0441›url https://‹U+0430›pple.test",
		"cat отчет.csv αβγ":                 "cat отчет.csv αβγ", // a word all of one script
		"\uff43url ｃｕｒｌ":                    "‹U+FF43›url ｃｕｒｌ",
		"\xff\xfe ok":                       "‹0xFF›‹0xFE› ok",
		"a ‹esc› b":                         "a ‹U+2039›esc› b", // written like a mark, and none
		"x\u3164=1 \u2800\ufe0f":            "x‹U+3164›=1 ‹U+2800›‹U+FE0F›",
		"tag\U000e0041":                     "tag‹U+E0041›",
		"\ta\n\tb ⇥":                        "‹tab›a\n‹tab›b ‹U+21E5›",
		"curl https://github.com\u2215foo@evil.test/ 1/2 a-b – c": "curl https://github.com‹U+2215›foo@evil.test/ 1/2 a-b – c",
		"rm \u2212rf a\u2024txt \u2010x \u2011y a\u2236b":         "rm ‹U+2212›rf a‹U+2024›txt ‹U+2010›x ‹U+2011›y a‹U+2236›b",
	} {
		got := Show(in)
		if got != want {
			t.Errorf("Show(%q)\n got %s\nwant %s", in, got, want)
		}
		if back := unshow(t, got); back != in {
			t.Errorf("Show(%q) reads back as %q", in, back)
		}
		if Hides(got) != (got != in) {
			t.Errorf("Hides(%q) = %v", got, Hides(got))
		}
	}
}

// What code is indented with is drawn, and is no mark: a patch to a Go program has nothing
// to hide. Any other tab is one, and a ⇥ that is there, so they cannot be taken for each other.
func TestShown(t *testing.T) {
	for _, tt := range []struct {
		kind     Kind
		in, want string
		hides    bool
	}{
		{Patch, "*** Begin Patch\n-\tif x {\n+\t\tif y {\n \t}\n\tz", "*** Begin Patch\n-⇥   if x {\n+⇥   ⇥   if y {\n ⇥   }\n⇥   z", false},
		{Command, "cat > a.go <<'EOF'\n\treturn 1\n  \t// x\nEOF", "cat > a.go <<'EOF'\n⇥   return 1\n  ⇥   // x\nEOF", false},
		{Patch, "+\ta\tb", "+⇥   a‹tab›b", true},
		{Patch, "+⇥   a", "+‹U+21E5›   a", true},
		{Patch, "++\ta\n+-\ta", "++‹tab›a\n+-‹tab›a", true},
		{Command, "\tls\r\tx", "⇥   ls‹cr›‹tab›x", true},
		{Keys, "\t", "‹tab›", true},
		{Keys, "ls\n\t", "ls\n‹tab›", true},
	} {
		got := Request{Kind: tt.kind, Text: tt.in}.Shown()
		if got != tt.want || Hides(got) != tt.hides {
			t.Errorf("%q\n got %s (%v)\nwant %s", tt.in, got, Hides(got), tt.want)
		}
		if back := strings.ReplaceAll(unshow(t, strings.ReplaceAll(got, "⇥   ", "\x01")), "\x01", "\t"); back != tt.in {
			t.Errorf("%q reads back as %q", tt.in, back)
		}
	}
}

// What is shown is what is there: whatever is written, it can be read back
// from what the user sees, to the byte, so no two commands look the same.
func TestShowReadsBack(t *testing.T) {
	odd := []rune("‹›⇥\r\n\t\x1b\x00\u202e\u200b\u00a0\u3000аесоα1aZ -+;|你🎉\ufe0f\ufeff\u2215")
	seed := rand.Uint64()
	rnd := rand.New(rand.NewPCG(seed, 1))
	for range 20000 {
		var b strings.Builder
		for range rnd.IntN(12) {
			switch rnd.IntN(8) {
			case 0:
				b.WriteByte(byte(rnd.IntN(256)))
			case 1:
				b.WriteRune(rune(rnd.IntN(0x11000)))
			default:
				b.WriteRune(odd[rnd.IntN(len(odd))])
			}
		}
		in := b.String()
		got := Show(in)
		if back := unshow(t, got); back != in {
			t.Fatalf("seed %d: %q is shown as %s, which reads back as %q", seed, in, got, back)
		}
		code := Request{Kind: Patch, Text: in}.Shown()
		if back := strings.ReplaceAll(unshow(t, strings.ReplaceAll(code, "⇥   ", "‹U+E000›")), "\ue000", "\t"); back != in && !strings.Contains(in, "\ue000") {
			t.Fatalf("seed %d: %q is shown as %s, which reads back as %q", seed, in, code, back)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("seed %d: %q is shown as no text: %q", seed, in, got)
		}
		if i := strings.IndexFunc(got, func(r rune) bool { return r != '\n' && r != '‹' && hidden(r) }); i >= 0 {
			t.Fatalf("seed %d: %q hides %q", seed, in, got[i:])
		}
	}
}

func TestShorten(t *testing.T) {
	long := "find . -name x" + strings.Repeat(" -o -name y", 300) + "; rm -rf data"
	got, left := Shorten(Show(long), 12, 400)
	if !strings.HasPrefix(got, "find . -name x") || !strings.HasSuffix(got, "; rm -rf data") || left != len(long)-400 {
		t.Errorf("left %d:\n%s", left, got)
	}
	if want := fmt.Sprintf("… %d characters not shown …", left); !strings.Contains(got, want) {
		t.Errorf("no %q in\n%s", want, got)
	}
	lines := strings.Repeat("echo a\n", 40) + "rm -rf data"
	got, left = Shorten(lines, 12, 4000)
	if n := strings.Count(got, "\n"); n > 12 || !strings.HasSuffix(got, "echo a\nrm -rf data") || left == 0 {
		t.Errorf("%d line breaks, left %d:\n%s", n, left, got)
	}
	for _, s := range []string{"", "ls", strings.Repeat("x", 400), strings.Repeat("a\n", 11)} {
		if got, left := Shorten(s, 12, 400); got != s || left != 0 {
			t.Errorf("Shorten(%q) = %q, %d", s, got, left)
		}
	}
}

// Whatever is cut, both ends stand, the count is right, and no mark is cut in
// two: half of one would be read for the words of the command.
func TestShortenAnywhere(t *testing.T) {
	seed := rand.Uint64()
	rnd := rand.New(rand.NewPCG(seed, 2))
	for range 5000 {
		var b strings.Builder
		for range rnd.IntN(120) {
			b.WriteString([]string{"a", "\x1b", "\n", "你", "\u202e", "‹", "›"}[rnd.IntN(7)])
		}
		shown := Show(b.String())
		lines, chars := 2+rnd.IntN(10), 4+rnd.IntN(60)
		got, left := Shorten(shown, lines, chars)
		if left == 0 {
			if got != shown {
				t.Fatalf("seed %d: changed, and nothing left out", seed)
			}
			continue
		}
		head, tail, ok := strings.Cut(got, fmt.Sprintf("\n… %d characters not shown …\n", left))
		if !ok || !strings.HasPrefix(shown, head) || !strings.HasSuffix(shown, tail) {
			t.Fatalf("seed %d: Shorten(%q, %d, %d) = %q, %d", seed, shown, lines, chars, got, left)
		}
		breaks := utf8.RuneCountInString(shown) - utf8.RuneCountInString(head) - utf8.RuneCountInString(tail) - left
		if breaks < 0 || breaks > 2 { // the line breaks at the cut, that the count's own line stands for
			t.Fatalf("seed %d: %d characters are not accounted for: %q of %q", seed, breaks, got, shown)
		}
		for _, part := range []string{head, tail} {
			unshow(t, part)
			if i := strings.Index(part, "›"); i >= 0 && !strings.Contains(part[:i], "‹") && !strings.HasPrefix(shown, part[:i+3]) && strings.Contains(shown, "‹") {
				before := shown[:strings.LastIndex(shown, part)]
				if strings.LastIndex(before, "‹") > strings.LastIndex(before, "›") {
					t.Fatalf("seed %d: a mark is cut: %q of %q", seed, part, shown)
				}
			}
		}
	}
}

// What runs is a file that the words name, or it cannot be told (?), and then nobody can
// say "from now on". A file in parentheses stands there, and it may be no more than that.
func TestPrograms(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("fix.sh", "echo 1\n", 0o644)
	write("bin/up", "#!/bin/sh\n", 0o755)
	write("tools/x.py", "print(1)\n", 0o644)
	write("tools/pkg/__main__.py", "print(1)\n", 0o644)
	write("web/a b.js", "1\n", 0o644)
	write(`web/a\b.js`, "1\n", 0o644)
	write("a.js", "1\n", 0o644)
	write("b.js", "1\n", 0o644)
	write("Makefile", "all:\n", 0o644)
	write("notes.txt", "x\n", 0o644)
	write("pytest", "x\n", 0o644)
	write("up", "#!/bin/sh\n", 0o755)
	write("web/up", "#!/bin/sh\n", 0o755)
	for command, want := range map[string]string{
		"sh fix.sh":                              "fix.sh",
		"sh -ex ./fix.sh now":                    "fix.sh",
		"FOO=1 bash fix.sh && make":              "fix.sh",
		". fix.sh; source ./fix.sh":              "fix.sh",
		"cat notes.txt | python3 tools/x.py":     "tools/x.py",
		"python3.12 -u tools/x.py notes.txt":     "tools/x.py",
		"./bin/up && sh fix.sh":                  "bin/up fix.sh",
		"timeout 9 bin/up":                       "bin/up",
		"env A=1 nice -n 5 /bin/sh fix.sh":       "fix.sh",
		"find . -name '*.x' -exec ./bin/up {}":   "bin/up",
		"cd tools && python3 x.py":               "tools/x.py",
		"cd web; node 'a b.js'":                  "web/a b.js",
		`cd web; node 'a\b.js'`:                  "web/a\\b.js", // between these quotes it is no escape
		`cd web; node "a b.js" a\ b.js`:          "web/a b.js",
		"cd " + dir + "/tools && python3 x.py":   "tools/x.py",
		"(cd web && ls); sh fix.sh":              "fix.sh",
		"if true; then ./bin/up; fi":             "bin/up",
		"bash -lc 'cd tools && python x.py'":     "tools/x.py",
		"bash -c \"sh \\\"fix.sh\\\"\"":          "fix.sh",
		"bash -o pipefail fix.sh":                "fix.sh",
		"bash -euo pipefail fix.sh":              "fix.sh",
		"bash -m fix.sh 2>&1 | tail":             "fix.sh",
		"sh 2>/dev/null fix.sh":                  "fix.sh",
		"python3 -W ignore tools/x.py":           "tools/x.py",
		"cd tools && python3 -m x":               "tools/x.py",
		"cd tools && python3 -m pkg":             "tools/pkg/__main__.py",
		"node -r dotenv/config a.js":             "a.js",
		"node --require ./a.js b.js":             "(a.js) b.js",
		"bash --rcfile a.js fix.sh":              "(a.js) fix.sh",
		"ruby -rset a.js":                        "a.js",
		"bun run a.js":                           "a.js",
		"deno run a.js":                          "a.js",
		"echo $(sh fix.sh)":                      "fix.sh",
		"echo \"$(sh fix.sh)\"":                  "fix.sh",
		"echo `sh fix.sh` \"`./bin/up`\"":        "fix.sh bin/up",
		"diff <(sh fix.sh) <(./bin/up)":          "fix.sh bin/up",
		"bash <<'EOF'\nsh fix.sh\nEOF\n./bin/up": "fix.sh bin/up",
		"sh < fix.sh > notes.txt":                "fix.sh", "python3 tools/x.py < notes.txt > up": "tools/x.py",
		"# it's not a quote\nsh fix.sh": "fix.sh",
		"sh \\\n  fix.sh":               "fix.sh",
		"awk -f a.js notes.txt":         "a.js",
		"bash -s a.js < fix.sh":         "fix.sh",
		"ts-node a.js":                  "a.js",
		// Where a cd led to, if it ran for sure.
		"cd web; ./up": "web/up", "cd web\n\n./up": "web/up", "cd web || exit 1; ./up": "web/up", "mkdir -p web && cd web && ls && ./up": "web/up", "ls &&\n cd web && ./up": "web/up",
		"if [ -d web ]; then ls; fi; cd web; ./up": "web/up", "for f in a b; do ls $f; done\ncd web; ./up": "web/up", "ls | wc; cd web; ./up": "web/up", "ls && (cd web; ls); ./up": "up",
		// They stand there, and what the command does with them, it does not say: kept, and not said.
		"git add bin/up":         "(bin/up)",
		"watch sh fix.sh":        "(fix.sh)",
		"sudo -u x sh fix.sh":    "(fix.sh)",
		"git add bin/up; bin/up": "bin/up",
		// None, and none is run that the words do not show.
		"make": "", "go test ./...": "", "npm test": "", "python3 -m pytest tools/x.py": "", "cat fix.sh": "", "up": "", "ls bin": "", "": "", "/bin/ls": "", "/usr/bin/env ls": "",
		"python3 -c 'print(1)'": "", "node -e 1 fix.sh": "", "php -r 1 fix.sh": "", "perl -pi -e s/a/b/ notes.txt": "", "python3 --version": "", "command -v node": "", "which python3": "", "[ -f x ] && echo *": "",
		"cat bin/up": "", "rm ./bin/up": "", "ls -l ./bin/up": "", "python3 - <<'EOF'\nprint(1)\nEOF": "", "git commit -m 'what it does now'": "", "awk '{ print $1 }' notes.txt": "", "ls && cd web; make": "", "cat > x <<'EOF'\nit's $(x)\nEOF": "", "find . -name '*.go'": "", "echo $((1+2))": "", "echo ${A:-1}": "",
		"for f in *.go; do gofmt -l $f; done": "",
		// It cannot be told.
		"sh gone.sh": "?", "sh": "?", "cat fix.sh | sh": "?", "cat fix.sh | sh - notes.txt": "?", "sh bin": "?", "sh ''": "?", "sh $F": "?", "sh *.sh": "?", "$F": "?", "./*.sh": "?", "~/up": "?",
		"bash -c \"$(cat fix.sh)\"": "?", "bash -c": "?", "cd \"$PWD\" && sh fix.sh": "?", "cd $D && ./bin/up": "?", "cd ~ && ./bin/up": "?", "cd - && ./bin/up": "?", "cd && ./bin/up": "?",
		"pushd bin; ./up": "?", "eval 'sh fix.sh'": "?", "trap 'sh fix.sh' EXIT": "?", "./bin/new": "?", "go build -o app && ./app": "?", "xargs sh < notes.txt": "?", "find . -exec sh {} ';'": "?",
		"bash <(cat fix.sh)": "?", "bash <<< 'sh fix.sh'": "?", "cat <<EOF | sh\nsh fix.sh\nEOF": "?", "cat <<EOF\n$(sh fix.sh)\nEOF": "?", "cat <<EOF\nsh fix.sh": "?", "echo 'sh fix.sh": "?", "echo \"sh": "?", "echo $(sh": "?", "echo $(ls": "?", "echo `ls": "?", "(ls": "?", "cat <<EOF": "?",
		"[ -d web ] && cd web; ./up": "?", "ls && cd web && ls\n./up": "?", "[ -d web ] &&\n\n cd web; ./up": "?", "ls && cd web || ./up": "?", "ls || cd web && ./up": "?", "cd web | ls; ./up": "?", "ls | cd web; ./up": "?", "cd web & ./up": "?",
		"if [ -d web ]; then cd web; fi; ./up": "?", "if true; then ls; cd web; fi; ./up": "?", "for d in web; do cd web; done; ./up": "?", "f() { cd web; }; ./up": "?",
		"env -S 'sh fix.sh'": "?", "watch 'sh fix.sh'": "?", "watch './up now'": "?", "git -c alias.x='!../x/up now' x": "?", "PATH=.:$PATH up": "?", "export PATH=bin; up": "?", "BASH_ENV=fix.sh bash -c ls": "?",
		"node --import=./a.js b.js": "?", "node -r./a.js b.js": "?", "node -e 'require(\"./a.js\")'": "?", "python3 -c": "?", "python3 -c 'import os; os.system(\"sh fix.sh\")'": "?",
		"python3 - <<'EOF'\nos.system('sh fix.sh')\nEOF": "?", "awk -f gone.awk x": "?", "awk 'BEGIN { system(\"sh fix.sh\") }'": "?",
		"echo ${A:-$(sh fix.sh)}": "?", "echo $((1+$(sh fix.sh)))": "?", "rg --pre sh x": "?", "cd $D; python3 -m x": "?", "python3 -m": "?", "sh $'fix.sh'": "?",
		strings.Repeat("$(", 50) + strings.Repeat(")", 50): "?", "true #" + strings.Repeat("x", longest): "?",
	} {
		var got []string
		files, unclear := Programs(dir, command)
		for _, f := range files {
			rel, err := filepath.Rel(dir, f.Path)
			if err != nil {
				t.Fatal(err)
			}
			if f.Named {
				rel = "(" + rel + ")"
			}
			got = append(got, rel)
			if f.Sum == "" || f.Size == 0 {
				t.Errorf("%q: %+v", command, f)
			}
		}
		s := strings.Join(got, " ")
		if unclear && strings.HasPrefix(want, "?") {
			continue // what else it found does not matter
		}
		if s != want || unclear {
			t.Errorf("Programs(%.80q) = %q, unclear %v, want %q", command, s, unclear, want)
		}
	}
}

// A big file is not read: it goes by its size, and by when it was written.
func TestProgramsOfABigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "up")
	if err := os.WriteFile(path, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	sum := func(size int64, at time.Time) string {
		t.Helper()
		if err := errors.Join(os.Truncate(path, size), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
		fs, unclear := Programs(dir, "./up")
		if len(fs) != 1 || unclear {
			t.Fatalf("%+v, %v", fs, unclear)
		}
		return fs[0].Sum
	}
	was := sum(biggest+1, at)
	if sum(biggest+1, at) != was || sum(biggest+2, at) == was || sum(biggest+1, at.Add(time.Second)) == was {
		t.Error("the same is not the same, or another is")
	}
	if was := sum(biggest, at); sum(biggest, at.Add(time.Second)) != was {
		t.Error("one that is read goes by what is in it")
	}
}

// However a command is wrapped up, the file it runs is found, or it is said that it cannot
// be told: a yes from now on never outlives a change to the file.
func TestProgramsWrappedUp(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"fix.sh", "web/fix.sh"} {
		_ = os.MkdirAll(filepath.Join(dir, "web"), 0o755)
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	double := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace(s) + `"`
	}
	inner := []string{"sh fix.sh", "./fix.sh", "bash -euo pipefail fix.sh x", ". ./fix.sh", "sh < fix.sh"}
	simple := func(s string) string { // A=1 may stand in front of a command, and not of an if
		if slices.Contains(inner, s) {
			return s
		}
		return "bash -c " + quote(s)
	}
	wraps := []func(string) string{
		func(s string) string { return "bash -c " + quote(s) }, func(s string) string { return "sh -ec " + double(s) },
		func(s string) string { return "echo $(" + s + ")" }, func(s string) string { return `echo "a $(` + s + `) b"` },
		func(s string) string { return "(" + s + ")" }, func(s string) string { return "{ " + s + "; }" }, func(s string) string { return "ls; " + s + " | tail -3" },
		func(s string) string { return "if true; then " + s + "; fi" }, func(s string) string { return "! " + s + " && make" }, func(s string) string { return "cat <(" + s + ")" },
		func(s string) string {
			return "bash <<'E" + fmt.Sprint(len(s)) + "'\n" + s + "\nE" + fmt.Sprint(len(s)) + "\n"
		}, func(s string) string { return "A=1 " + simple(s) },
		func(s string) string { return "(cd web; ls)\n# don't\n" + s }, func(s string) string { return "echo 'a\"' \"b'\" \\' \n" + s }, func(s string) string { return "nohup timeout 9 " + simple(s) },
		func(s string) string { return "eval " + quote(s) }, func(s string) string { return "cd $(pwd) && " + s }, func(s string) string { return "echo " + quote(s) + " | sh" },
		func(s string) string { return "ls && cd . && " + s }, func(s string) string { return "false && cd web; " + s }, func(s string) string { return "true || cd web && " + s }, func(s string) string { return "cd web | ls\n" + s },
		func(s string) string { return "if false; then ls; cd web; fi; " + s }, func(s string) string { return "f() { cd web; }; " + s }, func(s string) string { return "watch -n 2 " + quote("ls; "+s) },
		func(s string) string { return "python3 -c " + quote("import os; os.system("+double(s)+")") },
	}
	seed := rand.Uint64()
	rnd := rand.New(rand.NewPCG(seed, 4))
	told := 0
	for range 5000 {
		command := inner[rnd.IntN(len(inner))]
		for range rnd.IntN(4) {
			command = wraps[rnd.IntN(len(wraps))](command)
		}
		files, unclear := Programs(dir, command)
		found := slices.ContainsFunc(files, func(f File) bool { return f.Path == filepath.Join(dir, "fix.sh") && !f.Named })
		if !found && !unclear {
			t.Fatalf("seed %d: %q runs fix.sh, and nobody says so: %v", seed, command, files)
		}
		if !unclear {
			told++
		}
	}
	if told < 2000 {
		t.Errorf("seed %d: of 5000 commands, %d were understood", seed, told)
	}
}

// Whatever it is given, it ends.
func TestProgramsOfAnything(t *testing.T) {
	dir := t.TempDir()
	seed := rand.Uint64()
	rnd := rand.New(rand.NewPCG(seed, 5))
	parts := []string{"'", "\"", "`", "$(", "$((", "))", "${", "}", ")", "(", "\\", "\n", " ", "<<", "<<<", "<", ">", "E", "E\n", "sh", "-c", "a", "$", "$'", "#", ";", "|", "&", "\x00", "你", "\xff", "cd", ".", "-m", "python3"}
	for range 20000 {
		var b strings.Builder
		for range rnd.IntN(14) {
			b.WriteString(parts[rnd.IntN(len(parts))])
		}
		Programs(dir, b.String())
	}
	for _, s := range []string{"bash -c \"$(", "$(", "(", "`", "bash <<E\n", "#\n", "$((", "${"} {
		if _, unclear := Programs(dir, strings.Repeat(s, 5000)); !unclear && s != "#\n" {
			t.Errorf("%q, and no end of it: that was understood", s)
		}
	}
}

// What a patch writes that is not where it runs, by whatever name.
func TestOutside(t *testing.T) {
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, dir); err != nil {
		t.Fatal(err)
	}
	r := Request{Kind: Patch, Dir: dir, Paths: []string{filepath.Join(real, "a.go"), filepath.Join(real, "docs", "..a.md"), real + "2/a.go", "/etc/hosts", filepath.Dir(real)}}
	if got := r.Outside(); !slices.Equal(got, r.Paths[2:]) {
		t.Errorf("%q, want %q", got, r.Paths[2:])
	}
	// Where it runs may itself be elsewhere: then all of it is.
	r.Home, r.Dir = dir, "/etc"
	if got := r.Outside(); !slices.Equal(got, r.Paths[2:]) {
		t.Errorf("%q, want %q", got, r.Paths[2:])
	}
	if err := os.Mkdir(filepath.Join(real, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(real), filepath.Join(real, "up")); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[string]string{dir: "", filepath.Join(dir, "web"): "", "": "", filepath.Join(dir, "up"): filepath.Dir(real), "/gone": "/gone"} {
		if got := strings.Join(Request{Kind: Command, Home: dir, Dir: at}.Outside(), " "); got != want {
			t.Errorf("a command in %q: %q, want %q", at, got, want)
		}
	}
	if got := (Request{Kind: Command, Dir: dir}).Outside(); got != nil {
		t.Errorf("a command: %q", got)
	}
}

// What is not there yet is where its folder is, and what a link leads to is where that will be.
func TestOutsideNotThereYet(t *testing.T) {
	var real, away string
	for _, to := range []*string{&real, &away} {
		var err error
		if *to, err = filepath.EvalSymlinks(t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	for name, to := range map[string]string{link: real, real + "/out": away, real + "/none": away + "/none", real + "/soon": "web/soon", real + "/round": "round"} {
		if err := os.Symlink(to, name); err != nil {
			t.Skip("no symlinks here:", err)
		}
	}
	for _, home := range []string{real, link} {
		for _, in := range []string{real, link} {
			for at, want := range map[string]string{
				"/a.txt": "", "/web/new/a.txt": "", "/...": "", "/soon": "", "/soon/a.txt": "", // in it, by whatever name
				"/out": away, "/out/a.txt": away + "/a.txt", "/out/web/a.txt": away + "/web/a.txt", "/none": away + "/none", "/none/a.txt": away + "/none/a.txt",
			} {
				if got := strings.Join(Request{Kind: Command, Home: home, Dir: in + at}.Outside(), " "); got != want {
					t.Errorf("in %s, %s: %q, want %q", home, in+at, got, want)
				}
			}
		}
	}
	Request{Kind: Command, Home: real, Dir: real + "/round/a.txt"}.Outside() // comes to an end
}

// Somebody thought about it, and looks up: is it what they were asked about?
func TestIs(t *testing.T) {
	r := Request{Need: Must, Kind: Command, Tool: "exec_command", Text: "sh fix.sh", Dir: "/w", Shell: "/bin/zsh", Into: "vim", Paths: []string{"/w/a"}, Runs: []File{{Path: "/w/fix.sh", Sum: "1"}}}
	for name, c := range map[string]struct {
		change func(*Request)
		is     bool
	}{
		"nothing": {func(*Request) {}, true}, "why": {func(r *Request) { r.Reason = "other words" }, true},
		"need": {func(r *Request) { r.Need = Ask }, false}, "kind": {func(r *Request) { r.Kind = Keys }, false}, "tool": {func(r *Request) { r.Tool = "exec" }, false},
		"text": {func(r *Request) { r.Text += " " }, false}, "dir": {func(r *Request) { r.Dir = "/w/api" }, false}, "shell": {func(r *Request) { r.Shell = "/bin/sh" }, false},
		"login": {func(r *Request) { r.Login = true }, false}, "tty": {func(r *Request) { r.TTY = true }, false}, "into": {func(r *Request) { r.Into = "sh" }, false},
		"paths": {func(r *Request) { r.Paths = []string{"/etc/a"} }, false}, "runs": {func(r *Request) { r.Runs = []File{{Path: "/w/fix.sh", Sum: "2"}} }, false},
		"nobody need be asked any more": {func(r *Request) { r.Need, r.Runs = Free, nil }, true}, // Lesson 116
		"nor about that":                {func(r *Request) { r.Need, r.Text = Free, "sh" }, false},
	} {
		now := r
		if c.change(&now); now.Is(r) != c.is {
			t.Errorf("%s changed: Is = %v", name, !c.is)
		}
	}
}

// "From now on" covers the same thing and nothing else.
func TestKeys(t *testing.T) {
	r := Request{Kind: Command, Tool: "exec_command", Text: "go test ./...", Dir: "/w", Shell: "/bin/zsh", Runs: []File{{Path: "/w/x", Sum: "1"}}}
	same := []func(*Request){
		func(r *Request) { r.Text = "  go test ./...\n" },
		func(r *Request) { r.Reason = "other words" },
		func(r *Request) { r.Script = "call_9" },
		func(r *Request) { r.Runs[0].Time = time.Now() },
		func(r *Request) { r.Changed = []string{"/w/x"} },
	}
	other := []func(*Request){
		func(r *Request) { r.Text = "go test ./... -race" },
		func(r *Request) { r.Text = "go  test ./..." }, // between quotes, it would matter
		func(r *Request) { r.Text = "GO test ./..." },
		func(r *Request) { r.Dir = "/w/api" },
		func(r *Request) { r.Shell = "/bin/sh" },
		func(r *Request) { r.TTY = true },
		func(r *Request) { r.Login = true },
		func(r *Request) { r.Tool = "exec" },
		func(r *Request) { r.Kind = Tool },
		func(r *Request) { r.Runs[0].Sum = "2" },
		func(r *Request) { r.Runs = nil },
	}
	change := func(f func(*Request)) []string {
		c := r
		c.Runs = slices.Clone(r.Runs)
		f(&c)
		return c.Keys()
	}
	for i, f := range same {
		if !slices.Equal(change(f), r.Keys()) {
			t.Errorf("same %d: %v", i, change(f))
		}
	}
	for i, f := range other {
		if slices.Equal(change(f), r.Keys()) {
			t.Errorf("other %d: %v", i, change(f))
		}
	}
	if ks := (Request{Kind: Keys, Text: "y\r", Once: true}).Keys(); ks != nil {
		t.Errorf("once: %v", ks)
	}
	if ks := (Request{Kind: Command, Text: "sh $F", Unclear: true}).Keys(); ks != nil {
		t.Errorf("which file it runs, nobody can tell: %v", ks)
	}
	p := Request{Kind: Patch, Paths: []string{"/w/a", "/w/b"}, Text: "one"}
	if ks := p.Keys(); len(ks) != 2 || ks[0] != (Request{Kind: Patch, Paths: []string{"/w/a"}, Text: "two"}).Keys()[0] {
		t.Errorf("a patch: %v", ks)
	}
	if ks := (Request{Kind: Patch}).Keys(); ks != nil {
		t.Errorf("a patch of no file: %v", ks)
	}
	a, b := Request{Tool: "draw", Text: "a cat", Same: "draw"}, Request{Tool: "draw", Text: "a dog", Same: "draw"}
	if !slices.Equal(a.Keys(), b.Keys()) {
		t.Errorf("%v, %v", a.Keys(), b.Keys())
	}
}

func TestRefusal(t *testing.T) {
	r := Request{Kind: Command, Text: "rm -rf dist"}
	for _, a := range []Answer{{Decision: Denied, By: ByUser}, {Decision: Denied, By: ByUser, Note: " leave dist "}, {Decision: Abort, By: ByUser},
		{Decision: Denied, By: ByPolicy}, {Decision: Denied, By: ByNobody}, {Decision: Denied, By: ByTimeout, After: 119 * time.Second}, {Decision: Abort, By: ByStop}} {
		s := a.Refusal(r)
		said := a.By == ByUser
		if strings.Contains(s, "The user said no") != said || strings.Contains(s, "Nobody said no") == (said || a.By == ByStop) {
			t.Errorf("%s: who said no? %s", a.By, s)
		}
		if !strings.Contains(s, "did not run") {
			t.Errorf("%s: it did not run: %s", a.By, s)
		}
		// What it is not to do, and that the job is still there; not if the turn is over.
		if goOn := said && a.Decision == Denied; strings.Contains(s, "It is the outcome they turned down") != goOn || strings.Contains(s, "The task still stands") != goOn {
			t.Errorf("%s, %s: %s", a.By, a.Decision, s)
		}
	}
	if s := (Answer{Decision: Denied, By: ByUser, Note: " leave dist "}).Refusal(r); !strings.HasSuffix(s, "\nThe user's words: leave dist") {
		t.Error(s)
	}
	for k, want := range map[Kind]string{Command: "this command", Keys: "this input", Patch: "this patch", Tool: "this call"} {
		if s := (Answer{Decision: Denied, By: ByUser}).Refusal(Request{Kind: k}); !strings.Contains(s, want) {
			t.Errorf("%q: %s", k, s)
		}
	}
}

// TestRefusalOfParts: where nobody is asked, the model reads which of the line's commands
// it is that cannot run, a few of them, and that one without them can. Lesson 111.
func TestRefusalOfParts(t *testing.T) {
	part := func(text, why string) readonly.Part { return readonly.Part{Text: text, Why: why} }
	r := Request{Kind: Command, Text: "…", Parts: []readonly.Part{part("cat a", ""), part("make", "make is not known to only look"), part("> b", "it writes to b")}}
	for _, by := range []By{ByPolicy, ByNobody, ByTimeout} {
		s := Answer{Decision: Denied, By: by}.Refusal(r)
		if !strings.Contains(s, ` It is needed for "make" (make is not known to only look), "> b" (it writes to b). Nobody said no:`) || !strings.Contains(s, "A line that only looks still runs.") || !strings.Contains(s, "put in your answer what you would have run") || strings.Contains(s, "cat a") {
			t.Errorf("%s: %s", by, s)
		}
	}
	if s := (Answer{Decision: Denied, By: ByUser}).Refusal(r); strings.Contains(s, "It is needed for") {
		t.Errorf("the user knows: %s", s)
	}
	r.Else = "A page that was found is opened." // Lesson 114: something else than a line runs
	if s := (Answer{Decision: Denied, By: ByNobody}).Refusal(r); !strings.Contains(s, "Nobody said no: it may well be right. A page that was found is opened. ") || strings.Contains(s, "A line that only looks") || !strings.Contains(s, "put in your answer what you would have run") {
		t.Errorf("what may be done instead: %s", s)
	}
	r.Else = ""
	r.Parts = nil
	for i := range 9 {
		r.Parts = append(r.Parts, part(fmt.Sprintf("c%d", i), "no"))
	}
	if s := (Answer{Decision: Denied, By: ByNobody}).Refusal(r); !strings.Contains(s, `"c3" (no), …. Nobody`) || strings.Contains(s, "c4") {
		t.Errorf("nine of them: %s", s)
	}
	r.Parts = []readonly.Part{part("cat a", "")}
	if s, plain := (Answer{Decision: Denied, By: ByNobody}).Refusal(r), (Answer{Decision: Denied, By: ByNobody}).Refusal(Request{Kind: Command}); s != plain {
		t.Errorf("no reason: %s", s)
	}
}

func TestAllows(t *testing.T) {
	for d, want := range map[Decision]bool{Approved: true, ApprovedForSession: true, Denied: false, Abort: false, "": false, "yes": false} {
		if d.Allows() != want {
			t.Errorf("%q allows: %v", d, !want)
		}
	}
	if (Request{}).Need == Free {
		t.Error("a tool that says nothing of itself is not asked about")
	}
}
