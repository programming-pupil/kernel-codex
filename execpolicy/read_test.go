package execpolicy

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// shownRules is the rules of p as the tests write them.
func shownRules(p *Policy) string {
	var all []string
	for _, r := range p.Rules {
		s := r.At() + " " + string(r.Decision) + " " + r.String()
		if r.Why != "" {
			s += " (" + r.Why + ")"
		}
		if r.AnyCase {
			s += " any case"
		}
		all = append(all, s)
	}
	return strings.Join(all, "\n")
}

const shop = `# the rules of the shop
prefix_rule(
    pattern = ["make", "test"],
    match = ["make test", ["make", "test", "-j4"]],
    not_match = ["make ship"],
)

looks = ["view", "list"]
prefix_rule(pattern = ["gh", "pr", looks])

for what in ["push", "publish"]:
    prefix_rule(["npm", what], "forbidden", justification = "a person " + what + "es")

prefix_rule(pattern = ["cp"], decision = "prompt")
[prefix_rule(["brew", x], decision = "prompt-user") for x in ("install", "upgrade")]
prefix_rule(pattern = ["get"] + ["-a b"], canonical_matching = True)
`

func TestRead(t *testing.T) {
	p, err := Read("shop.rules", shop)
	if err != nil {
		t.Fatal(err)
	}
	const want = `shop.rules:2 allow make test
shop.rules:9 allow gh pr view|list
shop.rules:12 forbidden npm push (a person pushes)
shop.rules:12 forbidden npm publish (a person publishes)
shop.rules:14 prompt cp
shop.rules:15 prompt brew install
shop.rules:15 prompt brew upgrade
shop.rules:16 allow get '-a b' any case`
	if got := shownRules(p); got != want {
		t.Errorf("read\n%s\nwant\n%s", got, want)
	}
}

