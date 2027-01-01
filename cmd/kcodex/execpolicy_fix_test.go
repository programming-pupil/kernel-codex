package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rulereview/reviewtest"
	"github.com/programming-pupil/kernel-codex/shellenv"
)

// saidTo runs kcodex execpolicy with the user at a terminal who types typed.
func saidTo(t *testing.T, typed string, args ...string) (code int, screen string) {
	t.Helper()
	atTerminal(t, typed)
	var both bytes.Buffer // the terminal has both
	code = run(append([]string{"execpolicy"}, args...), &both, &both)
	return code, both.String()
}

// TestReviewFixNobody: who reads the sheet where nobody can be asked, or in a session, is not asked, and no file is
// another one after it.
func TestReviewFixNobody(t *testing.T) {
	w := quarter(t)
	before := sumsOf(t, w.Home)
	code, out, errs := runKcodex(t, "execpolicy", "review", "-fix")
	if got := shownIn(t, w, out); code != 1 || errs != "kcodex: nothing was changed: there is no terminal to ask you on\n" || got != sheetShown {
		t.Errorf("no terminal: exit %d\n%s%s", code, got, errs)
	}
	t.Setenv(shellenv.ThreadID, "s-1")
	code, screen := saidTo(t, "y\ny\ny\ny\ny\n", "review", "-fix")
	if got := shownIn(t, w, screen); code != 1 || !strings.HasPrefix(got, sheetShown) || !strings.Contains(got[len(sheetShown):], "nothing was changed: this runs in a session") {
		t.Errorf("in a session: exit %d\n%s", code, got)
	}
	if code, screen := saidTo(t, "", "review", "-undo"); code != 1 || !strings.Contains(screen, "this runs in a session") {
		t.Errorf("in a session: exit %d\n%s", code, screen)
	}
	if after := sumsOf(t, w.Home); after != before {
		t.Errorf("something is not as it was:\n%s\nbut\n%s", before, after)
	}
	if code, out, errs := runKcodex(t, "execpolicy", "review", "-fix", "-undo"); code != 2 || out != "" || !strings.Contains(errs, "\n       kcodex execpolicy review [-fix|-undo]\n") {
		t.Errorf("both: exit %d\n%s%s", code, out, errs)
	}
}

// TestReviewFixEmpty: a project with nothing to do.
func TestReviewFixEmpty(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	if code, screen := saidTo(t, "", "review", "-fix"); code != 0 || !strings.HasSuffix(screen, "\nThere is nothing that kcodex can do itself.\n") {
		t.Errorf("exit %d\n%s", code, screen)
	}
}

// keptNow are the words of what is kept in w.
func keptNow(t *testing.T, w *reviewtest.World) string {
	t.Helper()
	all, err := remember.List(w.SavedPath())
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	for _, k := range all {
		words = append(words, k.String())
	}
	return strings.Join(words, ", ")
}

// TestReviewFix: what the user says yes to is done, and nothing else; and it can be taken back.
func TestReviewFix(t *testing.T) {
	bashed(t, nil)
	w := quarter(t)
	before, saved := sumsOf(t, w.Home), readFile(t, w.SavedPath())
	code, screen := saidTo(t, "y\nn\nwhat\nY\n\nyes\n", "review", "-fix")
	got := shownIn(t, w, screen)
	head, asked, ok := strings.Cut(got, "\nNOW WHAT KCODEX CAN DO ITSELF\n")
	if code != 0 || !ok || strings.Contains(head, "SAVED") || strings.Contains(head, "go test") || !strings.Contains(head, "git push origin") || !strings.Contains(head, "\n  rm\n") {
		t.Errorf("exit %d\n%s", code, got)
	}
	for _, want := range []string{"  sh tools/seed.sh  SAVED:10\n      there is no ", "\n    take it out? [y/N/q]:   sh tools/check.sh", "\n    yes from now on? [y/N/q]:     y: yes; n, or nothing: no; q: change nothing at all\n    yes from now on? [y/N/q]:   git add\n",
		"\n1 out, 2 in: SAVED\n\nWith that, had the same commands come again: 12 questions, and not 27 (16 fewer, 1 more).\n", "kcodex execpolicy review -undo takes all of this back.\n"} {
		if !strings.Contains(asked, want) {
			t.Errorf("there is no %q in\n%s", want, asked)
		}
	}
	if got := keptNow(t, w); got != "make test, sh tools/check.sh, go test, git commit" {
		t.Errorf("kept are %s", got)
	}
	if text := readFile(t, w.SavedPath()); !strings.Contains(text, ", for you had said yes to it 16 times\nprefix_rule([\"go\", \"test\"]") {
		t.Errorf("it does not say why:\n%s", text)
	}
	if code, out, _ := runKcodex(t, "debug", "asked", "go test ./..."); code != 0 {
		t.Errorf("exit %d\n%s", code, out)
	}
	if code, out, _ := runKcodex(t, "execpolicy", "list"); code != 0 || !strings.Contains(out, ", for you had said yes to it 3 times\n") {
		t.Errorf("exit %d\n%s", code, out)
	}

	code, screen = saidTo(t, "", "review", "-undo")
	if got := shownIn(t, w, screen); code != 0 || got != "SAVED is as it was:\n  there again:  sh tools/seed.sh\n  gone again:   go test\n  gone again:   git commit\n" {
		t.Errorf("exit %d\n%s", code, got)
	}
	if after := sumsOf(t, w.Home); after != before || readFile(t, w.SavedPath()) != saved {
		t.Errorf("it is not as it was:\n%s\nbut\n%s", before, after)
	}
	if code, screen := saidTo(t, "", "review", "-undo"); code != 1 || screen != "kcodex: there is no change to take back\n" {
		t.Errorf("exit %d\n%s", code, screen)
	}
}

