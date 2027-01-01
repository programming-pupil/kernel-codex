package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 58: the tools as the model has them. All it knows of a tool is
// here: what is not written, it guesses.

const debugToolsUsage = `Usage: kcodex debug tools [-json] [-dangerously-bypass-approvals-and-sandbox] [-p profile] [-c key=value]... [MODEL]

The tools kcodex exec gives MODEL (else the config's model), as its
requests describe them: each one's description, with the prefix the model
catalog has for it, if any; its parameters, * for those a call must have;
and how many bytes of JSON it takes in every request. A parameter that says
nothing of itself is marked. The model is asked nothing, so no key is
needed, but for a provider whose catalog is at its server.
-json prints the tools as the requests have them.
-dangerously-bypass-approvals-and-sandbox, or -yolo, as exec's: with the
tools that run commands and change files. Without it, they are there if stdin
and stderr are a terminal, as with exec, where you would be asked about each call.
`

func runDebugTools(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug tools", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugToolsUsage) }
	asJSON := fs.Bool("json", false, "print the tools as JSON")
	shell := fs.Bool("dangerously-bypass-approvals-and-sandbox", false, "with the tools that run commands and change files")
	fs.BoolVar(shell, "yolo", false, "the same as -dangerously-bypass-approvals-and-sandbox")
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	model, ts, err := toolsFor(c, fs.Arg(0), *shell, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if *asJSON {
		b, err := json.MarshalIndent(ts, "", "  ")
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		fmt.Fprintf(stdout, "%s\n", b)
		return 0
	}
	printTools(stdout, model, ts)
	return 0
}

// toolsFor makes the Agent exec would, and asks it what it gives name.
func toolsFor(c configFlags, name string, shell bool, stderr io.Writer) (string, []codexapi.Tool, error) {
	agent, cfg, err := lookAtExec(c, lookAt{name: name, shell: shell, catalog: models.OnlineIfUncached}, stderr)
	if err != nil {
		return "", nil, err
	}
	ts, err := agent.ToolsFor(cfg.Model)
	if err != nil { // the turn goes on without the prefixes, and so does this
		fmt.Fprintln(stderr, "kcodex: warning:", err)
	}
	return cfg.Model, ts, nil
}

// lookAt says how to look at what exec would do (lookAtExec).
type lookAt struct {
	name    string          // the model, instead of the config's; "": the config's
	shell   bool            // with the tools that run commands and change files
	catalog models.Strategy // whether the provider's server may be asked for its catalog
	root    *os.Root        // where the tools work; nil: they are described, not run
	live    bool            // the Model has the key, and the requests go out
	alone   bool            // nobody is there to ask, terminal or not (Lesson 79)
	ran     *rollout.Saved  // the session it would go on with, or nil (Lesson 119)
	// change, if not nil, may change the Config before the Agent is made
	// of it.
	change func(*kc.Config, *config.Stack, config.Values) error
}

// lookAtExec makes the Agent exec would, to look at: unless l is live, its
// Model has no key. Nothing of it is kept.
func lookAtExec(c configFlags, l lookAt, stderr io.Writer) (*kc.Agent, config.Values, error) {
	stack, cfg, err := loadConfig(c, stderr)
	if err != nil {
		return nil, cfg, err
	}
	rules, err := stack.Requirements.Rules()
	if err != nil {
		return nil, cfg, err
	}
	said, err := commandRules(stack, stderr) // Lesson 115
	if err != nil {
		return nil, cfg, err
	}
	cfg.Model = cmp.Or(l.name, cfg.Model)
	id, prov, err := selectProvider(cfg, false, io.Discard)
	if err != nil {
		return nil, cfg, err
	}
	ac := agentConfig(cfg)
	ac.Provider, ac.NoCompaction, ac.NotRead = id, !prov.Compacts(id), prov.NotRead(id) // Lesson 108
	var less string                                                                     // Lesson 63
	if ac.WebSearch, less = webSearch(cfg, rules, id, prov); less != "" {
		fmt.Fprintln(stderr, "kcodex: warning:", less)
	}
	// The API decides too: one with no custom tools has apply_patch as a
	// function. If no request goes to it, it needs no key.
	if ac.Model, err = dial(prov, func(name string) (string, bool) {
		if !l.live && name == prov.KeySource() {
			return "none", true
		}
		return os.LookupEnv(name)
	}); err != nil {
		return nil, cfg, err
	}
	if c, ok := ac.Model.(io.Closer); ok && !l.live {
		defer c.Close()
	}
	ac.Searcher = searcher(ac.Model, prov) // Lesson 64
	if err := setCatalog(context.Background(), &ac, cfg, prov, l.catalog, stderr); err != nil {
		if l.catalog != models.Offline || cfg.ModelCatalogJSON != "" {
			return nil, cfg, err
		}
		// A provider's catalog is cached by the key it came for: without
		// the key, nobody knows which one is meant (Lesson 76).
		fmt.Fprintln(stderr, "kcodex: warning: model catalog:", err)
	}
	h := hands{shell: l.shell}
	if !l.alone { // as exec would, run here (Lesson 110)
		if l.shell {
			if err := yoloAllowed(rules, stack.Requirements.Source); err != nil {
				return nil, cfg, err
			}
		}
		h = handsFor(l.shell, cfg, said, stderr)
	}
	ac.BypassApprovals, ac.AllowedApprovals = l.shell, rules.AllowedApprovalPolicies
	ac.Rules = said.Policy
	remembers(&ac, said)                                                      // Lesson 116
	if err := holdBack(&ac, stack, cfg, l.ran, l.shell, stderr); err != nil { // Lessons 118 and 119
		return nil, cfg, err
	}
	asker := &execAsker{term: newTerminal(stdin), p: &execPrinter{w: stderr}}
	if h.asks {
		ac.Approve, ac.ApprovalTimeout = asker.approve, askWait
	}
	ac.Tools = execTools(l.root, h, cfg.Tools, cfg.Features)
	if no := giveImageGen(&ac, cfg, id, prov, l.root, h); no != "" { // Lesson 69
		fmt.Fprintln(stderr, "kcodex: warning:", no)
	}
	giveCodeMode(&ac, cfg)                              // Lesson 70
	if !l.alone && canAsk(cfg.Tools, h.shell, stderr) { // the same (Lesson 61)
		ac.Ask, ac.AskAsync = asker.ask, true // which of the two, the model decides (Lesson 62)
	}
	if l.change != nil {
		if err := l.change(&ac, stack, cfg); err != nil {
			return nil, cfg, err
		}
	}
	agent, err := kc.New(ac)
	if err != nil {
		return nil, cfg, err
	}
	if agent.Model().Origin == models.Synthetic {
		fmt.Fprintln(stderr, "kcodex: warning:", models.FallbackWarning(cfg.Model))
	}
	return agent, cfg, nil
}

// printTools lists the tools for a person.
func printTools(w io.Writer, model string, ts []codexapi.Tool) {
	all := 0
	for _, t := range ts {
		all += toolSize(t)
	}
	fmt.Fprintf(w, "%s gets %s, %s bytes in every request\n", model, plural(len(ts), "tool"), thousands(all))
	for _, t := range ts {
		fmt.Fprintf(w, "\n%s (%s, %s bytes)\n", t.Name, t.Type, thousands(toolSize(t)))
		if t.Hosted() { // Lesson 63
			fmt.Fprintf(w, "  the server's own: it runs it, and describes it to the model, in tokens you pay for\n  %s\n", searchLine([]codexapi.Tool{t}))
			continue
		}
		printTool(w, t)
		for _, fn := range t.Tools { // a namespace's own (Lesson 64)
			fmt.Fprintf(w, "\n%s.%s (%s)\n", t.Name, fn.Name, fn.Type)
			printTool(w, fn)
		}
	}
}

// printTool prints what t says of itself, and its parameters.
func printTool(w io.Writer, t codexapi.Tool) {
	for _, line := range strings.Split(strings.TrimSpace(cmp.Or(t.Description, "(no description)")), "\n") {
		fmt.Fprintln(w, strings.TrimRight("  "+line, " "))
	}
	if f := t.Format; f != nil {
		fmt.Fprintf(w, "  input: text, by a %s %s of %s bytes\n", f.Syntax, f.Type, thousands(len(f.Definition)))
	}
	for _, p := range parametersOf(t.Parameters) {
		fmt.Fprintln(w, "  -", p)
	}
}

// toolSize is how many bytes of JSON t is in a request.
func toolSize(t codexapi.Tool) int {
	b, err := json.Marshal(t)
	if err != nil {
		return 0
	}
	return len(b)
}

// parametersOf says each parameter of a tool in a line: its name, * if a
// call must have it, its type or the values it takes, what it says of
// itself. In the schema's own order, the one the model reads them in.
func parametersOf(schema json.RawMessage) []string {
	var s struct {
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	}
	if json.Unmarshal(schema, &s) != nil || len(s.Properties) == 0 {
		return nil
	}
	var out []string
	dec := json.NewDecoder(bytes.NewReader(s.Properties))
	if _, err := dec.Token(); err != nil { // {
		return nil
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			break
		}
		var p struct {
			Type        any    `json:"type"` // a name, or a list of them
			Enum        []any  `json:"enum"`
			Description string `json:"description"`
		}
		if dec.Decode(&p) != nil {
			break
		}
		line := fmt.Sprint(name)
		if slices.Contains(s.Required, line) {
			line += "*"
		}
		switch {
		case len(p.Enum) > 0:
			line += fmt.Sprintf(" %q", p.Enum)
		case p.Type != nil:
			line += fmt.Sprintf(" %v", p.Type)
		}
		out = append(out, line+": "+cmp.Or(p.Description, "(says nothing of itself)"))
	}
	return out
}
