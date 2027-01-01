package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/rulereview/reviewtest"
)

// Lesson 117: the sheet, and what becomes of the rules.

// quarter is a user's autumn on a shop: what they said yes to from now on at its beginning, what they wrote
// themselves, and what came up since. It ends on the day that is today to kcodex.
func quarter(t *testing.T) *reviewtest.World {
	t.Helper()
	home := configHome(t, "", "")
	workDir(t)
	root, err := os.Getwd()
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 8, 9, 0, 0, 0, time.Local)
	w := reviewtest.New(home, root, start)
	systemConfigFile = filepath.Join(home, "etc", "config.toml") // configHome puts it back
	was := reviewNow
	reviewNow = func() time.Time { return w.Now }
	t.Cleanup(func() { reviewNow = was })
	w.Write(filepath.Join(root, "tools/seed.sh"), "true\n")
	w.Write(filepath.Join(root, "tools/check.sh"), "true\n")
	w.Write(filepath.Join(root, "tools/db.py"), "pass\n")
	w.Rules("allow npm", "allow make docs", "allow make docs html", "forbidden git push", "allow git push origin")
	on := func(month time.Month, day int, do func(s *reviewtest.Session)) {
		w.Now = time.Date(2026, month, day, 9, 0, 0, 0, time.Local)
		s := w.Open("")
		s.Turn()
		do(s)
		s.End()
	}
	on(10, 8, func(s *reviewtest.Session) {
		s.Run("make test", reviewtest.FromNow)
		s.Run("sh tools/seed.sh", reviewtest.FromNow)
		s.Run("sh tools/check.sh", reviewtest.FromNow)
		s.Run("npm unpublish shop-web@1.2.0", "") // the user is not asked, and sees it
		s.Run("python3 tools/db.py show", reviewtest.No)
	})
	if err := os.Remove(filepath.Join(root, "tools/seed.sh")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []int{12, 14, 20, 27} {
		on(10, d, func(s *reviewtest.Session) {
			s.Run("make test", "")
			s.Run("npm run build", "")
			s.Run("go test ./...", reviewtest.Yes)
			s.Run("python3 tools/db.py show", reviewtest.Yes)
		})
	}
	for d := range 12 {
		on(11, 2+2*d, func(s *reviewtest.Session) {
			s.Run("make test", "")
			s.Run("go test ./... -count=1", reviewtest.Yes)
			if d%4 == 0 {
				s.Run("git add -A && git commit -m wip", reviewtest.Yes)
				s.Run("npm publish --tag next --otp 123456", "")
				s.Run("rm -rf dist", reviewtest.Yes)
				s.Run("git push", "")
			}
		})
	}
	w.Now = time.Date(2026, 11, 26, 9, 0, 0, 0, time.Local)
	return w
}

// shownIn is what a screen has, with short names for where w is.
func shownIn(t *testing.T, w *reviewtest.World, screen string) string {
	t.Helper()
	saved := w.SavedPath()
	for _, p := range [][2]string{{saved, "SAVED"}, {w.Home, "HOME"}, {w.Root, "ROOT"}} {
		real, err := filepath.EvalSymlinks(p[0])
		if err != nil {
			real = p[0]
		}
		screen = strings.ReplaceAll(strings.ReplaceAll(screen, real, p[1]), p[0], p[1])
	}
	return screen
}

const sheetShown = `7 rules to let commands run here without a question. To look back at, 17 sessions of this project are left, the first of 2026-10-08.
Not seen in them is not the same as not used: nobody can know what was in those you deleted, or on another computer.

TAKE OUT, and nothing changes
  git push origin  HOME/rules/default.rules:5
      HOME/rules/default.rules:4 forbids git push, and the strictest counts
      as long as that one is there, nothing changes without this one

TAKE OUT
  make docs  HOME/rules/default.rules:2
      nothing like it came up since that file was last changed, on 2026-10-08, in 16 sessions. If it does, you are asked
      in those sessions it let nothing run
  make docs html  HOME/rules/default.rules:3
      nothing like it came up since that file was last changed, on 2026-10-08, in 16 sessions. If it does, you are asked
      in those sessions it let nothing run
  sh tools/seed.sh  SAVED:10
      there is no tools/seed.sh, in the project's folder: whoever puts one there has it run, and nobody is asked
      in those sessions it let nothing run
  sh tools/check.sh  SAVED:13
      nothing like it came up since 2026-10-08, in 16 sessions. If it does, you are asked
      in those sessions it let nothing run

SAY LESS
  npm  HOME/rules/default.rules:1
      it let 8 commands run, the last on 2026-11-18. These let 4 of them run, and little else:
        prefix_rule(["npm", "run", "build"], decision = "allow")  # 4, the last on 2026-10-27
      you are asked about npm publish then, which it let run 3 times, the last on 2026-11-18
      you are asked about npm unpublish then, which it let run once, the last on 2026-10-08

SAY YES FROM NOW ON
  go test
      you said yes to it 16 times, in 16 sessions, the last on 2026-11-24: 16 questions fewer
      it lets this run, too: go test -count=1 ./...
      you are still asked about: go install
  git add
      you said yes to it 3 times, in 3 sessions, the last on 2026-11-18: 3 questions fewer, but only together with others of these
      it lets this run, too: git add -A
      you are still asked about: git push
  git commit
      you said yes to it 3 times, in 3 sessions, the last on 2026-11-18: 3 questions fewer, but only together with others of these
      it lets this run, too: git commit --amend
      you are still asked about: git push

YOU SAID YES TO THESE, TOO, AND THERE IS NO RULE TO HAVE
  python3 tools/db.py show
      you said yes to it 4 times, in 4 sessions, the last on 2026-10-27
      it would let run what you said no to
      on 2026-10-08: python3 tools/db.py show
      since then you said yes to it 4 times: if you think otherwise by now, write that rule yourself, in default.rules
  rm
      you said yes to it 3 times, in 3 sessions, the last on 2026-11-18
      nobody put it on the list of what one can say yes to for good

With the 5 changes that kcodex can make itself, had the same commands come again: 10 questions, and not 27 (19 fewer, 2 more).
Nothing was changed. kcodex execpolicy review -fix asks you about each.
What somebody wrote only an editor changes: where it is stands next to it.
`

