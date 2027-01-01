package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/rulereview"
	"github.com/programming-pupil/kernel-codex/shellenv"
)

// Lesson 117: the rules, gone through once in a while. kcodex lays out what each let run and what would be
// without it; what becomes of it the user says, one by one. It changes its own file only, and
// only for who sits at a terminal: a model that could run this would write itself a pass.

// runExecPolicyReview prints the sheet, and with -fix asks about what of it kcodex can do itself.
func runExecPolicyReview(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("execpolicy review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, execPolicyUsage) }
	fix := fs.Bool("fix", false, "ask about each, and do what you say yes to")
	undo := fs.Bool("undo", false, "take the last -fix back")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || *fix && *undo {
		fmt.Fprint(stderr, execPolicyUsage)
		return 2
	}
	refused := ""
	switch {
	case !*fix && !*undo:
	case os.Getenv(shellenv.ThreadID) != "":
		refused = "this runs in a session: what may run there without a question, no command of it says. Run it yourself"
	case *fix && (!isTerminal(stdin) || !isTerminal(stderr) || !isTerminal(stdout)):
		refused = "there is no terminal to ask you on"
	}
	if refused != "" && *undo {
		fmt.Fprintln(stderr, "kcodex:", refused)
		return 1
	}
	r, code := openReview(stderr)
	if r == nil {
		return code
	}
	if *undo {
		return r.undo(stdout, stderr)
	}
	r.print(stdout, *fix && refused == "")
	if !*fix {
		return 0
	}
	if refused != "" {
		fmt.Fprintf(stderr, "kcodex: nothing was changed: %s\n", refused)
		return 1
	}
	return r.fix(stdout, stderr)
}

// ruleReview is what runExecPolicyReview has in hand.
type ruleReview struct {
	*rulereview.Review
	sheet *rulereview.Sheet
	saved *remember.File
	past  *rulereview.Past
	cwd   string
}

// openReview reads the rules and the sessions. nil: it said on stderr why not, and code is what to exit with.
func openReview(stderr io.Writer) (r *ruleReview, code int) {
	r, err := readReview(stderr, nil)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return nil, 1
	}
	return r, 0
}

var errUntrusted = errors.New("the config says that this project is untrusted: nothing that you say yes to here is kept, and nothing that was is gone by")

// readReview reads the rules, as a session would that starts now, and what the sessions say, unless past has
// that already.
func readReview(stderr io.Writer, past *rulereview.Past) (*ruleReview, error) {
	stack, _, err := loadConfig(configFlags{}, stderr)
	if err != nil {
		return nil, err
	}
	said, err := commandRules(stack, stderr)
	if err != nil {
		return nil, err
	}
	if said.Saved == nil {
		return nil, errUntrusted
	}
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return nil, err
	}
	rules, err := rulesOf(said)
	if err != nil {
		return nil, err
	}
	if past == nil {
		if past, err = rulereview.Read(filepath.Join(home, rollout.SubDir)); err != nil {
			return nil, err
		}
	}
	root := stack.Project.Root
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	cwd, _ := os.Getwd() // "": whole paths
	return &ruleReview{saved: said.Saved, past: past, cwd: cwd, Review: &rulereview.Review{Rules: rules, Paths: said.Policy.Paths, Past: past,
		Root: root, Here: stack.Project.Has, Table: remember.Known, Home: home, Now: reviewNow()}}, nil
}

// reviewNow is time.Now: a test has its own.
var reviewNow = time.Now

