package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// host is a server that a session goes to for some turns.
type host struct {
	name string
	// not is what it does not read, and out, of that, what it takes and leaves out without a
	// word. told is what the config, or the way it is spoken to, says of it: the rest it has to say
	// itself.
	not, out, told dialect.Set
	chat           bool
	seals          bool // it makes conversations short itself
}

var hosts = []host{
	{name: "openai", not: dialect.PlainThoughts | dialect.LongCallIDs, told: dialect.PlainThoughts | dialect.LongCallIDs, seals: true},
	{name: "chat", not: dialect.ChatCompletions, told: dialect.ChatCompletions, chat: true},
	{name: "ollama", not: dialect.WebSearches | dialect.Efforts | dialect.ToolLists | dialect.DeveloperRole, out: dialect.WebSearches | dialect.DeveloperRole,
		told: dialect.WebSearches | dialect.Efforts | dialect.ToolLists | dialect.DeveloperRole},
	{name: "corp", not: dialect.Namespaces | dialect.CustomTools | dialect.ToolSearches | dialect.Efforts | dialect.ToolLists | dialect.LoneOutputs},
}

// abroad are the hosts, and what they were told so far: each thing done has a mark in it.
type abroad struct {
	t       *testing.T
	mu      sync.Mutex
	r       *rand.Rand
	at      host // where the session is
	s       *Session
	n       int
	sent    map[string][]string // the last that each was sent, an item each
	refused dialect.Set         // what this one has said that it does not read, this time
	learned dialect.Set
	total   dialect.Tally // what was written another way, all in all
	back    int           // requests to a host that had the beginning, from before it was left
	left    map[string]bool
}

func (a *abroad) Capabilities() model.Capabilities {
	if a.at.chat {
		return model.CapabilitiesOf(&model.Chat{})
	}
	return model.AllCapabilities
}

func (a *abroad) mark(kind string) string {
	a.n++
	return fmt.Sprintf("[%s %d]", kind, a.n)
}

var aMark = regexp.MustCompile(`\[[a-z]+ [0-9]+\]`)

var plainName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// foreign is what of p a server may not read, and where the first of it is: the item, or the tool.
func foreign(p model.Prompt) map[dialect.Set]string {
	found := map[dialect.Set]string{}
	add := func(k dialect.Set, format string, args ...any) {
		if found[k] == "" {
			found[k] = fmt.Sprintf(format, args...)
		}
	}
	for i, t := range p.Tools {
		switch at := fmt.Sprintf("tools[%d]", i); {
		case t.Type == "namespace", t.Type == "function" && !plainName.MatchString(t.Name):
			add(dialect.Namespaces, "%s namespace", at)
		case t.Type == "custom":
			add(dialect.CustomTools, "%s custom", at)
		case t.Type == codexapi.ToolSearchTool:
			add(dialect.ToolSearches, "%s tool_search", at)
		}
	}
	if p.ResponsesLite || p.Declared {
		add(dialect.ToolLists, "input[0] additional_tools")
	}
	answered, open, over := map[string]bool{}, map[string]bool{}, false
	for i, it := range p.Input {
		at := fmt.Sprintf("input[%d]", i)
		switch {
		case it.IsContextOutput():
			add(dialect.LoneOutputs, "%s.call_id", at)
			over = true
		case it.IsToolCall():
			if over {
				clear(open)
			}
			open[it.CallID], over = true, false
		case it.IsToolOutput():
			if answered[it.CallID] {
				add(dialect.SecondOutputs, "%s", at)
			} else if !open[it.CallID] {
				add(dialect.Apart, "%s", at)
			}
			answered[it.CallID], over = true, true
		case it.Type == "message" && it.Role != "assistant":
			clear(open)
		}
		switch {
		case it.Namespace != "":
			add(dialect.Namespaces, "%s.namespace", at)
		case it.IsToolCall() && it.Name != "" && !plainName.MatchString(it.Name):
			add(dialect.Namespaces, "%s.name", at)
		}
		switch it.Type {
		case "custom_tool_call", "custom_tool_call_output":
			add(dialect.CustomTools, "%s %s", at, it.Type)
		case "web_search_call":
			add(dialect.WebSearches, "%s %s", at, it.Type)
		case "tool_search_call", "tool_search_output":
			add(dialect.ToolSearches, "%s %s", at, it.Type)
		case "configuration_update":
			add(dialect.Efforts, "%s %s", at, it.Type)
		case "additional_tools":
			add(dialect.ToolLists, "%s %s", at, it.Type)
		case "reasoning":
			if len(it.Content) > 0 {
				add(dialect.PlainThoughts, "%s.content", at)
			}
			if inWords(it) {
				add(dialect.PlainThoughts, "%s.encrypted_content", at)
			}
		}
		if it.Role == "developer" {
			add(dialect.DeveloperRole, "%s.role", at)
		}
		if len(it.CallID) > 64 {
			add(dialect.LongCallIDs, "%s.call_id", at)
		}
	}
	return found
}

