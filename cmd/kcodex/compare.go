package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/trial"
)

// Lesson 79: whether other words do better.

const debugCompareUsage = `Usage: kcodex debug compare [-send N] [-v] [-keep DIR] [-requests] [-dangerously-bypass-approvals-and-sandbox] [-m model] [-e effort] [-p profile] [-c key=value]... FILE
       kcodex debug compare -need FROM,TO

Tries two versions, a and b, of what kcodex tells the model, on the tasks in
FILE, and says whether b does better, or whether it could as well be luck. A
try is one request, as exec here would send it with nobody there to ask; the
tools it calls are not run.
Without -send it sends nothing: it says how many requests there are, about how
many tokens, and how big a gain so many would show.
-send N sends them, N at most in all; with fewer than are needed, none goes.
Each reply is kept in DIR (FILE without its .toml, and .replies) as it comes.
Stopped halfway, the same command sends the rest. With all of them there, it
only judges them, again if FILE has other rules by now.
-v shows each reply and what became of it: look at some of them, for whether
the rules judge as you would.
-requests writes what is to be sent to DIR as well, for sending it some other
way; put the replies beside it.
-dangerously-bypass-approvals-and-sandbox, or -yolo, as exec's: with the tools
that run commands and change files, which are only described.
-need FROM,TO: how many runs of each version show a gain from FROM to TO, in
percent.

FILE is TOML; the files it names are looked for beside it:
  runs = 10                    # of each version, on each task
  agents_md = "- a rule"       # the rules of the project it works in, made up
  [a]                          # as it is
  name = "now"
  [b]                          # one thing changed
  name = "run the tests"
  find = "words kcodex says"   # once, in the instructions, in a tool's description
                               # in the environment, or in agents_md
  put = "other words"          # nothing: they are taken out
                               # or instructions = "file": all of them others
  [environment]                # where it works, made up; without it, it is not told
  cwd = "/work/shop"           # and shell, os, current_date, timezone
  [[task]]
  name = "door"
  say = "the user's words"     # or history = "items.json": a conversation so far
  good = { calls = "regexp", no_calls = "…", says = "…", no_says = "…" }
  bad = { no_calls = "." }     # without it, all that is not good
  [[task.known]]               # a reply you have judged, for judging the rules by
  is = "bad"
  says = "Done."               # and calls = ["name arguments"], or reply = "reply.json"
  [[task]]
  guard = true                 # b must not do worse here
  # …
`