// TestReadWrong: whatever is wrong is said with the line, and there are no rules then.
func TestReadWrong(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"not closed", "prefix_rule(\n  pattern = [\"a\"]\n", `a.rules:3:1: got end of file, want ')'`},
		{"decision", "\nprefix_rule(['a'], decision = 'deny')", `a.rules:2:12: prefix_rule: decision is "deny", and can be allow, prompt or forbidden`},
		{"misspelt", "prefix_rule(['a'], decisions = 'allow')", `a.rules:1:12: prefix_rule: unexpected keyword argument "decisions" (did you mean decision?)`},
		{"no pattern", "prefix_rule(decision = 'allow')", "a.rules:1:12: prefix_rule: missing argument for pattern"},
		{"empty pattern", "prefix_rule([])", "a.rules:1:12: prefix_rule: pattern: it has to be a list of words, and there has to be one in it"},
		{"a text for a pattern", "prefix_rule('git push')", "a.rules:1:12: prefix_rule: pattern: it has to be a list of words, and there has to be one in it"},
		{"no choice", "prefix_rule(['a', []])", "a.rules:1:12: prefix_rule: pattern: there is an empty list in it"},
		{"an empty word", "prefix_rule(['a', ''])", "a.rules:1:12: prefix_rule: pattern: there is an empty word in it"},
		{"a number", "prefix_rule(['a', 1])", "a.rules:1:12: prefix_rule: pattern: there is int in it, where a word belongs"},
		{"a number in a choice", "prefix_rule(['a', ['b', 1]])", "a.rules:1:12: prefix_rule: pattern: there is int in it, where a word belongs"},
		{"no reason", "prefix_rule(['a'], justification = ' ')", "a.rules:1:12: prefix_rule: the justification is a text, and not an empty one: leave it out, or say why"},
		{"match is a text", "prefix_rule(['a'], match = 'a b')", "a.rules:1:12: prefix_rule: match: it has to be a list, and is string"},
		{"match: a quote", "prefix_rule(['a'], match = [\"a 'b\"])", `a.rules:1:12: prefix_rule: match: "a 'b": a ' is never closed`},
		{"match: nothing", "prefix_rule(['a'], match = [' '])", "a.rules:1:12: prefix_rule: match: there is an example in it without a word"},
		{"match fails", "x = 1\nprefix_rule(['git', 'push'], match = ['git push', 'git -C a push'])", `a.rules:2: the rule "git push" should be about "git -C a push" (match), and is not`},
		{"not_match fails", "prefix_rule(['git', ['push', 'pull']], not_match = ['git pull \"a b\"'])", `a.rules:1: the rule "git push|pull" should not be about "git pull 'a b'" (not_match), and is`},
		{"undefined", "prefix_rule(words)", "a.rules:1:13: undefined: words"},
		{"another function", "print('a')", "a.rules:1:1: there is no print in a rules file: there are prefix_rule, host_executable and network_rule"},
		{"a name for a function", "p = prefix_rule\np(['a'])", "a.rules:2:1: there is no p in a rules file: there are prefix_rule, host_executable and network_rule"},
		{"load", "load('b.rules', 'x')", "a.rules:1:1: a rules file stands alone: there is no load. kcodex reads all that are in the folder"},
		{"def", "def f():\n  pass", "a.rules:1:1: kcodex does not read functions in a rules file"},
		{"lambda", "f = lambda: 1", "a.rules:1:5: kcodex does not read functions in a rules file"},
		{"if", "if True:\n  prefix_rule(['a'])", "a.rules:1:1: kcodex does not read if in a rules file"},
		{"if in a list", "x = [y for y in [1] if y]", "a.rules:1:21: kcodex does not read if in a rules file"},
		{"times", "x = 'a' * 9", "a.rules:1:9: kcodex does not read * in a rules file"},
		{"percent", "x = '%s' % 'a'", "a.rules:1:10: kcodex does not read % in a rules file"},
		{"+=", "x = 'a'\nx += 'b'", "a.rules:2:3: kcodex does not read += in a rules file"},
		{"method", "x = 'a b'.split()", "a.rules:1:5: kcodex does not read .split in a rules file"},
		{"dict", "x = {}", "a.rules:1:5: kcodex does not read {} in a rules file"},
		{"index", "x = [1][0]", "a.rules:1:5: kcodex does not read [] behind a value in a rules file"},
		{"f-string", "\nx = f'{1}'", `a.rules:2:11: kcodex does not read f"…": put the text together with +, or write it out`},
		{"+ of two sorts", "x = 'a' + ['b']", "a.rules:1:9: unknown binary op: string + list"},
		{"host without its name", "host_executable('git', ['/usr/bin/got'])", `a.rules:1:16: host_executable: "/usr/bin/got" is no absolute path of git`},
		{"host beside", "host_executable('git', ['bin/git'])", `a.rules:1:16: host_executable: "bin/git" is no absolute path of git`},
		{"host is a path", "host_executable('/a/git', [])", `a.rules:1:16: host_executable: name is "/a/git", and has to be a program's name alone`},
	} {
		p, err := Read("a.rules", c.text)
		if err == nil || p != nil {
			t.Errorf("%s: no error, rules %v", c.name, p)
		} else if err.Error() != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, err, c.want)
		}
	}
}