// inWords says whether a thought is as Ollama writes one.
func inWords(it codexapi.Item) bool {
	return len(it.Summary) == 1 && it.Summary[0].Text == it.EncryptedContent
}

// refuses is what the server says of what p has that it does not read; nil: it takes p.
func (a *abroad) refuses(p model.Prompt) error {
	found := foreign(p)
	for _, k := range (a.at.not | dialect.WebSearches).Kinds() {
		at, ok := found[k]
		if k == dialect.WebSearches && !a.at.not.Has(k) && slices.ContainsFunc(p.Tools, codexapi.Tool.Hosted) {
			continue // it has the tool
		}
		if !ok {
			continue
		}
		if a.at.told.Has(k) || a.at.out.Has(k) || k == dialect.WebSearches {
			a.t.Errorf("%s was sent %s at %s, and is known not to read it", a.at.name, k, at)
			return errors.New("no")
		}
		if a.refused.Has(k) {
			a.t.Errorf("%s has said before that it does not read %s", a.at.name, k)
		}
		a.refused |= k
		a.learned |= k
		where, typ, named := strings.Cut(at, " ")
		e := &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "unknown_parameter", Param: where, Message: "Unknown parameter: '" + where + "'."}
		if k == dialect.LoneOutputs {
			e.Code, e.Message = "missing_required_parameter", "Missing required parameter: '"+where+"'."
		}
		if named {
			e.Code, e.Message = "invalid_value", "Invalid value: '"+typ+"'. Supported values are: 'function_call', 'function_call_output', and 'message'."
		}
		return e
	}
	for _, it := range p.Input {
		if by, _, _ := strings.Cut(it.EncryptedContent, ":"); by != "" && by != a.at.name && a.at.name != "ollama" {
			if inWords(it) { // it is told so, and does not send one again
				if a.refused.Has(dialect.PlainThoughts) {
					a.t.Errorf("%s has said before that it cannot open %s", a.at.name, it.EncryptedContent)
				}
				a.refused |= dialect.PlainThoughts
				a.learned |= dialect.PlainThoughts
			}
			return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Code: "invalid_encrypted_content", Message: "The encrypted content for item " + it.ID + " could not be verified."}
		}
	}
	return nil
}

// done is items as JSON, one each, without what is not about anything done: thoughts, how hard to
// think, the tools there are.
func (a *abroad) done(items []codexapi.Item) (out []string) {
	for _, it := range items {
		switch it.Type {
		case "reasoning", "configuration_update", "additional_tools":
			continue
		}
		b, err := json.Marshal(codexapi.Filed(it))
		if err != nil {
			a.t.Error(err)
		}
		out = append(out, string(b))
	}
	return out
}

