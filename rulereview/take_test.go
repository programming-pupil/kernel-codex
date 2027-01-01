package rulereview_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rulereview"
	"github.com/programming-pupil/kernel-codex/rulereview/reviewtest"
)

// review is what there is to go by in w: the rules of the files in it, and its sessions. more are
// files of others: the name of each says whose.
func review(t *testing.T, w *reviewtest.World, more ...*rulereview.Rule) *rulereview.Review {
	t.Helper()
	v := &rulereview.Review{Past: past(t, w), Root: w.Root, Table: remember.Known, Home: w.Home, Now: w.Now, Rules: more,
		Here: func(dir string) bool {
			rel, err := filepath.Rel(w.Root, dir)
			return err == nil && filepath.IsLocal(rel)
		}}
	path := filepath.Join(w.Home, "rules", "default.rules")
	if b, err := os.ReadFile(path); err == nil {
		fi, err := os.Stat(path)
		must(t, err)
		v.Rules = append(v.Rules, scoped(t, path, string(b), rulereview.User, "", fi.ModTime())...)
	}
	kept, err := remember.List(w.SavedPath())
	must(t, err)
	for _, k := range kept {
		since, _ := k.Since()
		v.Rules = append(v.Rules, &rulereview.Rule{Rule: k.Rule, Scope: rulereview.Saved, Since: since, Kept: k.Ours})
	}
	return v
}

func scoped(t *testing.T, path, text string, scope rulereview.Scope, below string, since time.Time) (all []*rulereview.Rule) {
	t.Helper()
	p, err := execpolicy.Read(path, text)
	must(t, err)
	for _, r := range p.Rules {
		all = append(all, &rulereview.Rule{Rule: r, Scope: scope, Below: below, Since: since})
	}
	return all
}

var names = map[rulereview.Why]string{rulereview.Stopped: "stopped", rulereview.Covered: "covered", rulereview.NoSay: "no say", rulereview.Gone: "gone", rulereview.Wide: "wide", rulereview.Quiet: "quiet"}

// takes are what the sheet says could go, one a line.
func takes(s *rulereview.Sheet) string {
	var all []string
	for _, t := range s.Take {
		line := t.String() + ": " + names[t.Why]
		if t.By != nil {
			line += " by " + t.By.String()
		}
		if t.File != "" {
			line += " " + t.File
		}
		for _, i := range t.Instead {
			line += fmt.Sprintf(" +%s*%d", execpolicy.Words(i.Words), i.Let)
		}
		for _, i := range t.Besides {
			line += fmt.Sprintf(" -%s*%d", execpolicy.Words(i.Words), i.Let)
		}
		for _, l := range t.Nos {
			line += " !" + l.Request.Text
		}
		all = append(all, line)
	}
	return strings.Join(all, "\n")
}

// days has the world go on for so many, with a session on each in which say comes up.
func days(w *reviewtest.World, n int, say func(s *reviewtest.Session)) {
	for range n {
		w.Now = w.Now.Add(24 * time.Hour)
		s := w.Open("")
		s.Turn()
		if say != nil {
			say(s)
		}
		s.End()
	}
}