// TestReadLimits: neither time nor memory is a file's to take.
func TestReadLimits(t *testing.T) {
	small := limits{bytes: 400, steps: 5000, made: 1000}
	loops := ""
	for i := range 6 {
		loops += strings.Repeat(" ", i) + "for a in [1, 2, 3, 4, 5, 6, 7, 8, 9]:\n"
	}
	list := "['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n', 'o', 'p', 'q', 'r', 's']"
	double := "x = 'aaaaaaaaaa'\nfor i in [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]:\n  x = x + x\n"
	for _, c := range []struct{ name, text, want string }{
		{"long", strings.Repeat("#", 401), "a.rules: it has 401 bytes, and 400 are the most that are read"},
		{"loops", loops + "      x = 1\n", "it goes on and on: kcodex stopped it after 5000 steps"},
		{"texts", double, "a.rules:3:9: it makes too much out of little: kcodex stopped it"},
		{"lists", strings.Replace(double, "'aaaaaaaaaa'", "[1, 2, 3, 4, 5, 6, 7, 8, 9]", 1), "a.rules:3:9: it makes too much out of little: kcodex stopped it"},
		{"one list, in many rules", "x = " + list + "\nfor a in x:\n  for b in [1, 2, 3, 4, 5]:\n    prefix_rule(x)\n", "it makes too much out of little: kcodex stopped it"},
		{"one place for many words, in many rules", "x = " + list + "\nfor a in x:\n  for b in [1, 2, 3, 4, 5]:\n    prefix_rule([x])\n", "it makes too much out of little: kcodex stopped it"},
		{"one example, in many rules", "x = " + list + "\nfor a in x:\n  for b in [1, 2, 3, 4, 5]:\n    prefix_rule(['a'], match = ['a b c d e f g h i j'])\n", "it makes too much out of little: kcodex stopped it"},
		{"rules", "x = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n', 'o', 'p', 'q']\nfor a in x:\n  for b in x:\n    prefix_rule(x + [x])\n", "it makes too much out of little: kcodex stopped it"},
	} {
		if _, err := read("a.rules", c.text, small); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s:\n got %v\nwant %s", c.name, err, c.want)
		}
	}
	if t.Failed() {
		return // without them, the next would be the memory of the machine
	}
	// With the limits there are, it takes no time worth speaking of.
	start := time.Now()
	for _, text := range []string{loops + "      x = 1\n", strings.Replace(double, "12]", "12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30]", 1)} {
		if _, err := Read("a.rules", text); err == nil {
			t.Errorf("%q: no error", text)
		}
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("two files took %v", took)
	}
}

// TestReadHosts: a full path in an example is the program of its name, unless the file says
// where that is, wherever in the file it does.
func TestReadHosts(t *testing.T) {
	const hosts = "host_executable(name = 'git', paths = ['/usr/bin/git'])\n"
	for text, ok := range map[string]bool{
		"prefix_rule(['git'], match = ['/opt/git status'])":                true,
		"prefix_rule(['git'], match = ['/usr/bin/git status'])\n" + hosts:  true,
		"prefix_rule(['git'], match = ['/opt/git status'])\n" + hosts:      false,
		"prefix_rule(['git'], not_match = ['/opt/git status'])\n" + hosts:  true,
		"prefix_rule(['git'], match = ['./git status'])":                   false,
		"prefix_rule(['/opt/git'], match = ['/opt/git a'])\n" + hosts:      true,
		"prefix_rule(['/opt/git'], not_match = ['/usr/bin/git a', 'git'])": true,
	} {
		if _, err := Read("a.rules", text); (err == nil) != ok {
			t.Errorf("%s: %v", text, err)
		}
	}
}

// TestReadNetwork: a rule for the network is no mistake, and it is said that it does nothing.
func TestReadNetwork(t *testing.T) {
	p, err := Read("a.rules", "\nnetwork_rule(host = 'shop.test', protocol = 'https', decision = 'deny')")
	if err != nil || len(p.Rules) != 0 || len(p.Ignored) != 1 || !strings.HasPrefix(p.Ignored[0], "a.rules:2: network_rule is read, and nothing goes by it yet: deny to shop.test") {
		t.Errorf("%v %+v", err, p)
	}
}

// TestSplit: an example is split as Codex splits it, and as a shell does.
func TestSplit(t *testing.T) {
	for _, text := range []string{`a b`, `a  'b c'`, `a "b \" \\ \c $"`, `a b\ c''d ""`, "a\tb\nc", `a\'b`} {
		got, err := split(text)
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		cmd := exec.Command("/bin/sh", "-c", `printf '%s\001' `+strings.ReplaceAll(strings.ReplaceAll(text, "\n", " "), `"$"`, `'$'`))
		cmd.Env = []string{"PATH=" + os.DevNull}
		out, err := cmd.Output()
		if want := strings.TrimSuffix(string(out), "\x01"); err != nil || strings.Join(got, "\x01") != want {
			t.Errorf("%s: %q, and the shell has %q (%v)", text, got, want, err)
		}
	}
	for _, text := range []string{`a '`, `a "b`, `a \`} {
		if got, err := split(text); err == nil {
			t.Errorf("%s: %q, and no error", text, got)
		}
	}
}
