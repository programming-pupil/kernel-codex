package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/quota"
)

// Lesson 90: the limits of the account kcodex sends its requests on.

// listen has k hear all that the server says to m: a turn's requests, a
// search's, a picture's, for all of them go out by m's client.
func listen(m model.Model, k *quota.Keeper) {
	c := clientOf(m)
	if chat, ok := m.(model.Chat); ok { // no Responses API, but limits all the same
		c = chat.Client
	}
	if c != nil {
		c.Heard = k.Heard
	}
}

// placeOf is who the requests to provider id go to. openai with an
// openai_base_url is not OpenAI, but whoever is at that address.
func placeOf(id string, p provider.Info) quota.Place {
	base := p.BaseURL
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	host := base
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		host = u.Host
	}
	switch {
	case host == "api.openai.com" || host == "chatgpt.com":
		return quota.Place{Name: "OpenAI", OpenAI: true}
	case id == provider.OpenAI || p.Name == "":
		return quota.Place{Name: host}
	}
	return quota.Place{Name: p.Name}
}

// openLimits is what is known of the limits of the account that p's requests
// go out on, by every kcodex with this home: the account is where they go and
// what they carry (CatalogIdentity: another key, organization or project has
// limits of its own).
func openLimits(p provider.Info) (*quota.Keeper, error) {
	account, err := p.CatalogIdentity(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return nil, err
	}
	return quota.Open(filepath.Join(home, quota.File), account), nil
}

const limitsUsage = `Usage: kcodex limits [-p profile] [-c key=value]...

What is left of the account's limits, as the provider's last replies said it,
to any kcodex with this home, and when it resets. A number that is old, or of
a window that is over, is not shown as today's. It asks nobody, and so costs
nothing: with no reply yet there is nothing to show. The account is the one
that exec, with the same flags, would send to.
`

// runLimits runs "kcodex limits". Codex has it as /status, in its TUI only,
// where it asks ChatGPT's server for the numbers anew.
func runLimits(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("limits", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, limitsUsage) }
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	_, cfg, rules, err := execConfig(c, false, stderr)
	if err != nil {
		return fail(err)
	}
	id, prov, err := selectProvider(cfg, rules.OpenAIBaseURL != "", stderr)
	if err != nil {
		return fail(err)
	}
	k, err := openLimits(prov)
	if err != nil {
		return fail(err)
	}
	printLimits(stdout, placeOf(id, prov), k.Groups(), time.Now())
	return 0
}

// printLimits prints gs, what is known of the account at a place.
func printLimits(w io.Writer, at quota.Place, gs []quota.Group, now time.Time) {
	var last time.Time
	var lines []quota.Line
	plan, windows := "", false
	for _, g := range gs {
		if g.Heard().After(last) {
			last = g.Heard()
		}
		plan = cmp.Or(plan, g.Plan)
		windows = windows || g.Primary != nil || g.Secondary != nil
		lines = append(lines, g.Lines(now)...)
	}
	if plan != "" {
		plan = ", plan " + plan
	}
	if len(lines) == 0 {
		fmt.Fprintf(w, "%s has not said yet what is left.\n", at.Name)
	} else {
		fmt.Fprintf(w, "%s%s, last heard %s\n", at.Name, plan, quota.Ago(now.Sub(last)))
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, l := range lines {
		fmt.Fprintf(t, "  %s\t%s\n", l.Label, l.Words)
	}
	_ = t.Flush()
	if at.OpenAI && !windows { // an API key: what matters to it no reply says
		fmt.Fprint(w, `To an API key OpenAI says only how fast it may send, and that not over a
WebSocket, which exec uses. No reply says what is left of the balance, or of a
spending limit: a request is refused once there is nothing.
  balance  `+quota.BalancePage+`
  limits   `+quota.LimitsPage+"\n")
	}
}