// TestTakeNothing: what goes and nothing changes. What decides is which of them comes first, whose they are, and
// what the table makes of the file that is kcodex's.
func TestTakeNothing(t *testing.T) {
	type file struct {
		scope rulereview.Scope
		below string // of the project's root
		rules []string
	}
	for name, c := range map[string]struct {
		files []file
		want  []string
	}{
		"a shorter one": {[]file{{rulereview.User, "", []string{"allow make", "allow make test", "allow go test"}}}, []string{"make test: covered by make"}},
		"behind it":     {[]file{{rulereview.User, "", []string{"allow make test", "allow make"}}}, []string{"make test: covered by make"}},
		"twice":         {[]file{{rulereview.User, "", []string{"allow make test", "allow go test", "allow make test"}}}, []string{"make test: covered by make test"}},
		"three times":   {[]file{{rulereview.User, "", []string{"allow make test", "allow make test", "allow make test"}}}, []string{"make test: covered by make test", "make test: covered by make test"}},
		"a chain":       {[]file{{rulereview.User, "", []string{"allow make test all", "allow make test", "allow make"}}}, []string{"make test all: covered by make", "make test: covered by make"}},
		"one of a choice": {[]file{{rulereview.User, "", []string{"allow git push|pull", "allow git pull", "allow git pull|fetch"}}},
			[]string{"git pull: covered by git push|pull"}},
		"a yes to what was written":               {[]file{{rulereview.User, "", []string{"allow make"}}, {rulereview.Saved, "", []string{"allow make test"}}}, []string{"make test: covered by make"}},
		"what is kept lets less run than it says": {[]file{{rulereview.Saved, "", []string{"allow make test", "allow make test e2e"}}}, nil},
		"the other projects have it still":        {[]file{{rulereview.Saved, "", []string{"allow make test"}}, {rulereview.User, "", []string{"allow make test"}}}, []string{"make test: covered by make test"}},
		"the project's does not help elsewhere":   {[]file{{rulereview.Project, "", []string{"allow make"}}, {rulereview.User, "", []string{"allow make test"}}}, nil},
		"the user's is not there for others":      {[]file{{rulereview.User, "", []string{"allow make"}}, {rulereview.Project, "", []string{"allow make test"}}}, nil},
		"the machine's is for all of this user":   {[]file{{rulereview.Machine, "", []string{"allow make"}}, {rulereview.User, "", []string{"allow make test"}}, {rulereview.Saved, "", []string{"allow make lint"}}}, []string{"make test: covered by make", "make lint: covered by make"}},
		"the project may be elsewhere":            {[]file{{rulereview.Machine, "", []string{"allow make"}}, {rulereview.Project, "", []string{"allow make test"}}}, nil},
		"a folder in the project":                 {[]file{{rulereview.Project, "web", []string{"allow make"}}, {rulereview.Project, "", []string{"allow make test"}}, {rulereview.Saved, "", []string{"allow make lint"}}}, nil},
		"the folder around it":                    {[]file{{rulereview.Project, "", []string{"allow make"}}, {rulereview.Project, "web", []string{"allow make test"}}, {rulereview.Saved, "", []string{"allow make lint"}}}, []string{"make test: covered by make", "make lint: covered by make"}},

		"forbidden":                     {[]file{{rulereview.User, "", []string{"forbidden git push", "allow git push origin", "allow git"}}}, []string{"git push origin: stopped by git push"}},
		"asked about each time":         {[]file{{rulereview.User, "", []string{"prompt git push", "allow git push"}}}, []string{"git push: stopped by git push"}},
		"some of it only":               {[]file{{rulereview.User, "", []string{"forbidden git push --force", "allow git push", "forbidden git pull", "allow git pull|fetch"}}}, nil},
		"all of a choice, by two":       {[]file{{rulereview.User, "", []string{"forbidden git push", "prompt git pull", "allow git push|pull"}}}, []string{"git push|pull: stopped by git push"}},
		"who knows what it runs":        {[]file{{rulereview.User, "", []string{"forbidden git push", "allow xargs sh", "allow bash", "allow sh -c", "allow xargs git push"}}}, []string{"xargs git push: stopped by git push"}},
		"two that are stopped":          {[]file{{rulereview.User, "", []string{"forbidden git", "allow git push", "allow git push"}}}, []string{"git push: stopped by git", "git push: stopped by git"}},
		"it is none that covers":        {[]file{{rulereview.User, "", []string{"allow git push", "forbidden git push", "allow git push --tags"}}}, []string{"git push: stopped by git push", "git push --tags: stopped by git push"}},
		"the project's stops here only": {[]file{{rulereview.Project, "", []string{"forbidden git push"}}, {rulereview.User, "", []string{"allow git push"}}}, nil},

		"some of it has a say":            {[]file{{rulereview.Saved, "", []string{"allow npm test|publish", "allow make|rm a"}}}, nil},
		"somebody wrote in kcodex's file": {[]file{{rulereview.Saved, "", []string{"allow make test", "allow git push", "forbidden make ship", "allow npm"}}}, []string{"git push: no say", "make ship: no say", "npm: no say"}},
	} {
		w := world(t)
		v := review(t, w)
		for i, f := range c.files {
			v.Rules = append(v.Rules, scoped(t, fmt.Sprintf("%d.rules", i), reviewtest.RulesText(f.rules...), f.scope, filepath.Join(w.Root, f.below), w.Now)...)
		}
		if f := c.files[len(c.files)-1]; name == "the other projects have it still" { // they come in their order: what was written, and then what was kept
			v.Rules = []*rulereview.Rule{v.Rules[1], v.Rules[0]}
		} else if f.scope != rulereview.Saved && slices.ContainsFunc(c.files, func(f file) bool { return f.scope == rulereview.Saved }) {
			t.Fatalf("%s: what is kept comes last", name)
		}
		if got := takes(v.Sheet()); got != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, strings.Join(c.want, "\n"))
		}
	}
	// One that takes GIT for git lets run what the other knows nothing of; and if both do, that is no reason to say that
	// what forbids it lets it run.
	for _, both := range []bool{false, true} {
		v := review(t, world(t))
		v.Rules = scoped(t, "any.rules", reviewtest.RulesText("forbidden git push", "allow git push"), rulereview.User, "", v.Now)
		v.Rules[0].AnyCase, v.Rules[1].AnyCase = both, true
		if got := takes(v.Sheet()); got != "" {
			t.Errorf("in any letters, both %v: %s", both, got)
		}
	}
}