// TestReviewFixNothing: q, no to all, and a terminal that is gone in the middle of it change nothing, whatever
// was said yes to before.
func TestReviewFixNothing(t *testing.T) {
	w := quarter(t)
	before := sumsOf(t, w.Home)
	for _, typed := range []string{"y\ny\nq\n", "n\nn\nn\nn\nn\n", "\n\n\n\n\n", "y\ny\n", "", "y\ny\ny\ny\ny", "what"} {
		code, screen := saidTo(t, typed, "review", "-fix")
		if code != 0 || !strings.HasSuffix(screen, "\nNothing was changed.\n") {
			t.Errorf("%q: exit %d\n%s", typed, code, screen)
		}
		if after := sumsOf(t, w.Home); after != before {
			t.Fatalf("%q: it is not as it was:\n%s\nbut\n%s", typed, before, after)
		}
	}
}

// typing is a terminal at which something happens before the user types.
type typing struct {
	first func()
	io.Reader
}

func (r *typing) Read(b []byte) (int, error) {
	if r.first != nil {
		r.first()
		r.first = nil
	}
	return r.Reader.Read(b)
}

// TestReviewFixBeside: what was kept in another kcodex while the user read the sheet is there at the end, and what somebody
// took out meanwhile is no error.
func TestReviewFixBeside(t *testing.T) {
	w := quarter(t)
	atTerminal(t, "")
	stdin = &typing{func() {
		if _, err := w.Saved().Keep([][]string{{"npm", "test"}}, remember.From{Session: "s-2"}); err != nil {
			t.Error(err)
		}
		if _, err := remember.Remove(w.SavedPath(), []string{"sh", "tools/seed.sh"}); err != nil {
			t.Error(err)
		}
	}, strings.NewReader("y\ny\ny\nn\nn\n")}
	var both bytes.Buffer
	if code := run([]string{"execpolicy", "review", "-fix"}, &both, &both); code != 0 || keptNow(t, w) != "make test, npm test, go test" {
		t.Errorf("exit %d, kept are %s\n%s", code, keptNow(t, w), both.String())
	}
	// And then somebody writes in it: it is not taken back over their head.
	if _, err := w.Saved().Keep([][]string{{"go", "vet"}}, remember.From{Session: "s-3"}); err != nil {
		t.Fatal(err)
	}
	if code, screen := saidTo(t, "", "review", "-undo"); code != 1 || !strings.Contains(screen, "was written to since: what it was before is in ") || keptNow(t, w) != "make test, npm test, go test, go vet" {
		t.Errorf("exit %d, kept are %s\n%s", code, keptNow(t, w), screen)
	}
}

