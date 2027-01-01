package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/declared"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/inputview"
	"github.com/programming-pupil/kernel-codex/instructions"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 76: what the model is given to read, before a request is paid for.

const debugPromptInputUsage = `Usage: kcodex debug prompt-input [-blocks | -notes] [-resume SESSION] [-context key=text]... [-trusted key=text]... [-i file]... [-m model] [-e effort] [-dangerously-bypass-approvals-and-sandbox] [-p profile] [-c key=value]... [PROMPT]

What the model would read if kcodex exec ran here with PROMPT: the input of
the first request, as JSON, item by item. Without PROMPT, what kcodex says
before you say anything. It is made by a real session, whose request is
printed and not sent: no key is needed, and the session is kept nowhere.
Some of it is of this computer: the directory you are in, your shell, the day,
your time zone. include_environment_context = false in config.toml keeps it
from the model. And some is what you and the project have written down in
AGENTS.md: yours in the kcodex home, the project's from its root down to here.
project_doc_max_bytes = 0 leaves out the project's.
developer_instructions, in config.toml, is yours as well: it is said after
kcodex's own instructions, as a rule. instructions, and the text of
model_instructions_file, are said in their place. An administrator's,
additional_developer_instructions in requirements.toml, comes last.
What it says of which calls run, whether you are asked, and what you have agreed
to, is how it is with approval_policy, and whether anybody is at a terminal here;
include_permissions_instructions = false leaves it out, and changes nothing of
what runs.
-blocks prints it for a person instead: a table of the items, in whose voice
each speaks, who put it there and how many bytes of the request it takes, and
about how many tokens (the server counts them: kcodex debug tokens), with
the start of what it says; of the instructions the headings, each with the
bytes under it, and of AGENTS.md the files it is made of; of instructions of
yours or an administrator's the key, and the file it is in; then what goes
beside the input, and which words are not kcodex's own, but the model's catalog
entry's.
-notes prints a line for each part of each message instead, of the session so far
too: what kcodex noted that it is as it was made, who wrote it, and how it
starts. The model sees none of the notes, and the marks in the words prove
nothing. "you?" and "kcodex?" are guesses, by the marks: the session was written
by a kcodex that made no notes.
-resume, with a session's id or its name, is what the model would read if
kcodex exec resume went on with it here, now: what it has been told, and what
has changed since that it has to be told: the instructions of the model it is on
now, say, the tools it has or has no more, or that the command it left running is
gone. The session's file is read, and not written to. -blocks prints what would
be added, and of the session so far how much it is. If the conversation is made
short first, for it is too long, or for the model cannot open a part of it, it is
the request for the summary, and stderr has why.
-context brings something with PROMPT, as a program does that has kcodex in it
(an editor the open file); -trusted something the program says itself, and
stands for. exec brings nothing.
-i, or -image, attaches a picture to the prompt, as exec's does.
-dangerously-bypass-approvals-and-sandbox, or -yolo, as exec's: with the
tools that run commands and change files. Without it, they are there if stdin
and stderr are a terminal, as with exec, where you would be asked about each call.
`

