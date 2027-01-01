package shellsplit_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/shellsplit"
)

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		line string
		want string // the commands, [ ] around what each gets, and what stands between
		rest string // where it stops
		why  string // part of why
	}{
		{line: "pwd", want: "[pwd]"},
		{line: " \n\tpwd ; \n", want: "[pwd]"},
		{line: "cat -n a.go | head -5 && echo ok || echo no; pwd\nls", want: "[cat -n a.go] | [head -5] && [echo ok] || [echo no] ; [pwd] ; [ls]"},
		{line: "a &&\n  b |\n c", want: "[a] && [b] | [c]"},
		{line: `printf '\n--- %s ---\n' "a b"'c'd ''`, want: `[printf \n--- %s ---\n a bcd ]`},
		{line: `rg "foo\(bar" 'x$y' 2>/dev/null src`, want: `[rg foo\(bar x$y src]`},
		{line: "ls > /dev/null 2>&1; x >&2 </dev/null", want: "[ls] ; [x]"},
		{line: "cat 中文/说明.md", want: "[cat 中文/说明.md]"},

		{line: "", why: "no command"},
		{line: " \n ", why: "no command"},
		{line: "ls &&", want: "[ls]", why: "missing"},
		{line: "ls ;; pwd", want: "[ls]", rest: "; pwd", why: "missing"},
		{line: "| ls", rest: "| ls", why: "missing"},
		{line: "ls & rm x", rest: "ls & rm x", why: "background"},
		{line: "ls |& cat", want: "[ls]", rest: "& cat", why: "background"},
		{line: "pwd; cat $HOME/x; ls", want: "[pwd]", rest: "cat $HOME/x; ls", why: "$"},
		{line: "pwd; echo `id`", want: "[pwd]", rest: "echo `id`", why: "`"},
		{line: `echo "$(id)"`, rest: `echo "$(id)"`, why: "$"},
		{line: `echo "a\"b"`, rest: `echo "a\"b"`, why: `\`},
		{line: `echo "a`, rest: `echo "a`, why: "never closed"},
		{line: `echo 'a`, rest: `echo 'a`, why: "never closed"},
		{line: `echo 'a''b'`, rest: `echo 'a''b'`, why: "different shells"},
		{line: "ls *.go", rest: "ls *.go", why: "* stands for files"},
		{line: "ls a?", rest: "ls a?", why: "?"}, {line: "ls [ab]", rest: "ls [ab]", why: "["},
		{line: "echo {a,b}", rest: "echo {a,b}", why: "{"}, {line: "ls ~", rest: "ls ~", why: "~"},
		{line: `ls a\ b`, rest: `ls a\ b`, why: `\`}, {line: "echo a # b", rest: "echo a # b", why: "comment"},
		{line: "echo =ls", rest: "echo =ls", why: "zsh"}, {line: "echo a==ls", rest: "echo a==ls", why: "zsh"}, {line: "echo --a=:=ls", rest: "echo --a=:=ls", why: "zsh"},
		{line: `echo ""=ls`, rest: `echo ""=ls`, why: "zsh"}, {line: "echo ''=ls", rest: "echo ''=ls", why: "zsh"}, {line: `echo a=""=ls`, rest: `echo a=""=ls`, why: "zsh"},
		{line: "A=1 ls", rest: "A=1 ls", why: "variable"}, {line: "rg A=1", rest: "rg A=1", why: "variable"},
		{line: "! ls", rest: "! ls", why: "!"}, {line: "ls ^b", rest: "ls ^b", why: "^"},
		{line: "(ls)", rest: "(ls)", why: "( )"}, {line: "{ ls; }", rest: "{ ls; }", why: "{"},
		{line: "ls > out", rest: "ls > out", why: "> writes"}, {line: "ls >/dev/nullx", rest: "ls >/dev/nullx", why: "> writes"},
		{line: "echo a2>/dev/null", rest: "echo a2>/dev/null", why: "> writes"}, {line: "ls 2>&1x", rest: "ls 2>&1x", why: "> writes"},
		{line: "ls &>/dev/null", rest: "ls &>/dev/null", why: "background"}, {line: ">/dev/null", rest: ">/dev/null", why: "before the >"},
		{line: "cat < a", rest: "cat < a", why: "< reads"}, {line: "cat <<E\nx\nE", rest: "cat <<E\nx\nE", why: "lines below"},
		{line: "pwd; for f in a; do ls; done", want: "[pwd]", rest: "for f in a; do ls; done", why: "for is"},
		{line: "if ls; then pwd; fi", rest: "if ls; then pwd; fi", why: "if is"},
		{line: "echo a\rrm b", rest: "echo a\rrm b", why: "‹cr›"}, {line: "echo 'a\rb'", rest: "echo 'a\rb'", why: "control"}, {line: "echo 'a\x1b[2Kb'", rest: "echo 'a\x1b[2Kb'", why: "control"},
		{line: "echo a\u00a0b", rest: "echo a\u00a0b", why: "means nothing"}, {line: "echo \xff", rest: "echo \xff", why: "no text"}, {line: "echo '\xff'", rest: "echo '\xff'", why: "no text"},
	} {
		l := shellsplit.Split(c.line)
		var b strings.Builder
		for _, cmd := range l.Commands {
			if cmd.After != "" {
				b.WriteString(" " + string(cmd.After) + " ")
			}
			b.WriteString("[" + strings.Join(cmd.Args, " ") + "]")
		}
		rest, why := "", ""
		if l.Rest != nil {
			rest, why = l.Rest.Text, l.Rest.Why
		}
		if b.String() != c.want || rest != c.rest || !strings.Contains(why, c.why) || (why == "") != (c.why == "") {
			t.Errorf("%q: %s, then %q: %s\nwant %s, then %q: %s", c.line, b.String(), rest, why, c.want, c.rest, c.why)
		}
	}
}

// FuzzSplit: it ends, whatever it is given; what it says of a line is all there, in
// order; and what it gives each command, written in quotes, it reads back.
func FuzzSplit(f *testing.F) {
	for _, s := range []string{"pwd", "a 'b c' \"d\\(\" | e && f || g; h\ni 2>/dev/null", "a $x", "a 'b''c'", "if a; then", "\xff\x00", "a\r", "a ==b", "全 é"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		l := shellsplit.Split(line)
		at := 0
		find := func(text string) {
			i := strings.Index(line[at:], text)
			if i < 0 {
				t.Fatalf("%q: %q is not in it, or not in its place", line, text)
			}
			at += i + len(text)
		}
		for i, c := range l.Commands {
			if (c.After == "") != (i == 0) || len(c.Args) == 0 {
				t.Fatalf("%q: %+v", line, l)
			}
			find(c.Text)
			var words []string
			for _, a := range c.Args {
				if a = "'" + strings.ReplaceAll(a, "'", `'"'"'`) + "'"; strings.Contains(a, `''`) { // two next to each other
					return
				}
				words = append(words, a)
			}
			again := shellsplit.Split(strings.Join(words, " "))
			if again.Rest != nil || len(again.Commands) != 1 || !slices.Equal(again.Commands[0].Args, c.Args) {
				t.Fatalf("%q: %q comes back as %+v", line, c.Args, again)
			}
		}
		if l.Rest != nil {
			if !strings.HasSuffix(line[at:], l.Rest.Text) || l.Rest.Why == "" {
				t.Fatalf("%q: %+v is not to the end", line, l.Rest)
			}
		}
	})
}