// sumsOf are all files below dir, and what is in them.
func sumsOf(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		fmt.Fprintf(&all, "%s: %x\n", path, sha256.Sum256(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}

// TestReview: the sheet, and that it is only a sheet: no file is another one after it.
func TestReview(t *testing.T) {
	w := quarter(t)
	before := sumsOf(t, w.Home)
	code, out, errs := runKcodex(t, "execpolicy", "review")
	if got := shownIn(t, w, out); code != 0 || errs != "" || got != sheetShown {
		t.Errorf("exit %d\n%s%s", code, got, errs)
	}
	if after := sumsOf(t, w.Home); after != before {
		t.Errorf("something is not as it was:\n%s\nbut\n%s", before, after)
	}
	for _, args := range [][]string{{"make"}, {"-x"}} {
		if code, out, errs := runKcodex(t, append([]string{"execpolicy", "review"}, args...)...); code != 2 || out != "" || !strings.Contains(errs, "Usage: kcodex execpolicy list\n       kcodex execpolicy review") {
			t.Errorf("%q: exit %d\n%s%s", args, code, out, errs)
		}
	}
}

// TestReviewMore: what there is to say where not all is as it should be: a rule in a file that is kcodex's, one in the
// project's that others go by too, files and lines that nobody can read, and sessions that do not say who let what run.
func TestReviewMore(t *testing.T) {
	w := quarter(t)
	w.Write(filepath.Join(w.Home, "config.toml"), "[projects.\""+w.Root+"\"]\ntrust_level = \"trusted\"\n")
	w.Write(filepath.Join(w.Root, ".kcodex", "rules", "shop.rules"), reviewtest.RulesText("allow sh tools/old.sh", "allow go vet"))
	mine := filepath.Join(w.Home, "rules", "default.rules")
	w.Write(mine, readFile(t, mine)+reviewtest.RulesText("allow go vet ./cart")) // in their other projects, too, where there is no such rule
	w.Write(w.SavedPath(), readFile(t, w.SavedPath())+reviewtest.RulesText("forbidden make ship", "allow git push", "allow make lint"))
	s := w.Open("")
	s.Yolo = true
	s.Run("make lint", "")
	s.End()
	files, err := rollout.AllFiles(w.Store.Dir())
	if err != nil {
		t.Fatal(err)
	}
	w.Write(files[0], "not what it was\n"+readFile(t, files[0]))
	w.Write(files[1], readFile(t, files[1])+"{\"type\":\"event_msg\",\"payload\":{\"type\":\"approval_resolved\",\n")
	code, out, errs := runKcodex(t, "execpolicy", "review")
	got := shownIn(t, w, out)
	for _, want := range []string{
		"\n1 session ran commands and did not write down who let them: -yolo does not.\n1 file could not be read: HOME/sessions/",
		".jsonl\n1 line in them could not be read.\n",
		"  sh tools/old.sh  .kcodex/rules/shop.rules:1\n      there is no tools/old.sh, in the project's folder: whoever puts one there has it run, and nobody is asked\n      in those sessions it let nothing run\n      others go by this file, too, and what they use it for is not to be seen here\n",
		"  make ship  SAVED:14\n      it says forbidden, and nothing in this file is: put it in default.rules, in the folder above\n      without it nothing changes\n",
		"  git push  SAVED:15\n      HOME/rules/default.rules:4 forbids git push, and the strictest counts\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("there is no %q in\n%s", want, got)
		}
	}
	if code != 0 || errs != "" || strings.Contains(got, "  make lint  ") || strings.Contains(got, "go vet") {
		t.Errorf("exit %d\n%s%s", code, got, errs)
	}
}

// TestReviewScript: with -yolo the commands that a script calls for have no line of their own in the file, only the script
// has. That commands ran, and nobody wrote down who let them, is so all the same; and what is in the script came up.
func TestReviewScript(t *testing.T) {
	w := quarter(t)
	s := apitest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "exec", `text(await tools.exec_command({cmd: "echo docs html"}))`)), modeltest.Answer("好了。"))
	w.Write(filepath.Join(w.Home, "config.toml"), "model = \"gpt-5.5\"\nopenai_base_url = \""+s.URL()+"\"\n")
	t.Setenv("OPENAI_API_KEY", "test-key")
	w.Now = time.Date(2026, 10, 8, 9, 0, 0, 0, time.Local)
	w.Rules("allow echo docs", "allow echo notes")
	w.Now = time.Now()
	if _, shown := execOut(t, "exec", "-yolo", "-enable", "code_mode", "印一下"); !strings.Contains(shown, `"output":"docs html`) {
		t.Fatalf("the script did not run:\n%s", shown)
	}
	w.Now = time.Now().Add(time.Hour)
	code, out, errs := runKcodex(t, "execpolicy", "review")
	if code != 0 || errs != "" || !strings.Contains(out, "\n1 session ran commands and did not write down who let them") || strings.Contains(out, "  echo docs  ") || !strings.Contains(out, "  echo notes  ") {
		t.Errorf("exit %d\n%s%s", code, shownIn(t, w, out), errs)
	}
}

