package main

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 110: kcodex sessions approvals says who let what run in a session: what
// was asked about, what was said to it, by whom, and after how long.

// textChars is how much of a command is on its line.
const textChars = 160

// runSessionsApprovals runs "kcodex sessions approvals".
func runSessionsApprovals(store *threadstore.Local, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sessions approvals", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, sessionsUsage) }
	full := fs.Bool("full", false, "all of each command and patch")
	each := fs.Bool("all", false, "the commands that ran without a question too")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	id, title, err := resolveSession(store, fs.Arg(0), []bool{false})
	if err == nil && id == "" {
		err = fmt.Errorf("sessions approvals: no session is %q: kcodex sessions list has them; an archived one, unarchive first", fs.Arg(0))
	}
	var saved *rollout.Saved
	if err == nil {
		saved, err = store.Load(id)
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	fmt.Fprintln(stdout, strings.TrimSpace("session "+id+"  "+title))
	all, looks, ruled := rollout.Approvals(saved.Lines), 0, 0
	if !*each { // Lesson 111: they would bury what somebody did say yes to
		n := len(all)
		all = slices.DeleteFunc(all, func(a rollout.Approval) bool { return a.By == approval.ByReadOnly })
		looks, n = n-len(all), len(all)
		all = slices.DeleteFunc(all, func(a rollout.Approval) bool { return a.By == approval.ByRule && a.Decision.Allows() }) // Lesson 115
		ruled = n - len(all)
	}
	if len(all) == 0 {
		fmt.Fprintln(stdout, "nobody was asked about anything")
	}
	for _, a := range all {
		printApproval(stdout, a, *full)
	}
	if looks > 0 {
		fmt.Fprintf(stdout, "\n%s ran without asking, for all they do is look: -all lists them\n", plural(looks, "command"))
	}
	if ruled > 0 {
		fmt.Fprintf(stdout, "\n%s ran without asking, for your rules allow it: -all lists them\n", plural(ruled, "command"))
	}
	return 0
}

// printApproval prints a, its text on one line, or, with full, as it was shown.
func printApproval(w io.Writer, a rollout.Approval, full bool) {
	at := a.Asked
	if at.IsZero() {
		at = a.Decided
	}
	r := a.Request
	turn := "turn " + a.TurnID
	if a.Dropped {
		turn += " (rolled back)"
	}
	fmt.Fprintf(w, "\n%s  %s  %s\n", at.Local().Format("2006-01-02 15:04:05"), turn, whatWasSaid(a))
	if full {
		(&execPrinter{w: w}).boxed(strings.TrimSuffix(r.Shown(), "\n"), 0, false)
	} else {
		text := inLine(r.Text)
		fmt.Fprint(w, "  ", clip(text, textChars))
		if n := len([]rune(text)) - textChars; n > 0 {
			fmt.Fprintf(w, " (%d more: -full)", n)
		}
		fmt.Fprintln(w)
	}
	where := inLine(r.Tool)
	if r.Into != "" {
		where += ", to " + inLine(r.Into)
	}
	if r.Dir != "" {
		where += ", in " + inLine(r.Dir)
	}
	if r.Script != "" {
		where += ", by a script"
	}
	fmt.Fprintln(w, "  "+where)
	var b strings.Builder                   // Lesson 114
	(&execPrinter{w: &b}).rulesSay(r, full) // Lesson 115
	(&execPrinter{w: &b}).origins(r, full)
	(&execPrinter{w: &b}).shut(r)
	for l := range strings.Lines(b.String()) {
		fmt.Fprint(w, "  ", l)
	}
}

// whatWasSaid is what became of a.
func whatWasSaid(a rollout.Approval) string {
	if a.Decided.IsZero() {
		return "not decided, and not run: kcodex was gone before anybody answered"
	}
	after := ""
	if !a.Asked.IsZero() || a.After > 0 {
		after = " after " + a.After.Round(time.Second).String()
	}
	var said string
	switch a.By {
	case approval.BySession:
		return "yes: the user had agreed to it before"
	case approval.ByReadOnly:
		return "nobody was asked: it only looks" + besides(a.Request.With)
	case approval.ByRule:
		if a.Decision.Allows() {
			return "nobody was asked: a rule allows it" + besides(a.Request.With)
		}
		return "no: a rule forbids it"
	case approval.ByPermissions: // Lesson 118
		return "no: the permissions do not let it"
	case approval.ByPolicy:
		return "no: the approval policy was never"
	case approval.ByNobody:
		return "no: nobody was there to ask" + after
	case approval.ByTimeout:
		return "no: nobody answered" + after
	case approval.ByStop:
		return "not decided, and not run: the turn was stopped" + after
	default:
		said = map[approval.Decision]string{approval.Approved: "yes", approval.ApprovedForSession: "yes, and each time", approval.ApprovedFromNowOn: "yes, and from now on",
			approval.Denied: "no", approval.Abort: "no, and stop"}[a.Decision] + ", said the user" + after
	}
	if a.Note != "" {
		said += ": " + inLine(a.Note)
	}
	if a.Kept != "" { // Lesson 116
		said += ", kept in " + inLine(a.Kept)
	}
	return said
}

// besides says what a command gets in its environment that is not in its words, and nobody was
// shown: with is approval.Request.With. git's settings read as such. Lesson 112.
func besides(with []string) string {
	value := map[string]string{}
	for _, v := range with {
		name, v, _ := strings.Cut(v, "=")
		value[name] = v
	}
	var all []string
	for _, v := range with {
		name, v, _ := strings.Cut(v, "=")
		if n, ok := strings.CutPrefix(name, "GIT_CONFIG_KEY_"); ok {
			all = append(all, v+"="+value["GIT_CONFIG_VALUE_"+n])
		} else if !strings.HasPrefix(name, "GIT_CONFIG_") {
			all = append(all, name+"="+v)
		}
	}
	if len(all) == 0 {
		return ""
	}
	return ", with " + inLine(strings.Join(all, " "))
}