// rulesOf are all the rules in force, each with whose it is, and since when it is there.
func rulesOf(said config.CommandRules) (all []*rulereview.Rule, err error) {
	from, written := map[string]config.RulesFile{}, map[string]time.Time{}
	for _, f := range said.From {
		from[f.Path] = f
		if fi, err := os.Stat(f.Path); err == nil {
			written[f.Path] = fi.ModTime()
		}
	}
	for _, r := range said.Policy.Rules {
		one := &rulereview.Rule{Rule: r, Scope: rulereview.Machine, Since: written[r.File]}
		switch from[r.File].Kind {
		case config.User:
			one.Scope = rulereview.User
		case config.Project:
			one.Scope = rulereview.Project
			one.Below = filepath.Dir(filepath.Dir(filepath.Dir(r.File))) // of .kcodex/rules/x.rules
			if real, err := filepath.EvalSymlinks(one.Below); err == nil {
				one.Below = real
			}
		}
		all = append(all, one)
	}
	kept, err := remember.List(said.Saved.Path())
	for _, k := range kept {
		one := &rulereview.Rule{Rule: k.Rule, Scope: rulereview.Saved, Since: written[k.File], Kept: k.Ours}
		if day, ok := k.Since(); ok {
			one.Since = day
		}
		all = append(all, one)
	}
	return all, err
}

// print prints the sheet. asks: what kcodex can do itself is left out, for the user is asked about it
// next.
func (r *ruleReview) print(w io.Writer, asks bool) {
	s := r.Sheet()
	r.sheet = s
	fmt.Fprintf(w, "%s to let commands run here without a question. ", plural(s.Rules, "rule"))
	if s.Sessions == 0 {
		fmt.Fprintln(w, "No session of this project is left to look back at.")
	} else {
		fmt.Fprintf(w, "To look back at, %s of this project are left, the first of %s.\n", plural(s.Sessions, "session"), day(s.First))
		fmt.Fprintln(w, "Not seen in them is not the same as not used: nobody can know what was in those you deleted, or on another computer.")
	}
	if s.Silent > 0 {
		fmt.Fprintf(w, "%s ran commands and did not write down who let them: -yolo does not.\n", plural(s.Silent, "session"))
	}
	if n := len(r.past.Unread); n > 0 {
		fmt.Fprintf(w, "%s could not be read: %s\n", plural(n, "file"), shortPath(r.past.Unread[0], r.cwd)+more(n-1))
	}
	if r.past.Skipped > 0 {
		fmt.Fprintf(w, "%s in them could not be read.\n", plural(r.past.Skipped, "line"))
	}
	part := func(title string, takes []*rulereview.Take) {
		if len(takes) > 0 {
			fmt.Fprintln(w, "\n"+title)
		}
		for _, t := range takes {
			r.take(w, t)
		}
	}
	pick := func(ok func(t *rulereview.Take) bool) (ts []*rulereview.Take) {
		for _, t := range s.Take {
			if ok(t) && (!asks || !t.Kept) {
				ts = append(ts, t)
			}
		}
		return ts
	}
	part("TAKE OUT, and nothing changes", pick(func(t *rulereview.Take) bool { return !t.Why.Changes() }))
	part("TAKE OUT", pick(func(t *rulereview.Take) bool { return t.Why == rulereview.Gone || t.Why == rulereview.Quiet }))
	part("SAY LESS", pick(func(t *rulereview.Take) bool { return t.Why == rulereview.Wide }))
	if len(s.Add) > 0 && !asks {
		fmt.Fprintln(w, "\nSAY YES FROM NOW ON")
		for _, a := range s.Add {
			r.add(w, a)
		}
	}
	if len(s.Not) > 0 {
		fmt.Fprintln(w, "\nYOU SAID YES TO THESE, TOO, AND THERE IS NO RULE TO HAVE")
		for _, n := range s.Not {
			r.not(w, n)
		}
	}
	if len(s.Take)+len(s.Add) == 0 {
		fmt.Fprintln(w, "\nThere is nothing to take out, and nothing to add.")
		return
	}
	if asks {
		return
	}
	var gone []*rulereview.Take
	for _, t := range s.Take {
		if t.Kept {
			gone = append(gone, t)
		}
	}
	if len(gone)+len(s.Add) > 0 {
		r.questions(w, "With the "+plural(len(gone)+len(s.Add), "change")+" that kcodex can make itself", r.Again(r.Rules, r.after(gone, s.Add)))
		fmt.Fprintln(w, "Nothing was changed. kcodex execpolicy review -fix asks you about each.")
	}
	if len(s.Take) > len(gone) {
		fmt.Fprintln(w, "What somebody wrote only an editor changes: where it is stands next to it.")
	}
}