func runDebugPromptInput(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug prompt-input", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugPromptInputUsage) }
	asBlocks := fs.Bool("blocks", false, "print a table for a person, not the JSON")
	asNotes := fs.Bool("notes", false, "print who wrote each part, not the JSON")
	fs.String("m", "", "model (config key: model)")
	fs.String("e", "", "reasoning effort (config key: model_reasoning_effort)")
	shell := fs.Bool("dangerously-bypass-approvals-and-sandbox", false, "with the tools that run commands and change files")
	fs.BoolVar(shell, "yolo", false, "the same as -dangerously-bypass-approvals-and-sandbox")
	var pictures imageFlags
	fs.Var(&pictures, "i", "attach a picture to the prompt: a PNG, JPEG or GIF file")
	fs.Var(&pictures, "image", "same as -i")
	resume := fs.String("resume", "", "go on from this `session`, by its id or its name")
	var brought contextFlags
	fs.Func("context", "bring `key=text` with the prompt, as from elsewhere", brought.add(false))
	fs.Func("trusted", "bring `key=text` with the prompt, as the program's own words", brought.add(true))
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c.overrides = append(c.overrides, flagOverrides(fs, map[string]string{"m": "model", "e": "model_reasoning_effort"})...)
	if *asBlocks && *asNotes {
		fmt.Fprintln(stderr, "kcodex: -blocks and -notes are two tables: which one?")
		return 2
	}
	in, err := attach(pictures, images.Original)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	if prompt := strings.Join(fs.Args(), " "); prompt != "" {
		in = append(in, kc.InputText(prompt)) // after the pictures, as exec's
	}
	in = append(in, brought...)
	next, err := nextRequest(c, in, *resume, *shell, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	req := next.request
	if *asNotes {
		printNotes(stdout, req.Input)
		return 0
	}
	if *asBlocks {
		if err := printBlocks(stdout, req, next.old, next.from...); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		printWords(stdout, req.Model, next.words)
		return 0
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false) // a person reads it: <stdin>, not \u003cstdin\u003e
	enc.SetIndent("", "  ")
	if err := enc.Encode(req.Input); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// aRequest is a request that is not sent: where the blocks of it are from, what
// of kcodex's words the model's catalog entry changes, and how many of its
// items a session resumed had before.
type aRequest struct {
	request codexapi.ResponsesRequest
	from    []origin
	words   []catalogWords
	old     int
}

// nextRequest is the request a session that exec starts sends first, with
// in for what the user says; or, with resume, the one it sends next, going on
// from that session. A session makes it, and a turn, the same as any; only the
// Model is a Draft, which sends nothing. The provider's server is not asked for
// its catalog either: the one in the cache will do.
//
// The session resumed is a copy in memory, as for an ephemeral fork: its own
// file is another's to write to.
func nextRequest(c configFlags, in kc.Input, resume string, shell bool, stderr io.Writer) (*aRequest, error) {
	draft := &model.Draft{}
	next := &aRequest{}
	var src *forkSource
	var store *threadstore.Memory
	if resume != "" { // Lesson 83
		var err error
		if src, err = findToLookAt("debug prompt-input", resume); err != nil {
			return nil, err
		}
		if store, err = src.memory(); err != nil {
			return nil, err
		}
	}
	var ran *rollout.Saved // Lesson 119
	if src != nil {
		ran = src.saved
	}
	agent, cfg, err := lookAtExec(c, lookAt{shell: shell, catalog: models.Offline, ran: ran, change: func(ac *kc.Config, stack *config.Stack, cfg config.Values) error {
		draft.As, ac.Model = ac.Model, draft
		if store != nil {
			ac.Store = store
		}
		rules, err := ruleFilesOf(stack) // Lesson 115
		if err != nil {
			return err
		}
		next.from = append(keysOf(stack, cfg), rules...)
		return sayAsExec(ac, stack, cfg)
	}}, stderr)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	var s *kc.Session
	if src == nil {
		s = agent.Start(ctx)
	} else if s, err = agent.ResumeID(ctx, src.id); err != nil {
		return nil, err
	}
	defer func() { _ = s.Close() }()
	first := "" // what comes before the turn's own request
	_, err = s.RunInput(ctx, in, kc.SettingsUpdate{}, func(ev kc.Event) {
		switch ev := ev.(type) {
		case kc.Compacting:
			if first == "" {
				first = compacting(ev)
			}
		case kc.Moved: // Lesson 108
			fmt.Fprintf(stderr, "kcodex: %s\n", moved(ev))
		}
	})
	if err != nil && (first == "" || len(draft.Requests()) == 0) {
		return nil, err
	}
	next.request = draft.Requests()[0]
	if first != "" { // Lesson 103: the first request asks for the summary, and a Draft writes none
		fmt.Fprintf(stderr, "kcodex: %s. This is the request for that\n", first)
		next.old = len(next.request.Input) - 1
	} else if src != nil {
		if err := s.Close(); err != nil { // all of it is written
			return nil, err
		}
		after, err := store.Load(src.id)
		if err != nil {
			return nil, err
		}
		next.old = len(next.request.Input) - (itemsOf(after) - itemsOf(src.saved))
	}
	next.from = append(next.from, filesOf(s.AgentsMD())...)
	next.words = wordsOf(agent.Model(), promptKey(cfg), func(name string) bool {
		return slices.ContainsFunc(next.request.Tools, func(t codexapi.Tool) bool { return t.Type != "namespace" && t.Name == name })
	})
	return next, nil
}

// findToLookAt is the session named by its id or its name, wherever it ran, to
// look at, for the command who: not by the index of the sessions, which would be written to.
func findToLookAt(who, session string) (*forkSource, error) {
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home, rollout.SubDir)
	path, err := findSession(who, dir, nil, session, false, true, "")
	if err != nil {
		return nil, err
	}
	saved, err := rollout.LoadHistory(path, dir)
	if err != nil {
		return nil, err
	}
	return &forkSource{id: saved.Meta.ID, saved: saved}, nil
}

// itemsOf is how many items of its history s has written down.
func itemsOf(s *rollout.Saved) int {
	n := 0
	for _, l := range s.Lines {
		if l.Type == rollout.ResponseItemLine {
			n++
		}
	}
	return n
}

// contextFlags are what -context and -trusted bring.
type contextFlags kc.Input

func (f *contextFlags) add(trusted bool) func(string) error {
	return func(s string) error {
		key, text, ok := strings.Cut(s, "=")
		if !ok {
			return fmt.Errorf("%q: want key=text", s)
		}
		*f = append(*f, kc.InputContext(kc.Context{Key: key, Text: text, Trusted: trusted}))
		return nil
	}
}

// origin is where a block of the input is from, or some of it.
type origin struct {
	kind  fragment.Kind
	where string
}

// keysOf are the keys the instructions somebody wrote are under, and where
// those are set. Lesson 82.
func keysOf(stack *config.Stack, cfg config.Values) []origin {
	var out []origin
	set := func(k fragment.Kind, key, by string) {
		if by != "" {
			out = append(out, origin{k, key + ", " + by})
		}
	}
	for k, key := range map[fragment.Kind]string{fragment.Instructions: promptKey(cfg), fragment.DeveloperInstructions: "developer_instructions",
		fragment.ModelInstructions: promptKey(cfg),      // Lesson 84: a session resumed may have started with others
		fragment.Permissions:       "approval_policy"} { // Lesson 113
		if l := stack.Origins()[key]; l != nil {
			set(k, key, l.Name())
		}
	}
	const added = "additional_developer_instructions"
	set(fragment.ManagedInstructions, added, stack.Requirements.Source(added))
	return out
}

// ruleFilesOf are the files the rules for commands are from, which the model is told with what
// runs. Lesson 115.
func ruleFilesOf(stack *config.Stack) ([]origin, error) {
	said, err := stack.CommandRules()
	var out []origin
	for _, f := range said.From {
		if f.Disabled == "" {
			out = append(out, origin{fragment.Permissions, fmt.Sprintf("%s, %s", plural(f.Rules, "rule"), f.Path)})
		}
	}
	return out, err
}

// filesOf are the files the rules of AGENTS.md are from, and how much of each.
// Lesson 81.
func filesOf(files []kc.RuleFile) []origin {
	var out []origin
	for _, f := range files {
		where := fmt.Sprintf("%5s bytes  %s", thousands(f.Kept), f.Path)
		if f.Kept < f.Size {
			where += fmt.Sprintf("  (cut: the file has %s)", thousands(f.Size))
		}
		out = append(out, origin{fragment.AgentsMD, where})
	}
	return out
}

// catalogWords is one text of a model's catalog entry that takes the place
// of kcodex's own, or was to: Unused says why it does not. Lesson 79.
type catalogWords struct {
	Key    string // under model_messages
	Bytes  int
	When   string // what it is for
	Unused string
}

// promptKey is the key of the config that has the system prompt; "": none has.
func promptKey(cfg config.Values) string {
	switch {
	case cfg.ModelInstructionsFile != "":
		return "model_instructions_file"
	case strings.TrimSpace(cfg.Instructions) != "":
		return "instructions"
	}
	return ""
}

// wordsOf are those of m's entry, key being the config's for the system
// prompt, if it has one, and has saying whether the model has a tool. The tools' own (tools.WithPrefixes, WithMessage)
// are said to be there, and not checked: exec warns of what is wrong with
// them, and debug tools shows what comes of them.
func wordsOf(m models.Info, key string, has func(tool string) bool) []catalogWords {
	var out []catalogWords
	msgs := m.ModelMessages
	if t := msgs.InstructionsTemplate; t != nil {
		w := catalogWords{Key: fragment.Of(fragment.Instructions).Key, Bytes: len(*t), When: "the instructions"}
		if key != "" {
			w.Unused = key + " goes before it"
		}
		out = append(out, w)
	}
	if t := msgs.ContentFilterGuidance; t != nil {
		w := catalogWords{Key: fragment.Of(fragment.ContentFilter).Key, Bytes: len(*t), When: "when a content filter stops an answer"}
		if _, err := fragment.FilterWords(m); err != nil {
			w.Unused = strings.TrimPrefix(err.Error(), w.Key+" ")
		}
		out = append(out, w)
	}
	if t := msgs.TokenBudget.ReminderMessageTemplate; t != nil { // Lesson 106
		w := catalogWords{Key: "token_budget: reminder", Bytes: len(*t), When: "with little room left (the feature token_budget)"}
		if _, err := fragment.LowWords(m, has); err != nil {
			w.Unused = strings.TrimPrefix(err.Error(), fragment.Of(fragment.ContextReminder).Key+" ")
		}
		out = append(out, w)
	}
	if p := msgs.Tools.Prefixes; len(p) > 0 {
		names := slices.Sorted(maps.Keys(p))
		w := catalogWords{Key: "tools: description prefixes", When: "in front of what is said of " + strings.Join(names, ", ")}
		for _, text := range p {
			w.Bytes += len(text)
		}
		out = append(out, w)
	}
	if t := msgs.Tools.SendUserMessageAsync; t != nil && t.Description != nil {
		out = append(out, catalogWords{Key: "tools: send_user_message_async", Bytes: len(*t.Description), When: "what is said of " + ask.AsyncTool})
	}
	if t := msgs.Tools.ContextManagement.GetContextRemaining; t != nil && t.Description != nil { // Lesson 106
		out = append(out, catalogWords{Key: "tools: get_context_remaining", Bytes: len(*t.Description), When: "what is said of get_context_remaining"})
	}
	if t := msgs.Tools.ContextManagement.NewContext; t != nil && t.Description != nil { // Lesson 107
		out = append(out, catalogWords{Key: "tools: new_context", Bytes: len(*t.Description), When: "what is said of new_context"})
	}
	return out
}

// printWords says whose words the model name gets, if not all of them are
// kcodex's own.
func printWords(w io.Writer, name string, words []catalogWords) {
	if len(words) == 0 {
		return
	}
	fmt.Fprintf(w, "\nfrom the model catalog, for %s, in place of kcodex's own words:\n", name)
	for _, c := range words {
		fmt.Fprintf(w, "    %-32s %8s bytes  %s\n", c.Key, thousands(c.Bytes), c.When)
		if c.Unused != "" {
			fmt.Fprintf(w, "    %-32s not used, kcodex's own is: %s\n", "", c.Unused)
		}
	}
}

// sayAsExec has a session say of itself what exec's does: it starts with the
// text of model_instructions_file, that of instructions, or else the
// instructions for its model (Lesson 78), with developer_instructions after
// them (Lesson 82), tells the time if the feature is on (Lesson 68), and, unless
// the config says not to, where the model works (Lesson 80) and which rules
// hold there (Lesson 81). Last, whatever the config says, what the
// administrator has to add (Lesson 82).
func sayAsExec(ac *kc.Config, stack *config.Stack, cfg config.Values) error {
	ac.ModelInstructions = true
	ac.Instructions = strings.TrimSpace(cfg.Instructions) // Lesson 82
	if file := cfg.ModelInstructionsFile; file != "" {
		var err error
		if ac.Instructions, err = instructions.ReadFile(file); err != nil {
			return err
		}
	}
	required, err := stack.Requirements.Rules()
	if err != nil {
		return err
	}
	ac.DeveloperInstructions = cfg.DeveloperInstructions // Lesson 82
	ac.ManagedInstructions = required.AdditionalDeveloperInstructions
	ac.CompactPrompt = cfg.CompactPrompt // Lesson 95
	ac.AutoCompact = autoCompact(cfg)
	ac.OneTurn = true // Lesson 104
	if features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.CurrentTimeReminder) {
		ac.TimeReminder = kc.DefaultTimeReminder
	}
	if no := cfg.IncludeEnvironmentContext; no == nil || *no {
		time := cfg.IncludeEnvironmentContextTime
		ac.Environment = &kc.Environment{NoTime: time != nil && !*time}
	}
	if yes := cfg.IncludePermissionsInstructions; yes != nil { // Lesson 113
		ac.NoPermissionsInstructions = !*yes
	}
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		return err
	}
	rules := stack.AgentsMD(cfg, home)
	ac.AgentsMD = &rules
	return nil
}