// TestReviewKeys: whatever of a command the sheet shows, and wherever, there is no key in it; nor in what -fix asks.
func TestReviewKeys(t *testing.T) {
	w := quarter(t)
	for _, f := range []string{"up.sh", "send.sh", "gone.sh"} {
		w.Write(filepath.Join(w.Root, "tools", f), "true\n")
	}
	const secret = "0123456789made0up0abcdef"
	w.Rules("forbidden git push")
	s := w.Open("")
	s.Run("npm deprecate shop old --otp "+secret, reviewtest.No) // and is for npm a little later
	s.End()
	w.Rules("allow sh", "allow npm", "allow curl -H 'Authorization:", "allow deploy --token="+secret, "forbidden make ship --token="+secret, "allow make ship --token="+secret)
	w.Write(w.SavedPath(), readFile(t, w.SavedPath())+reviewtest.RulesText("allow bash tools/old.sh --token="+secret, "allow bash tools/old.sh --token=more"+secret))
	lines := []string{
		"sh tools/up.sh sk-" + secret, "sh tools/up.sh --token " + secret, "sh tools/up.sh --password='" + secret + " " + secret + "'", "sh tools/up.sh https://me:" + secret + "@shop.test/", // by a rule that lets more run than that
		"npm publish --otp " + secret, "npm run build --token=" + secret,
		"bash tools/send.sh --token=" + secret, "bash tools/gone.sh --api-key " + secret, // asked about
		"API_KEY=" + secret + " bash tools/send.sh", "make ship --token=" + secret, "curl -H 'Authorization: Bearer " + secret + "' https://shop.test",
		"bash tools/send.sh && rm --token=" + secret + " -rf dist", "bash tools/send.sh --token=" + secret + " > out.txt", "touch ../--token=" + secret, "touch .git/--token=" + secret,
	}
	for range 4 {
		w.Now = w.Now.Add(24 * time.Hour)
		s := w.Open("")
		for _, l := range lines {
			s.Run(l, reviewtest.Yes)
		}
		s.Run("git commit -m wip", reviewtest.Yes)
		s.End()
	}
	s = w.Open("")
	s.Run("git commit -m 'password="+secret+"'", reviewtest.No)
	s.Run("go test -run 'TestLogin/token="+secret+"' ./...", reviewtest.Late)
	s.End()
	if err := os.Remove(filepath.Join(w.Root, "tools/gone.sh")); err != nil {
		t.Fatal(err)
	}
	w.Now = w.Now.Add(20 * 24 * time.Hour)
	code, out, errs := runKcodex(t, "execpolicy", "review")
	_, screen := saidTo(t, strings.Repeat("y\n", 20), "review", "-fix")
	_, undone := saidTo(t, "", "review", "-undo")
	for what, text := range map[string]string{"review": out, "-fix": screen, "-undo": undone} {
		for l := range strings.Lines(text) {
			if strings.Contains(l, secret[:8]) {
				t.Errorf("%s shows a key: %s", what, shownIn(t, w, l))
			}
		}
	}
	for _, want := range []string{
		"you said no to it: npm deprecate shop old --otp …\n", "sh tools/up.sh … then", "sh tools/up.sh '--password=…' then", "sh tools/up.sh https://me:…@shop.test/ then", "  commands with what looks like a key in them\n      you said yes to it 8 times,",
		"never said yes to it: go test -run 'TestLogin/token=…' ./...\n", ": git commit -m 'password=…'\n", "  make ship --token=…  ", "forbids make ship --token=…, and", "  bash tools/old.sh --token=…  ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("there is no %q", want)
		}
	}
	if code != 0 || errs != "" || t.Failed() {
		t.Errorf("exit %d\n%s%s", code, shownIn(t, w, out), errs)
	}
}

// TestReviewKeyGone: a rule with a key in it that was kept once is in force no more, and the sheet has it taken out; and
// who did that is told where the key is still.
func TestReviewKeyGone(t *testing.T) {
	w := quarter(t)
	w.Write(filepath.Join(w.Root, "tools/send.sh"), "true\n")
	const secret = "0123456789made0up0abcdef"
	w.Write(w.SavedPath(), readFile(t, w.SavedPath())+"\n# yes from now on: 2026-10-09, in session s-1, asked about call_9\n"+reviewtest.RulesText("allow sh tools/send.sh --token="+secret))
	const said = "  sh tools/send.sh --token=…  SAVED:16\n      kcodex has no such rule any more, and does not go by it\n      without it nothing changes\n"
	if _, out, _ := runKcodex(t, "execpolicy", "review"); !strings.Contains(shownIn(t, w, out), said) {
		t.Error(shownIn(t, w, out))
	}
	code, screen := saidTo(t, "y\nq\n", "review", "-fix") // q: nothing is changed, and there is no file of before
	if code != 0 || strings.Contains(screen, "still in") || !strings.Contains(readFile(t, w.SavedPath()), secret) {
		t.Errorf("exit %d\n%s", code, screen)
	}
	_, screen = saidTo(t, "n\nn\ny\nn\nn\nn\n", "review", "-fix")
	if b := readFile(t, w.SavedPath()); strings.Contains(b, secret) || !strings.Contains(readFile(t, remember.Before(w.SavedPath())), secret) {
		t.Errorf("there is now\n%s", b)
	}
	if want := "\nWhat looks like a key is still in SAVED.before, for -undo: delete that file if it is one.\n"; !strings.Contains(shownIn(t, w, screen), want) || strings.Contains(screen, secret) {
		t.Errorf("there is no %q in\n%s", want, shownIn(t, w, screen))
	}
}