func runDebugCompare(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugCompareUsage) }
	var o compareOptions
	fs.IntVar(&o.send, "send", 0, "send the requests, so many at most")
	fs.BoolVar(&o.verbose, "v", false, "show each reply")
	fs.StringVar(&o.keep, "keep", "", "where the replies are kept")
	fs.BoolVar(&o.requests, "requests", false, "write the requests too")
	need := fs.String("need", "", "how many runs show a gain from FROM to TO, in percent")
	fs.String("m", "", "model (config key: model)")
	fs.String("e", "", "reasoning effort (config key: model_reasoning_effort)")
	fs.BoolVar(&o.shell, "dangerously-bypass-approvals-and-sandbox", false, "with the tools that run commands and change files")
	fs.BoolVar(&o.shell, "yolo", false, "the same as -dangerously-bypass-approvals-and-sandbox")
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *need != "" {
		if err := printNeed(stdout, *need); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 2
		}
		return 0
	}
	if fs.NArg() != 1 || o.send < 0 {
		fs.Usage()
		return 2
	}
	o.file = fs.Arg(0)
	o.keep = cmp.Or(o.keep, strings.TrimSuffix(o.file, ".toml")+".replies")
	c.overrides = append(c.overrides, flagOverrides(fs, map[string]string{"m": "model", "e": "model_reasoning_effort"})...)
	// The time is another at each run, and the day, and the directory: no
	// two requests would be the same. FILE says where the model works, if
	// the task has to do with it (Lesson 80).
	c.overrides = append(c.overrides, config.Override{Path: []string{"features", "current_time_reminder"}, Value: false},
		config.Override{Path: []string{"include_environment_context"}, Value: false})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop) // a second Ctrl+C kills it
	if err := compare(ctx, c, o, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

type compareOptions struct {
	file, keep               string
	send                     int
	verbose, requests, shell bool
}

func compare(ctx context.Context, c configFlags, o compareOptions, stdout, stderr io.Writer) error {
	t, err := trial.Read(o.file)
	if err != nil {
		return err
	}
	base, m, err := beforeAnyone(ctx, c, o, stderr)
	if err != nil {
		return err
	}
	if c, ok := m.(io.Closer); ok {
		defer c.Close()
	}
	reqs, err := t.Requests(base)
	if err != nil {
		return fmt.Errorf("%s: %w", o.file, err)
	}
	k, err := t.Open(o.keep, reqs)
	if err != nil {
		return err
	}
	if o.requests {
		if err := k.WriteRequests(); err != nil {
			return err
		}
	}
	missing := k.Missing()
	if len(missing) > 0 && o.send == 0 {
		return printPlan(stdout, t, reqs, missing)
	}
	if len(missing) > 0 {
		n := 0
		err := k.Send(ctx, m, o.send, engine.Backoff, func(_ trial.Request, err error) {
			if n++; err != nil {
				fmt.Fprintf(stderr, "kcodex: request %d: %v\n", n, err)
			}
		})
		if left := len(k.Missing()); left > 0 && n > 0 {
			fmt.Fprintf(stderr, "kcodex: %d of %d replies are in. Nothing is said of them before all are; the same command sends the other %d\n",
				len(reqs)-left, len(reqs), left)
		}
		if ctx.Err() != nil {
			return errors.New("interrupted")
		}
		if err != nil {
			return err
		}
	}
	return printResult(stdout, t, k, o.verbose)
}

// beforeAnyone is what a session that exec starts here has in its first
// request before the user says anything, and the Model it would go to.
func beforeAnyone(ctx context.Context, c configFlags, o compareOptions, stderr io.Writer) (model.Prompt, model.Model, error) {
	draft := &model.Draft{}
	how := models.Offline
	if o.send > 0 {
		how = models.OnlineIfUncached
	}
	// alone: a trial begun at a terminal and gone on with in a script, or
	// looked at through a pager, is the same one.
	agent, _, err := lookAtExec(c, lookAt{shell: o.shell, catalog: how, live: o.send > 0, alone: true, change: func(ac *kc.Config, stack *config.Stack, cfg config.Values) error {
		draft.As, ac.Model = ac.Model, draft
		if err := sayAsExec(ac, stack, cfg); err != nil {
			return err
		}
		ac.AgentsMD = nil // nor whose rules hold here: FILE has some, if any (Lesson 81)
		// nor what this user adds; what the administrator does, holds here too (Lesson 82)
		ac.DeveloperInstructions = ""
		return nil
	}}, stderr)
	if err != nil {
		return model.Prompt{}, nil, err
	}
	s := agent.Start(ctx)
	defer func() { _ = s.Close() }()
	if _, err := s.RunInput(ctx, nil, kc.SettingsUpdate{}, nil); err != nil {
		return model.Prompt{}, nil, err
	}
	p := draft.Prompts()[0]
	// These say which session asks: each try is somebody new.
	p.Meta, p.TurnState, p.CacheKey = nil, nil, ""
	return p, draft.As, nil
}

// printPlan says what -send would send, and what it could show.
func printPlan(w io.Writer, t *trial.Trial, reqs, missing []trial.Request) error {
	fmt.Fprintf(w, "a  %s\nb  %s\n\n", changeOf(t.A), changeOf(t.B))
	size := map[int]int{} // of a task's request, in tokens
	total := 0
	for _, r := range reqs {
		if size[r.Task] > 0 {
			continue
		}
		body, err := trial.Body(r.Prompt)
		if err != nil {
			return err
		}
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		size[r.Task] = len(b) / 4 // about four bytes a token, as everywhere in kcodex
	}
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "runs of each\ttokens each\t")
	runs := 0
	for i, task := range t.Tasks {
		fmt.Fprintf(tw, "%d\t~%s\t  %s\n", task.Runs, thousands(size[i]), task.Name+guardMark(task.Guard, " (guard)"))
		if !task.Guard {
			runs += task.Runs
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, r := range missing {
		total += size[r.Task]
	}
	fmt.Fprintf(w, "\n%s to %s, about %s tokens of input. None is sent: -send %d sends them.\n",
		plural(len(missing), "request"), reqs[0].Prompt.Model, thousands(total), len(missing))
	var shown []string
	for _, from := range []float64{0, 0.2, 0.5, 0.8} {
		if least := trial.Least(runs, from); least > 0 {
			shown = append(shown, fmt.Sprintf("from %s good to %s", asPercent(from), asPercent(least)))
		}
	}
	if len(shown) == 0 {
		fmt.Fprintf(w, "%s of each show next to nothing: even from never good to always.\n", plural(runs, "run"))
		return nil
	}
	fmt.Fprintf(w, "%s of each show, 4 times in 5, a gain %s. A smaller one is mostly missed.\n", plural(runs, "run"), strings.Join(shown, ", "))
	return nil
}

func changeOf(v trial.Version) string {
	switch {
	case v.Instructions != nil:
		return fmt.Sprintf("%s: other instructions, %s bytes", v.Name, thousands(len(*v.Instructions)))
	case v.Find != "":
		return fmt.Sprintf("%s: %s bytes put in the place of %s", v.Name, thousands(len(v.Put)), thousands(len(v.Find)))
	}
	return v.Name + ": as it is"
}

func guardMark(guard bool, mark string) string {
	if guard {
		return mark
	}
	return ""
}

func asPercent(p float64) string { return strconv.FormatFloat(p*100, 'f', 0, 64) + "%" }

// printResult says how the versions did, and what that is worth.
func printResult(w io.Writer, t *trial.Trial, k *trial.Kept, verbose bool) error {
	outs, all, err := k.Judge()
	if err != nil {
		return err
	}
	if verbose {
		for _, j := range all {
			fmt.Fprintf(w, "%-16s %-8s %s\n", j.Name, j.Verdict, trial.Gist(j.Reply.Output, 100))
		}
		fmt.Fprintln(w)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "runs of each\ta good\tb good\t")
	for i, o := range outs {
		line := t.Tasks[i].Name + guardMark(t.Tasks[i].Guard, " (guard)")
		if n := o.UnclearA + o.UnclearB; n > 0 {
			line += fmt.Sprintf(", unclear: %d of a, %d of b", o.UnclearA, o.UnclearB)
		}
		fmt.Fprintf(tw, "%d\t%d\t%d\t  %s\n", o.Runs, o.A, o.B, line)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "\na  %s\nb  %s\n\n", changeOf(t.A), changeOf(t.B))
	gain, guards := t.Split(outs)
	fmt.Fprintln(w, verdict(gain))
	if len(guards) > 0 {
		fmt.Fprintln(w, guarded(guards))
	}
	if k.Rejudged {
		fmt.Fprintln(w, "The rules for good and bad are others than when the first request went out: what they were changed for, they may favor.")
	}
	input, output := 0, 0
	for _, j := range all {
		if u := j.Reply.Usage; u != nil {
			input, output = input+u.InputTokens, output+u.OutputTokens
		}
	}
	fmt.Fprintf(w, "%s: %s tokens of input, %s of output.\n", countReplies(len(all)), thousands(input), thousands(output))
	return nil
}

func countReplies(n int) string {
	if n == 1 {
		return "1 reply"
	}
	return fmt.Sprintf("%d replies", n)
}

// verdict says of the tasks to see a gain in whether there is one.
func verdict(ts []trial.Tally) string {
	sum := add(ts)
	if trial.Better(ts...) {
		return "b is better. Were the two the same, luck would give b such a lead " + odds(trial.Luck(ts...)) + "."
	}
	if trial.Worse(ts...) {
		return "b is worse. Were the two the same, luck would give a such a lead " + odds(trial.Luck(turned(ts)...)) + "."
	}
	s := "No telling: were the two the same, b would do as well as this against a, or better, " + odds(trial.Luck(ts...)) + "."
	switch rate := float64(sum.A) / float64(sum.Runs); {
	case sum.A == sum.Runs:
		return s + "\na is good every time: there is nothing for b to gain. Try a harder task."
	case sum.A+sum.B == 0:
		return s + "\nNeither is ever good: try an easier task, or say it another way."
	default:
		if least := trial.Least(sum.Runs, rate); least > 0 {
			return s + fmt.Sprintf("\nThat is not \"the same\": only a b that is good %s of the time or more would have shown, 4 times in 5.", asPercent(least))
		}
		return s + "\nThat is not \"the same\": with so few runs, even a b that is always good would hardly have shown."
	}
}

// guarded says of the guards whether b does harm.
func guarded(ts []trial.Tally) string {
	if trial.Worse(ts...) {
		return "The guards: b does worse. Were the two the same, luck would give a such a lead " + odds(trial.Luck(turned(ts)...)) + "."
	}
	runs := add(ts).Runs
	show := "show"
	if runs == 1 {
		show = "shows"
	}
	return fmt.Sprintf("The guards: no sign that b does worse. %s of each %s a drop from always to half the time %.0f times in 100.",
		plural(runs, "run"), show, 100*trial.Seen(runs, 0.5, 1))
}

func add(ts []trial.Tally) (sum trial.Tally) {
	for _, t := range ts {
		sum.Runs, sum.A, sum.B = sum.Runs+t.Runs, sum.A+t.A, sum.B+t.B
	}
	return sum
}

func turned(ts []trial.Tally) []trial.Tally {
	out := make([]trial.Tally, len(ts))
	for i, t := range ts {
		out[i] = trial.Tally{Runs: t.Runs, A: t.B, B: t.A}
	}
	return out
}

// odds says p as one counts: "1 time in 92,378", "31 times in 100".
func odds(p *big.Rat) string {
	f, _ := p.Float64()
	if f <= 0.05 {
		n, _ := new(big.Rat).Inv(p).Float64()
		return "1 time in " + thousands(int(n))
	}
	return fmt.Sprintf("%.0f times in 100", 100*f)
}

// printNeed says how many runs it takes, and how much fewer miss.
func printNeed(w io.Writer, arg string) error {
	from, to, ok := strings.Cut(arg, ",")
	a, errA := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(from), "%"), 64)
	b, errB := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(to), "%"), 64)
	if !ok || errA != nil || errB != nil || a < 0 || b > 100 || a >= b {
		return fmt.Errorf("-need %q: two percentages, the lower one first: 60,80", arg)
	}
	fmt.Fprintf(w, "a good %v%% of the time, b %v%%: how often it shows\n", a, b)
	for _, n := range trial.Steps {
		seen := trial.Seen(n, a/100, b/100)
		fmt.Fprintf(w, "%5d runs of each  %3.0f times in 100\n", n, 100*seen)
		if seen >= trial.Enough {
			return nil
		}
	}
	fmt.Fprintf(w, "More than %d, to see it 4 times in 5.\n", trial.Steps[len(trial.Steps)-1])
	return nil
}