// reads is all that has to hold of p, a request of a turn's, that the server is to answer.
func (a *abroad) reads(p model.Prompt) {
	history := a.s.history.ForPrompt()
	window := a.at.name + " " + p.Model + " " // what went to another model, or before it was made short, is another beginning
	if i := slices.IndexFunc(history, beginning); i >= 0 {
		window += strings.Join(a.done(history[:i+1]), "")
	}
	// The searches for tools, all of them or none: none for a model that has no such tool, unless
	// the conversation tells of the tools (Lessons 65 and 85).
	finds := func(name string) bool { return name == codexapi.ToolSearchTool }
	searches := slices.ContainsFunc(p.Tools, func(t codexapi.Tool) bool { return finds(t.Name) }) ||
		slices.ContainsFunc(p.Input, func(it codexapi.Item) bool { return it.Type == "tool_search_call" || it.IsToolCall() && finds(it.Name) })
	history = slices.DeleteFunc(history, func(it codexapi.Item) bool {
		return it.Type == "reasoning" || !searches && strings.HasPrefix(it.Type, "tool_search")
	})
	now, was, have := a.done(p.Input), a.sent[window], a.done(history)
	marks := func(items []string) []string { return aMark.FindAllString(strings.Join(items, "\n"), -1) }
	want, got := marks(have), marks(now)
	if a.at.chat { // the results go to their calls
		slices.Sort(want)
		slices.Sort(got)
	}
	got = slices.CompactFunc(got, func(m, n string) bool { return m == n && strings.HasPrefix(m, "[search") }) // in the call, and in its result
	if !slices.Equal(got, want) {
		i := 0
		for i < min(len(got), len(want)) && got[i] == want[i] {
			i++
		}
		a.t.Errorf("%s was sent, from %d on,\n%q\nand there is\n%q", a.at.name, i, got[i:], want[i:])
	}
	if n := len(was); len(now) < n || !slices.Equal(now[:n], was) {
		i := 0
		for i < min(n, len(now)) && now[i] == was[i] {
			i++
		}
		a.t.Errorf("%s was sent %d items, and now other ones from %d on:\n%s\nbefore\n%s", a.at.name, n, i, strings.Join(now[i:min(len(now), i+3)], "\n"), strings.Join(was[i:min(n, i+3)], "\n"))
	} else if n > 0 && a.left[window] {
		a.back++
	}
	a.sent[window], a.left[window] = now, false
	if a.at.name == "openai" { // as it is, but for a call_id that it would not take
		if !slices.EqualFunc(have, now, func(had, got string) bool { return had == got || strings.Contains(had, `"chatcmpl-tool:`) }) {
			a.t.Errorf("openai was not sent it as it is:\n%.3000q\nbut\n%.3000q", have, now)
		}
	}
}

// beginning says whether it is what is left of all that was before.
func beginning(it codexapi.Item) bool {
	k, _ := fragment.KindOf(it)
	return it.IsSealed() || k == fragment.ConversationSummary || k == fragment.NewWindow
}

func (a *abroad) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	a.mu.Lock()
	if err := modeltest.PairingError(p.Input); err != nil {
		a.t.Errorf("to %s: %v", a.at.name, err)
	}
	if err := a.refuses(p); err != nil {
		a.mu.Unlock()
		return nil, err
	}
	last := p.Input[len(p.Input)-1] // it may be from "system" by now: asksToSum
	sums := last.Type == "message" && strings.Contains(textOf(last), "compaction_prompt")
	if !sums && !modeltest.Triggered(p.Input) {
		a.reads(p)
	}
	wait := time.Duration(1+a.r.IntN(3)) * time.Second
	a.mu.Unlock()
	select {
	case <-time.After(wait):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return modeltest.NewFunc(a.t, func(int, model.Prompt) modeltest.Reply {
		a.mu.Lock()
		defer a.mu.Unlock()
		size := int(tokencount.Items(p.Input) + tokencount.Tools(p.Tools))
		switch marks := strings.Join(marksIn(p.Input), ""); {
		case modeltest.Triggered(p.Input):
			if !a.at.seals {
				a.t.Errorf("%s was asked to make it short itself", a.at.name)
			}
			return withUsage(modeltest.Items(codexapi.Item{Type: "compaction", ID: fmt.Sprint("cmp_", a.n), EncryptedContent: a.at.name + ":" + marks}), size)
		case sums:
			return withUsage(modeltest.Answer(aSummary+marks), size)
		}
		return withUsage(modeltest.Items(a.next(p)...), size)
	}).Stream(ctx, p)
}