// TestPattern: HEAD~1 is a word to every shell. So is HEAD^, but to one of them, with an
// option, a pattern too: that is said. Where it is not known what of, nothing is understood.
func TestPattern(t *testing.T) {
	for line, want := range map[string]string{
		"git diff HEAD~1": "", "git diff HEAD~3..HEAD~1 a": "", "git diff HEAD~1^": "^", "git show HEAD^": "^", "git show HEAD^^2": "^", "git show HEAD~1:a/b.go": "", "git show HEAD a": "", "git show 'HEAD~1'": "",
	} {
		l := shellsplit.Split("pwd; " + line + "; pwd")
		if l.Rest != nil || len(l.Commands) != 3 || l.Commands[0].Pattern != "" || l.Commands[2].Pattern != "" {
			t.Errorf("%s: %+v", line, l)
		} else if got := l.Commands[1].Pattern; !strings.HasPrefix(got, want) || want == "" && got != "" {
			t.Errorf("%s: %q", line, got)
		}
	}
	for _, line := range []string{"ls ~", "ls ~/a", "ls -a~b", "ls .e^v", "ls HEAD^:a/b", "ls HEAD~1^:a/b", "ls a/^/b", "ls 'a'~b", "ls a'b'^", "ls a=~", "ls HEAD^{tree}", "ls a~'b'", "ls @~1"} {
		if l := shellsplit.Split(line); l.Rest == nil {
			t.Errorf("%s is understood: %q", line, l.Commands[0].Args)
		}
	}
}