// after are the rules as they would be.
func (r *ruleReview) after(gone []*rulereview.Take, adds []*rulereview.Add) []*rulereview.Rule {
	all := slices.DeleteFunc(slices.Clone(r.Rules), func(one *rulereview.Rule) bool {
		return slices.ContainsFunc(gone, func(t *rulereview.Take) bool { return t.Rule == one })
	})
	for _, a := range adds {
		all = append(all, &rulereview.Rule{Rule: remember.Rule(a.Words), Scope: rulereview.Saved, Since: r.Now, Kept: true})
	}
	return all
}

// questions says what a change does.
func (r *ruleReview) questions(w io.Writer, with string, q rulereview.Questions) {
	fmt.Fprintf(w, "\n%s, had the same commands come again: %d questions, and not %d (%d fewer, %d more).\n", with, q.Now-q.Fewer+q.More, q.Now, q.Fewer, q.More)
}

func day(t time.Time) string { return t.Local().Format(time.DateOnly) }

func more(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(", and %d more", n)
}

// take prints a rule that could go, with what there is to say of it.
func (r *ruleReview) take(w io.Writer, t *rulereview.Take) {
	fmt.Fprintf(w, "  %s  %s\n", veiled(t.String()), shortPath(t.At(), r.cwd))
	say := func(format string, args ...any) { fmt.Fprintf(w, "      "+format+"\n", args...) }
	let := "in those sessions it let nothing run"
	if t.Let > 0 {
		let = fmt.Sprintf("it let %s run, the last on %s", plural(t.Let, "command"), day(t.Last))
	}
	switch t.Why {
	case rulereview.Stopped:
		does := "forbids"
		if t.By.Decision == execpolicy.Prompt {
			does = "has you asked about"
		}
		say("%s %s %s, and the strictest counts", shortPath(t.By.At(), r.cwd), does, veiled(t.By.String()))
	case rulereview.Covered:
		say("%s lets %s run, and comes first", shortPath(t.By.At(), r.cwd), veiled(t.By.String()))
	case rulereview.NoSay:
		switch {
		case t.Decision != execpolicy.Allow:
			say("%s", noSay(t.Decision))
		case t.Kept:
			say("kcodex has no such rule any more, and does not go by it")
		default:
			say("somebody wrote it there, and it does not let all of that run: put it in default.rules, in the folder above")
		}
	case rulereview.Gone:
		say("there is no %s, in %s: whoever puts one there has it run, and nobody is asked", veiled(t.File), looked(t.Looked))
		say("%s", let)
	case rulereview.Quiet:
		since := "since " + day(t.Up)
		if t.Up.IsZero() && t.Kept {
			since = "since you said yes to it, on " + day(t.Since)
		} else if t.Up.IsZero() {
			since = "since that file was last changed, on " + day(t.Since)
		}
		say("nothing like it came up %s, in %s. If it does, you are asked", since, plural(t.Sessions, "session"))
		say("%s", let)
	case rulereview.Wide:
		r.wide(say, t)
	}
	if t.By != nil { // that one may be somebody else's to take out
		say("as long as that one is there, nothing changes without this one")
	} else if !t.Why.Changes() {
		say("without it nothing changes")
	} else if t.Scope == rulereview.Project || t.Scope == rulereview.Machine {
		say("others go by this file, too, and what they use it for is not to be seen here")
	}
}

func looked(n int) string {
	if n == 1 {
		return "the project's folder"
	}
	return fmt.Sprintf("none of the %d folders where there was work", n)
}