// next is a reply to p: a call or two, or an answer. It calls the tools in p, by the names they
// have there, and gives the calls such ids as servers do.
func (a *abroad) next(p model.Prompt) []codexapi.Item {
	id := func() string {
		a.n++
		switch {
		case a.at.name == "openai" || a.r.IntN(3) > 0:
			return fmt.Sprint("call_", a.n)
		default:
			return fmt.Sprintf("chatcmpl-tool:%070d", a.n)
		}
	}
	thought := codexapi.Item{Type: "reasoning", ID: fmt.Sprint("rs_", a.n), EncryptedContent: a.at.name + ":" + strings.Repeat("A", 200)}
	switch {
	case a.at.chat:
		thought = codexapi.Item{Type: "reasoning", ID: fmt.Sprint("rs_", a.n), Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "想一想"}}}
	case a.at.name == "ollama": // the words, where others have them sealed
		thought = codexapi.Item{Type: "reasoning", ID: fmt.Sprint("rs_", a.n), Summary: []codexapi.ContentPart{{Type: "summary_text", Text: "想一想"}}, EncryptedContent: "想一想"}
	}
	items := []codexapi.Item{thought}
	if a.r.IntN(4) == 0 {
		return append(items, modeltest.Message("final_answer", a.mark("answer")))
	}
	if a.r.IntN(3) == 0 {
		items = append(items, modeltest.Message("commentary", a.mark("word")))
	}
	for range 1 + a.r.IntN(3) {
		t := p.Tools[a.r.IntN(len(p.Tools))]
		space := ""
		if t.Type == "namespace" {
			space, t = t.Name, t.Tools[a.r.IntN(len(t.Tools))]
		}
		args := func(key string) string {
			b, _ := json.Marshal(map[string]string{key: a.mark("call")})
			return string(b)
		}
		switch {
		case t.Hosted():
			items = append(items, codexapi.Item{Type: "web_search_call", ID: fmt.Sprint("ws_", a.n), Status: "completed",
				Action: json.RawMessage(fmt.Sprintf(`{"type":"search","query":%q}`, a.mark("search")))})
		case t.Type == "custom":
			items = append(items, modeltest.CustomCall(id(), t.Name, a.mark("call")))
		case t.Type == codexapi.ToolSearchTool:
			items = append(items, modeltest.ToolSearchCall(id(), args("query")))
		case t.Name == codexapi.ToolSearchTool:
			items = append(items, modeltest.Call(id(), t.Name, args("query")))
		case strings.Contains(string(t.Parameters), `"input"`):
			items = append(items, modeltest.Call(id(), t.Name, args("input")))
		default:
			it := modeltest.Call(id(), t.Name, args("q"))
			it.Namespace = space
			items = append(items, it)
		}
	}
	return items
}