// How much of what an item says printBlocks shows.
const (
	blockLines = 4
	blockWidth = 100
)

// printBlocks prints req as a table, for a person; of the first old items, which
// the session had before, only how many and how much they are. from is where its
// blocks are from, those that are of a file.
func printBlocks(w io.Writer, req codexapi.ResponsesRequest, old int, from ...origin) error {
	all, before := 0, 0
	sizes := make([]int, len(req.Input))
	tokens := func(items ...codexapi.Item) string { // Lesson 88
		return "~" + thousands(int(tokencount.Items(items))) + " tokens"
	}
	for i, it := range req.Input {
		b, err := json.Marshal(it)
		if err != nil {
			return err
		}
		sizes[i] = len(b)
		all += len(b)
		if i < old {
			before = all
		}
	}
	fmt.Fprintf(w, "%s: %s in the input, %s bytes  %s\n", req.Model, plural(len(req.Input), "item"), thousands(all), tokens(req.Input...))
	if old > 0 { // Lesson 83
		size := thousands(before)
		fmt.Fprintf(w, "\n%02d–%02d  the session so far%*s bytes  %14s\n", 0, old-1, 51-len("the session so far"), size, tokens(req.Input[:old]...))
	}
	calls := map[string]int{}
	for i, it := range req.Input {
		if i < old {
			continue
		}
		voice := it.Role
		if it.IsContextOutput() { // Lesson 82
			voice = "tool"
		}
		by, size := writtenBy(it), thousands(sizes[i])
		if it.Type == "additional_tools" && declared.Any(req.Input[:i]) { // Lesson 85: not all there are
			by = "kcodex: tools new or changed"
		}
		fmt.Fprintf(w, "\n%02d  %-10s %s%*s bytes  %14s\n", i, voice, by, max(41-len(by), len(size)+1), size, tokens(it))
		text := inputview.Item(it, calls)
		var rest []instructions.Section
		kind, _ := fragment.KindOf(it)
		switch kind { // Lesson 78: by its headings
		case fragment.Instructions, fragment.ModelInstructions:
			text, rest = outline(it.Role+":", strings.TrimPrefix(text, it.Role+": "))
		}
		lines := strings.Split(text, "\n")
		shown, width := min(blockLines, len(lines)), blockWidth
		switch kind {
		case fragment.EnvironmentContext, fragment.Tools, // Lesson 80: all of it is worth a look
			fragment.Permissions,                              // Lesson 113
			fragment.RemovedTools, fragment.RemovedNamespaces, // Lesson 85
			fragment.RemovedExecTools:
			shown, width = len(lines), len(text)
		case fragment.ExecTools: // Lesson 86: which they are, and how each is called
			lines = append(lines[:1], slices.DeleteFunc(lines[1:], func(l string) bool {
				return !strings.HasPrefix(l, "tools.") && !strings.HasPrefix(l, "// ## ")
			})...)
			shown = len(lines)
		}
		if kind == fragment.AgentsMD { // Lesson 81: the heading says which directory
			width = max(width, len(lines[0]))
		}
		for _, l := range lines[:shown] {
			fmt.Fprintf(w, "    | %s\n", inputview.Clip(l, width))
		}
		if more := len(lines) - shown; more > 0 {
			fmt.Fprintf(w, "    | … and %s\n", plural(more, "line"))
		}
		for _, s := range rest {
			fmt.Fprintf(w, "    | %5s bytes  %s\n", thousands(len(s.Text)), inputview.Clip(s.Title, blockWidth))
		}
		for _, f := range from {
			if kind == f.kind {
				fmt.Fprintf(w, "    | %s\n", f.where)
			}
		}
	}
	fmt.Fprintf(w, "\nbeside the input: %s\n", strings.Join(beside(req), ", "))
	return nil
}