// TestTakeGone: a script that is not there. Where it may be is looked at first: in the project, where its
// command came up, where sessions worked.
func TestTakeGone(t *testing.T) {
	w := world(t)
	w.Write(filepath.Join(w.Root, "tools/check.sh"), "true\n")
	w.Write(filepath.Join(w.Root, "web/build.sh"), "true\n")
	w.Write(filepath.Join(w.Root, "api/seed.py"), "pass\n")
	w.Rules("allow bash tools/old.sh", "allow bash tools/check.sh|tools/none.sh", "allow bash tools/a.sh|tools/b.sh", "allow make docs", "allow ./gone --fast", "allow "+w.Root+"/tools/check.sh", "allow "+w.Root+"/tools/x.sh", "forbidden sh tools/none.sh")
	s := w.Open("")
	s.Run("sh tools/check.sh", reviewtest.FromNow)
	s.RunIn("web", "sh build.sh", reviewtest.FromNow)
	s.Run("cd web && bash build.sh", reviewtest.FromNow)
	s.End()
	s = w.Open("api")
	s.Run("python3 seed.py", reviewtest.FromNow)
	s.End()
	want := []string{"bash tools/old.sh: gone tools/old.sh", "bash tools/a.sh|tools/b.sh: gone tools/a.sh", "./gone --fast: gone ./gone", w.Root + "/tools/x.sh: gone " + w.Root + "/tools/x.sh"}
	if got := takes(review(t, w).Sheet()); got != strings.Join(want, "\n") {
		t.Errorf("%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
	must(t, os.Remove(filepath.Join(w.Root, "web/build.sh")))
	must(t, os.Remove(filepath.Join(w.Root, "api/seed.py")))
	w.Now = w.Now.Add(8 * 24 * time.Hour)
	got := review(t, w).Sheet()
	if !strings.Contains(takes(got), "\nsh build.sh: gone build.sh\nbash build.sh: gone build.sh") || !strings.HasSuffix(takes(got), "\npython3 seed.py: gone seed.py") {
		t.Errorf("%s", takes(got))
	}
	for _, k := range got.Take {
		if k.String() == "sh build.sh" && (k.Looked != 3 || k.Let != 0) { // the root, web, and api, where a session worked
			t.Errorf("%+v", k)
		}
	}

	// What cannot be told is there.
	v := review(t, w)
	v.Gone = func(string) bool { return false }
	if got := takes(v.Sheet()); got != "" {
		t.Errorf("nothing is gone, and %s", got)
	}
}

// TestTakeGoneLed: a script is looked for where the line had gone to by then, and if nobody can know where that was, nobody
// says that it is gone.
func TestTakeGoneLed(t *testing.T) {
	for line, gone := range map[string]bool{
		"./check.sh":           true,
		"cd web && ./check.sh": false,
		"cd web && cd .. && cd web && ./check.sh":               false,
		"cd web; ./check.sh":                                    false,
		"cd api || cd web; ./check.sh":                          false,
		"cd -- web && ./check.sh":                               false,
		"cd api && ./check.sh":                                  true,
		"(cd web && ./check.sh)":                                false,
		"(cd web && ./check.sh) > out.txt":                      false,
		"for i in 1 2; do cd web; ./check.sh; done":             false,
		"sh -c 'cd web && ./check.sh'":                          false,
		"pushd web && ./check.sh":                               false,
		"cd $APP && ./check.sh":                                 false,
		"cd \"$(git rev-parse --show-toplevel)\" && ./check.sh": false,
		"cd ~/shop && ./check.sh":                               false,
		"cd - && ./check.sh":                                    false,
		". ./env.sh && ./check.sh":                              false,
		"source env.sh; ./check.sh":                             false,
		"popd; ./check.sh":                                      false,
		"pushd +1; ./check.sh":                                  false,
		"eval $GO; ./check.sh":                                  false,
		"cd && ./check.sh":                                      false,
		"env -C web ./check.sh":                                 false,
	} {
		w := world(t)
		w.Write(filepath.Join(w.Root, "web/check.sh"), "true\n")
		w.Write(filepath.Join(w.Root, "api/go.mod"), "module api\n")
		w.Rules("allow ./check.sh")
		days(w, 3, func(s *reviewtest.Session) { s.Run(line, reviewtest.Yes) })
		w.Now = w.Now.Add(8 * 24 * time.Hour)
		if got := takes(review(t, w).Sheet()); (got == "./check.sh: gone ./check.sh") != gone || !gone && got != "" {
			t.Errorf("%s: %q", line, got)
		}
	}
	w := world(t)
	w.Write(filepath.Join(w.Root, "web/Check.sh"), "true\n")
	w.Rules("allow ./Check.sh")
	days(w, 1, func(s *reviewtest.Session) { s.Script("web", "./Check.sh") })
	w.Now = w.Now.Add(8 * 24 * time.Hour)
	if got := takes(review(t, w).Sheet()); got != "" {
		t.Errorf("in a script: %q", got)
	}
}

// TestTakeGoneLately: what was there a week ago may be there again tomorrow: somebody builds it.
func TestTakeGoneLately(t *testing.T) {
	w := world(t)
	w.Write(filepath.Join(w.Root, "dist/run.sh"), "true\n")
	w.Rules("allow ./dist/run.sh")
	s := w.Open("")
	s.Run("./dist/run.sh --now", "")
	s.Run("sh dist/run.sh", reviewtest.FromNow)
	s.End()
	must(t, os.Remove(filepath.Join(w.Root, "dist/run.sh")))
	for range 7 {
		if got := takes(review(t, w).Sheet()); got != "" {
			t.Errorf("on %s: %s", w.Now.Format(time.DateOnly), got)
		}
		w.Now = w.Now.Add(24 * time.Hour)
	}
	if got := takes(review(t, w).Sheet()); got != "./dist/run.sh: gone ./dist/run.sh\nsh dist/run.sh: gone dist/run.sh" {
		t.Errorf("after a week: %s", got)
	}
}

// TestTakeQuietNot: what came up came up, however it was written, and whoever let it run.
func TestTakeQuietNot(t *testing.T) {
	for line, quiet := range map[string]bool{
		"make docs": false, "make docs > out.txt": false, "make docs | tee $LOG": false, "FOO=1 make docs": false, "sudo make docs": false, "sh -c 'make docs'": false,
		"for i in 1 2; do make docs; done": false, "make docs $ARGS": false, "make docs deploy": false, "x=$(make docs)": false, "if true; then make docs; fi": false, "cd web && make docs; echo $?": false,
		"make $WHAT": true, "echo 'make docs'": true, "make doc > out.txt": true, "$DO docs": true, "git commit -m \"make docs $x\"": true,
	} {
		w := world(t)
		s := w.Open("")
		s.Run("make docs", reviewtest.FromNow)
		s.End()
		days(w, 40, func(s *reviewtest.Session) { s.Run(line, reviewtest.Yes) })
		if got := takes(review(t, w).Sheet()); (got == "make docs: quiet") != quiet || !quiet && got != "" {
			t.Errorf("%s: %q", line, got)
		}
	}
	// What only looks runs by no rule, and comes up all the same.
	w := world(t)
	w.Rules("allow git status", "allow ls -l")
	days(w, 40, func(s *reviewtest.Session) { s.Run("git status", "") })
	if got := takes(review(t, w).Sheet()); got != "ls -l: quiet" {
		t.Errorf("git status is there each day, and %q", got)
	}
}

// TestTakeQuiet: what has not come up for a month, and in ten sessions. To come up is not to have run by the
// rule: somebody may have said yes to it, for another part of the line.
func TestTakeQuiet(t *testing.T) {
	w := world(t)
	s := w.Open("")
	s.Run("make test", reviewtest.FromNow)
	s.Run("make lint", reviewtest.FromNow)
	s.Run("make docs", reviewtest.FromNow)
	s.End()
	quiet := func() string { return takes(review(t, w).Sheet()) }
	days(w, 29, func(s *reviewtest.Session) {
		s.Run("make test", "")
		s.Run("make lint && rm -rf dist", reviewtest.Yes)
	})
	if got := quiet(); got != "" {
		t.Errorf("after 29 days: %s", got)
	}
	days(w, 1, nil)
	if got := quiet(); got != "make docs: quiet" {
		t.Errorf("after 30 days: %s", got)
	}
	for _, k := range review(t, w).Sheet().Take {
		if k.Sessions != 30 || !k.Up.Equal(day1.Add(3*7*time.Second+3*3*time.Second)) || k.Let != 0 || k.Why.Changes() != true {
			t.Errorf("%+v", k)
		}
	}
	// It came up again, in a question that was said no to.
	days(w, 1, func(s *reviewtest.Session) { s.Run("make docs && git push", reviewtest.No) })
	if got := quiet(); got != "" {
		t.Errorf("it just came up: %s", got)
	}
	// Two months off: nothing came up, for nobody worked.
	w.Now = w.Now.Add(60 * 24 * time.Hour)
	days(w, 7, nil)
	if got := quiet(); got != "" {
		t.Errorf("there were only 9 sessions: %s", got)
	}
	// Where nobody was asked, nobody wrote down who let it run: but it came up.
	y := w.Open("")
	y.Yolo = true
	y.Run("cd web; make test", "")
	y.End()
	if got := quiet(); got != "make lint: quiet" {
		t.Errorf("after 10: %s", got)
	}
	// One of the user's own is for all of their projects, and the sessions of all of them count.
	w.Rules("allow go vet")
	other := filepath.Join(filepath.Dir(w.Root), "blog")
	for i := range 40 {
		w.Now = w.Now.Add(24 * time.Hour)
		s := w.OpenAt(other)
		if i == 0 {
			s.Run("go vet ./...", "")
		}
		s.End()
	}
	if got := takes(review(t, w).Sheet()); !strings.HasPrefix(got, "go vet: quiet\n") {
		t.Errorf("%s", got)
	}
	s = w.OpenAt(other)
	s.Run("go vet ./...", "")
	s.End()
	if got := takes(review(t, w).Sheet()); strings.Contains(got, "go vet") {
		t.Errorf("it came up in the other project: %s", got)
	}
	// What was kept here is for here, and what comes up there is nothing to it.
	w.Rules("allow git status")
	for range 31 {
		w.Now = w.Now.Add(24 * time.Hour)
		s := w.OpenAt(other)
		s.Run("make docs", reviewtest.Yes)
		s.End()
		s = w.Open("")
		s.Run("make test", "")
		s.Run("make lint && git status", "")
		s.End()
	}
	if got := takes(review(t, w).Sheet()); got != "make docs: quiet" {
		t.Errorf("make docs is for the other project only: %s", got)
	}
	// A rule that forbids is there for what does not come up; and one that others go by, nobody here knows of.
	w.Rules("forbidden git push", "prompt npm publish")
	w.Now = w.Now.Add(60 * 24 * time.Hour)
	days(w, 20, nil)
	theirs := scoped(t, "x.rules", reviewtest.RulesText("allow make all"), rulereview.Project, w.Root, day1)
	theirs = append(theirs, scoped(t, "y.rules", reviewtest.RulesText("allow make fmt"), rulereview.Machine, "", day1)...)
	if got := takes(review(t, w, theirs...).Sheet()); got != "make test: quiet\nmake lint: quiet\nmake docs: quiet" {
		t.Errorf("%s", got)
	}
}

// TestTakeWide: what stands in the place of a rule that says too much, and what would be asked about then.
func TestTakeWide(t *testing.T) {
	w := world(t)
	w.Write(filepath.Join(w.Root, "tools/db.py"), "pass\n")
	s := w.Open("")
	s.Run("npm unpublish shop-web@1.2.0", reviewtest.No)
	s.Run("npm run wipe", reviewtest.No)
	s.End()
	w.Rules("allow npm", "allow make", "allow go test", "allow go vet ./cart", "allow python3 -c", "allow terraform", "allow rm", "allow docker")
	days(w, 3, func(s *reviewtest.Session) {
		s.Run("npm run build", "")
		s.Run("npm run build -- --watch && npm test", "")
		s.Run("go test ./...", "")
		s.Run("go vet ./cart", "") // the rule says more than one that kcodex would keep, and not less
		s.Run("python3 -c 'print(1)'", "")
		s.Run("terraform plan", "")
		s.Run("rm -rf dist", "")
		s.Run("docker run --rm shop", "")
	})
	days(w, 1, func(s *reviewtest.Session) { s.Run("npm publish --tag next", "") })
	v := review(t, w)
	sheet := v.Sheet()
	want := `npm: wide +npm run build*3 +npm run build -- --watch*3 +npm test*3 -npm publish*1 !npm unpublish shop-web@1.2.0 !npm run wipe
docker: wide -docker run*3`
	if got := takes(sheet); got != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
	k := sheet.Take[0]
	if k.Let != 10 || !k.Last.Equal(w.Now) || !k.Besides[0].Last.Equal(w.Now) {
		t.Errorf("%+v", k)
	}

	// With the narrow ones in its place the same commands are asked about only where it says so: npm publish,
	// and the two that the user said no to.
	then := slices.Clone(v.Rules[1:])
	for _, i := range k.Instead {
		then = append(then, &rulereview.Rule{Rule: remember.Rule(i.Words), Scope: rulereview.User})
	}
	if q := v.Again(v.Rules, then); q.More != 3 || q.Fewer != 0 {
		t.Errorf("%+v", q)
	}
}