// TestMovedWalk: a session goes on for many turns, and with another provider every now and then,
// of four: OpenAI; one that speaks Chat Completions; one that leaves out, without a word, some of
// what it does not know, as Ollama does; and one that nothing is known of. All of them write what
// they do. Turns are stopped; the effort is changed, and the model; the conversation is made short,
// by a model or by OpenAI's server, or left behind for a new window; the session goes on from an
// earlier turn. Whatever comes of it,
//
//   - no server is sent what is known not to be read there, and what is not known it has to say
//     once; no turn fails for it;
//   - all that was done is in each request, once, whoever did it;
//   - what a server was sent it is sent again, to the letter, with more after it, and when the
//     session comes back from elsewhere, too;
//   - OpenAI's is sent what there is, as it is;
//   - the user is told that the session goes on elsewhere when it does, and not else;
//   - the history does not change, and the file has the same.
func TestMovedWalk(t *testing.T) {
	var mu sync.Mutex
	total, moves, back, learned := dialect.Tally{}, 0, 0, dialect.Set(0)
	t.Run("walks", func(t *testing.T) {
		for seed := range uint64(16) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					a := &abroad{t: t, r: rand.New(rand.NewPCG(seed, 1080)), sent: map[string][]string{}, left: map[string]bool{}, total: dialect.Tally{}}
					n := a.walk(t, rand.New(rand.NewPCG(seed, 108)), seed)
					mu.Lock()
					defer mu.Unlock()
					moves += n
					back += a.back
					learned |= a.learned
					for k, n := range a.total {
						total[k] += n
					}
				})
			})
		}
	})
	t.Logf("%d moves; %s; back where the beginning was known, %d; heard from a server: %s", moves, total, back, learned)
	if want := dialect.ChatCompletions &^ dialect.SecondOutputs &^ dialect.Apart; total.Kinds()&want != want || back < 20 || !learned.Has(hosts[3].not) {
		t.Error("the walks go nowhere near")
	}
}