func (r *ruleReview) wide(say func(string, ...any), t *rulereview.Take) {
	sum := func(all []rulereview.Instead) (n int) {
		for _, i := range all {
			n += i.Let
		}
		return n
	}
	some, others := sum(t.Instead), sum(t.Besides)
	if some == 0 {
		say("it let %s run, the last on %s, and for none of them is there a rule to have:", plural(others, "command"), day(t.Last))
	} else {
		say("it let %s run, the last on %s. These let %s run, and little else:", plural(some+others, "command"), day(t.Last), allOr(some, others))
	}
	for _, i := range t.Instead {
		say("  %s  # %d, the last on %s", remember.Text(i.Words), i.Let, day(i.Last))
	}
	for _, i := range t.Besides {
		say("you are asked about %s then, which it let run %s, the last on %s", veiled(execpolicy.Words(i.Words)), times(i.Let), day(i.Last))
	}
	for i, l := range t.Nos {
		if i == 3 {
			say("… and %d more that you said no to", len(t.Nos)-i)
			break
		}
		say("it lets this run, too, and on %s you said no to it: %s", day(l.At), command(l))
	}
}

func allOr(some, others int) string {
	if others == 0 {
		return "all of them"
	}
	return fmt.Sprintf("%d of them", some)
}

func times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return fmt.Sprintf("%d times", n)
}

// command is the command of l.
func command(l rulereview.Line) string {
	return clip(veiled(l.Request.Text), textChars)
}

func (r *ruleReview) yes(y rulereview.Yes) string {
	return fmt.Sprintf("you said yes to it %s, in %s, the last on %s", times(y.Times), plural(y.Sessions, "session"), day(y.Last))
}

// add prints a rule worth having.
func (r *ruleReview) add(w io.Writer, a *rulereview.Add) {
	fewer := plural(a.Fewer, "question") + " fewer"
	if a.Alone == 0 && a.Fewer > 0 {
		fewer += ", but only together with others of these"
	} else if a.Alone < a.Fewer {
		fewer += fmt.Sprintf(", %d of them only together with others of these", a.Fewer-a.Alone)
	}
	fmt.Fprintf(w, "  %s\n      %s: %s\n", veiled(execpolicy.Words(a.Words)), r.yes(a.Yes), fewer)
	if a.As != "" {
		fmt.Fprintf(w, "      it lets this run, too: %s\n", veiled(a.As))
	}
	if a.Not != "" {
		fmt.Fprintf(w, "      you are still asked about: %s\n", veiled(a.Not))
	}
	for i, l := range a.Besides {
		if i == 3 {
			fmt.Fprintf(w, "      … and %d more that you never said yes to\n", len(a.Besides)-i)
			break
		}
		fmt.Fprintf(w, "      and this, which came up on %s, and you never said yes to it: %s\n", day(l.At), command(l))
	}
}

// not prints what there is no rule to have for.
func (r *ruleReview) not(w io.Writer, n *rulereview.Not) {
	fmt.Fprintf(w, "  %s\n      %s\n      %s\n", veiled(n.What), r.yes(n.Yes), veiled(n.Why))
	if n.No != nil {
		note := ""
		if n.No.Note != "" {
			note = " (" + clip(veiled(n.No.Note), whyChars) + ")"
		}
		fmt.Fprintf(w, "      on %s: %s%s\n", day(n.No.At), command(*n.No), note)
		if n.Since > 0 {
			fmt.Fprintf(w, "      since then you said yes to it %s: if you think otherwise by now, write that rule yourself, in default.rules\n", times(n.Since))
		}
	}
}

// noSay is what is wrong with a rule that forbids, or has the user asked, in the file that is kcodex's: who wrote it there
// thinks that it is in force.
func noSay(d execpolicy.Decision) string {
	return fmt.Sprintf("it says %s, and nothing in this file is: put it in default.rules, in the folder above", d)
}

// reviewHint is the line below the rules that says that one can go through them; "": they are few, and new.
// That is all there is of a reminder: who looks at the list has rules on their mind, and nobody else is
// bothered.
func reviewHint(kept []remember.Kept, now time.Time) string {
	var oldest time.Time
	for _, k := range kept {
		if day, ok := k.Since(); ok && (oldest.IsZero() || day.Before(oldest)) {
			oldest = day
		}
	}
	if oldest.IsZero() || now.Sub(oldest) < 30*24*time.Hour {
		return ""
	}
	return fmt.Sprintf("The oldest of them is of %s. What they let run since, and which could go: kcodex execpolicy review", oldest.Format(time.DateOnly))
}