// TestReviewElsewhere: a project with no rules and no sessions, and one that the user does not trust.
func TestReviewElsewhere(t *testing.T) {
	w := quarter(t)
	workDir(t)
	if code, out, errs := runKcodex(t, "execpolicy", "review"); code != 0 || errs != "" || !strings.Contains(out, "No session of this project is left to look back at.\n") || strings.Contains(out, "sh tools/") || !strings.Contains(out, "git push origin") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Remove(filepath.Join(w.Home, "rules", "default.rules")))
	if code, out, _ := runKcodex(t, "execpolicy", "review"); code != 0 || !strings.HasPrefix(out, "0 rules to let") || !strings.HasSuffix(out, "\nThere is nothing to take out, and nothing to add.\n") {
		t.Errorf("exit %d\n%s", code, out)
	}
	here, err := os.Getwd()
	must(err)
	real, err := filepath.EvalSymlinks(here)
	must(err)
	must(os.WriteFile(filepath.Join(w.Home, "config.toml"), []byte("[projects.\""+real+"\"]\ntrust_level = \"untrusted\"\n"), 0o600))
	if code, out, errs := runKcodex(t, "execpolicy", "review"); code != 1 || out != "" || !strings.Contains(errs, "this project is untrusted") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
}

// TestReviewHint: below the list stands that one can go through it, once the oldest yes is a month old; not before.
func TestReviewHint(t *testing.T) {
	w := quarter(t)
	const hint = "\nThe oldest of them is of 2026-10-08. What they let run since, and which could go: kcodex execpolicy review\n"
	if _, out, _ := runKcodex(t, "execpolicy", "list"); !strings.HasSuffix(out, hint) {
		t.Error(out)
	}
	w.Now = time.Date(2026, 11, 6, 9, 0, 0, 0, time.Local)
	if _, out, _ := runKcodex(t, "execpolicy", "list"); strings.Contains(out, "The oldest") {
		t.Error(out)
	}
	// What a hand wrote has no day.
	w.Write(w.SavedPath(), remember.Text([]string{"make", "test"})+"\n")
	w.Now = time.Date(2027, 11, 6, 9, 0, 0, 0, time.Local)
	if _, out, _ := runKcodex(t, "execpolicy", "list"); strings.Contains(out, "The oldest") {
		t.Error(out)
	}
}

// TestListNoSay: who wrote into the file that is kcodex's that something must not run is told that it is not in force, by
// the list as by the sheet.
func TestListNoSay(t *testing.T) {
	w := quarter(t)
	w.Write(w.SavedPath(), readFile(t, w.SavedPath())+reviewtest.RulesText("forbidden make ship", "prompt make test deploy", "allow make lint"))
	_, out, _ := runKcodex(t, "execpolicy", "list")
	for _, want := range []string{
		"\n  make ship          by hand: it says forbidden, and nothing in this file is: put it in default.rules, in the folder above\n",
		"\n  make test deploy   by hand: it says prompt, and nothing in this file is: put it in default.rules, in the folder above\n",
		"\n  make lint          by hand\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("there is no %q in\n%s", want, out)
		}
	}
}