// outline is what p, the instructions, says before its first heading, after
// who, and the parts under its headings.
func outline(who, p string) (string, []instructions.Section) {
	parts := instructions.Sections(p)
	if len(parts) > 0 && parts[0].Title == "" {
		return who + " " + strings.TrimSpace(parts[0].Text), parts[1:]
	}
	return who, parts
}

// writtenBy says who put it in the input of a first request. It goes by the
// note kcodex made as it did so, not by the marks in the text: the user may
// type them too.
func writtenBy(it codexapi.Item) string {
	if key, ok := fragment.HostKey(it); ok { // Lesson 82
		return "the program: " + key
	}
	if k, ok := fragment.KindOf(it); ok {
		return "kcodex: " + string(k)
	}
	switch {
	case it.Type == "additional_tools":
		return "kcodex: the tools"
	case it.Notes == nil && it.Role == fragment.User && !userinput.ByUser(it): // from a file without notes, Lesson 87
		return "kcodex, by its marks"
	case it.Role == fragment.User:
		return "you"
	}
	return it.Type
}

// beside is what req asks for outside its input.
func beside(req codexapi.ResponsesRequest) []string {
	var out []string
	if len(req.Tools) > 0 {
		size := 0
		for _, t := range req.Tools {
			size += toolSize(t)
		}
		out = append(out, fmt.Sprintf("%s (%s bytes, ~%s tokens)", plural(len(req.Tools), "tool"), thousands(size), thousands(int(tokencount.Tools(req.Tools)))))
	}
	if r := req.Reasoning; r != nil {
		for _, kv := range [][2]string{{"effort", r.Effort}, {"summary", r.Summary}, {"context", r.Context}} {
			if kv[1] != "" {
				out = append(out, "reasoning."+kv[0]+" "+kv[1])
			}
		}
	}
	if req.Text != nil && req.Text.Verbosity != "" {
		out = append(out, "text.verbosity "+req.Text.Verbosity)
	}
	if req.ServiceTier != "" {
		out = append(out, "service_tier "+req.ServiceTier)
	}
	if req.ParallelToolCalls != nil {
		out = append(out, fmt.Sprintf("parallel_tool_calls %t", *req.ParallelToolCalls))
	}
	if len(out) == 0 {
		return []string{"nothing but the model's name"}
	}
	return out
}
