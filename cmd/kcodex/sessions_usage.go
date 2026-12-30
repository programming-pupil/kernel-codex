package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/programming-pupil/kernel-codex/config"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 89: kcodex sessions usage says what a session cost, from the lines
// its file has of each request. The money is worked out here, now, and is not
// in the file: a price can turn out wrong, or change; what was counted stays.

// pricesOf are the prices of the providers cfg has.
func pricesOf(cfg config.Values) (kc.Prices, error) {
	all, err := provider.Merge(builtIn(cfg.OpenAIBaseURL), cfg.ModelProviders)
	if err != nil {
		return nil, err
	}
	return provider.Prices(all), nil
}

// runSessionsUsage runs "kcodex sessions usage".
func runSessionsUsage(store *threadstore.Local, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sessions usage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, sessionsUsage) }
	each := fs.Bool("requests", false, "each request, a line")
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	_, cfg, err := loadConfig(c, stderr)
	if err != nil {
		return fail(err)
	}
	prices, err := pricesOf(cfg)
	if err != nil {
		return fail(err)
	}
	id, title, err := resolveSession(store, fs.Arg(0), []bool{false})
	if err != nil {
		return fail(err)
	}
	if id == "" {
		return fail(fmt.Errorf("sessions usage: no session is %q: kcodex sessions list has them; an archived one, unarchive first", fs.Arg(0)))
	}
	saved, err := store.Load(id)
	if err != nil {
		return fail(err)
	}
	sent := spend.In(id, saved.Lines)
	fmt.Fprintln(stdout, strings.TrimSpace("session "+id+"  "+title))
	if len(sent) == 0 {
		fmt.Fprintln(stdout, "no requests")
		return 0
	}
	if *each {
		printRequests(stdout, sent, prices)
	}
	printModels(stdout, sent, prices)
	for _, l := range costLines("in all", spend.Sum(sent), prices) {
		fmt.Fprintln(stdout, l)
	}
	fmt.Fprintf(stdout, "OpenAI's prices are those of %s; what it charges is on its own bill.\n", spend.PricesRead)
	return 0
}

// printRequests prints a line for each request.
func printRequests(w io.Writer, sent []spend.Entry, prices kc.Prices) {
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(t, "#\tturn\tfor\tmodel\ttier\tinput\tcached\twritten\toutput\tcost\t")
	for i, e := range sent {
		cost := spend.Sum([]spend.Entry{e})
		c, about, note := cmp.Or(e.Counts, &e.Guess), "", ""
		if e.Counts == nil {
			about, note = "~", e.Unsaid
		} else if b := prices.Bill(cost); b.Unpriced == nil {
			note = b.Money.String()
		} else {
			note = "no price"
		}
		if e.Dropped {
			note += ", rolled back"
		}
		fmt.Fprintf(t, "%d\t%s\t%s\t%s\t%s\t%s%s\t%s\t%s\t%s%s\t%s\t\n", i+1, cmp.Or(e.Turn, "-"), e.For, cmp.Or(e.Model, "-"), cmp.Or(e.Tier, "-"),
			about, grouped(c.Input), grouped(c.Cached), grouped(c.Written), about, grouped(c.Output), note)
	}
	_ = t.Flush()
	fmt.Fprintln(w)
}

// printModels prints a line for each Kind of request: those that have one
// price.
func printModels(w io.Writer, sent []spend.Entry, prices kc.Prices) {
	all := spend.Sum(sent)
	if all.Billed == 0 {
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(t, "model\ttier\trequests\tinput\tcached\twritten\toutput\tcost\t")
	for _, k := range all.Models() {
		c, model, cost := all.Kinds[k], cmp.Or(k.Model, "-"), "no price"
		if k.Provider != spend.OpenAI {
			model += " at " + k.Provider
		}
		if k.Long {
			model += " (long)"
		}
		if r, err := prices.Rates(k); err == nil {
			cost = r.Of(c.Counts).String()
		}
		fmt.Fprintf(t, "%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\t\n", model, cmp.Or(k.Tier, "-"), c.Requests,
			grouped(c.Input), grouped(c.Cached), grouped(c.Written), grouped(c.Output), cost)
	}
	_ = t.Flush()
	fmt.Fprintln(w)
}

// costLines say what an account comes to: how much, for how many requests;
// and then what is not in that, for a sum with something left out is not the
// sum: the requests nobody knows the cost of, the models there is no price
// for. None if there were no requests.
func costLines(what string, a kc.Account, prices kc.Prices) []string {
	if a.Requests() == 0 {
		return nil
	}
	b := prices.Bill(a)
	var lines []string
	if b.Requests > 0 {
		lines = append(lines, fmt.Sprintf("%s: %s for %s", what, b.Money, plural(b.Requests, "request")))
	} else {
		lines = append(lines, what+": not known")
	}
	for _, why := range slices.Sorted(maps.Keys(b.Unpriced)) {
		lines = append(lines, fmt.Sprintf("  not in it: %s, %s", plural(b.Unpriced[why], "request"), why))
	}
	if n := a.UnsaidCount(); n > 0 {
		var why []string
		for _, w := range slices.Sorted(maps.Keys(a.Unsaid)) {
			why = append(why, fmt.Sprintf("%d %s", a.Unsaid[w], w))
		}
		lines = append(lines, fmt.Sprintf("  not in it: %s with no usage (%s), about %s tokens in, %s out",
			plural(n, "request"), strings.Join(why, ", "), grouped(a.Guess.Input), grouped(a.Guess.Output)))
	}
	return lines
}

// grouped is thousands of an int64.
func grouped(n int64) string { return thousands(int(n)) }