func (a *abroad) walk(t *testing.T, r *rand.Rand, seed uint64) (moves int) {
	reg := tools.MustRegistry(tools.ToolSearch())
	fn := func(name string, later bool) codexapi.Tool {
		return codexapi.Tool{Type: "function", Name: name, Description: name, Parameters: json.RawMessage(`{"type":"object"}`), DeferLoading: later}
	}
	those := []string{"a", "a", "b", "c"}
	on, effort := those[r.IntN(4)], ""
	make := func() Config {
		cfg := config(a)
		cfg.ID, cfg.Provider = "019b4a2e-0000-7000-8000-000000000038", a.at.name // the file's
		cfg.NotRead = a.at.told
		cfg.NoCompaction = !a.at.seals
		cfg.Engine.ModelName = on
		if effort != "" {
			cfg.Engine.Reasoning = &codexapi.Reasoning{Effort: effort}
		}
		cfg.Lookup = func(name string) models.Info {
			m := models.Info{Slug: name, ContextWindow: 25_000, EffectiveContextWindowPercent: 95, CompHash: "x", SupportsSearchTool: true}
			switch name {
			case "b":
				m.SupportsReasoningEffortUpdates, m.CompHash = true, "y"
			case "c":
				m.UseResponsesLite, m.SupportsSearchTool = true, false
			}
			return m
		}
		cfg.IncrementalTools, cfg.ToolSearchFrom = seed%2 == 0, 1
		cfg.WebSearch = websearch.Config{Mode: websearch.Live}
		if a.at.name == "ollama" || seed%3 == 0 {
			cfg.WebSearch.Mode = websearch.Disabled
		}
		cfg.Engine.Tools = append(reg.Specs(), lookup, codexapi.Tool{Type: "custom", Name: "note", Description: "note"},
			codexapi.NamespaceTool("orders", "orders", fn("refund", false), fn("list.all", false)),
			codexapi.NamespaceTool("crm", "customers", fn("find", true), fn("ban", true)))
		cfg.Engine.RunTool = nil
		cfg.Engine.RunOutput = func(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
			if call.Type == "tool_search_call" {
				return reg.RunOutput(ctx, call)
			}
			a.mu.Lock()
			wait, n := time.Duration(a.r.IntN(2_000))*time.Millisecond, a.r.IntN(300)
			a.mu.Unlock()
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return codexapi.Result{}, false
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			return codexapi.Result{Text: a.mark("output") + lines(n)}, true
		}
		cfg.AutoCompact.Ahead = compact.AheadPercent
		if a.at.seals && seed%4 < 2 {
			cfg.CompactBy = compact.ByServer
		}
		return cfg
	}
	a.at = hosts[r.IntN(len(hosts))]
	cfg := make()
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	s := Start(t.Context(), cfg)
	a.s = s
	defer func() {
		if err := s.ShutdownAndWait(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	last := "" // who answered last
	reopen := func(cut bool) {
		if err := s.ShutdownAndWait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, saved := fromFile(t, path); saved != onFile(t, s.history.ForPrompt()) {
			t.Errorf("the file has\n%.3000s\nwant\n%.3000s", saved, onFile(t, s.history.ForPrompt()))
		}
		if cut { // to go on from before some turn, but not the first
			saved, err := rollout.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			starts := threadstore.TurnStarts(saved.Lines)
			if len(starts) < 2 {
				return
			}
			at := starts[1+r.IntN(len(starts)-1)].At
			whole, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, whole[:saved.Lines[at-1].End], 0o600); err != nil {
				t.Fatal(err)
			}
			clear(a.sent)
		}
		to := hosts[r.IntN(len(hosts))]
		if to.name != a.at.name {
			for window := range a.sent {
				a.left[window] = a.left[window] || strings.HasPrefix(window, a.at.name+" ")
			}
		}
		a.at, a.refused = to, 0
		var was *Restored
		s, was = resume(t, path, make())
		a.s, last = s, elsewhereName(was.last.by)
	}
	var before []codexapi.Item
	check := func(evs []Event) {
		t.Helper()
		a.mu.Lock()
		defer a.mu.Unlock()
		items := s.history.ForPrompt()
		if n := len(before); of[engine.Compacted](evs) == nil && (len(items) < n || onFile(t, items[:n]) != onFile(t, before)) {
			t.Errorf("the history changed: %q", happened(evs))
		}
		before = items
		for _, e := range of[engine.NotRead](evs) {
			t.Errorf("a turn's event: %+v", e)
		}
		told := of[engine.Moved](evs)
		if away := last != "" && last != a.at.name && of[engine.RequestSent](evs) != nil; len(told) > 1 || (len(told) == 1) != away {
			t.Errorf("%s answered last, now it is %s: %+v", last, a.at.name, told)
		}
		for _, e := range told {
			moves++
			for k, n := range e.Rewritten {
				a.total[k] += n
			}
			if e.To == "openai" { // Chat Completions gets no thoughts at all
				a.total[dialect.PlainThoughts] += e.Thoughts
			}
		}
		last = elsewhereName(s.last.by)
	}
	for i := range 30 {
		what := r.IntN(12)
		if i == 0 {
			what = 12 // there is a file from the first turn on
		}
		switch what {
		case 0, 1, 2:
			reopen(false)
			before = s.history.ForPrompt()
		case 3:
			reopen(r.IntN(2) == 0)
			before = s.history.ForPrompt()
		case 4:
			on = those[r.IntN(4)]
			switchTo(t, s, on)
		case 5:
			effort = []string{"low", "medium", "high"}[r.IntN(3)]
			if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value(effort)}); err != nil {
				t.Fatal(err)
			}
		case 6:
			if n := r.IntN(4); n == 0 {
				evs, _ := compactNow(t, s, "")
				check(evs)
			} else if n == 1 {
				if start, err := s.StartNewWindow(context.Background()); err == nil {
					check(toEnd(t, s, start.TurnID))
				}
			}
		}
		a.mu.Lock()
		said := a.mark("user")
		file := a.mark("file")
		a.mu.Unlock()
		in := withFile(file, said)
		if r.IntN(3) > 0 {
			in = in[:1]
		}
		start, err := s.StartTurnInput(context.Background(), in, SettingsUpdate{})
		if err != nil {
			t.Fatal(err)
		}
		stop := r.IntN(6) == 0
		if stop {
			time.Sleep(time.Duration(r.IntN(10_000)) * time.Millisecond)
			submit(t, s, Interrupt{})
		}
		evs := toEnd(t, s, start.TurnID)
		if done := ended(evs); done.Err != nil && !stop {
			t.Errorf("%s, %s: %v: %q", a.at.name, on, done.Err, happened(evs))
		}
		check(evs)
	}
	return moves
}

func elsewhereName(by answerer) string {
	switch {
	case by.model == "":
		return ""
	case by.provider == "":
		return "openai"
	}
	return by.provider
}
