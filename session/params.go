package session

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 24: the settings say what the user asked for; the model's
// catalog entry says what a request sends for it. A turn takes the
// settings as it starts (Lesson 23), looks up the model they name, and
// works out its requests' parameters from that entry: so a turn after the
// model changed follows the new model's entry, its default effort and all.

// requested are the parameters the user set in c, "" for those left to
// the model.
func (c *Config) requested() models.Requested {
	st := c.Settings()
	return models.Requested{Effort: st.Effort, Summary: st.Summary, Verbosity: c.Verbosity, ServiceTier: st.ServiceTier}
}

// forRequests is requests without what went wrong, for the warmup: the
// turn says it.
func (c *Config) forRequests(m models.Info) engine.Config {
	cfg, _, _ := c.requests(m)
	return cfg
}

// ToolsFor is the tools as the requests of a turn with the model m
// describe them; with an error, m's entry has words for them that cannot
// be used, and the tools are without. Lesson 58.
func (c *Config) ToolsFor(m models.Info) ([]codexapi.Tool, error) {
	cfg, _, err := c.requests(m)
	return cfg.Tools, err
}

// DeferredFor is the tools a turn with the model m does not describe, for
// the model to look for: nil if ToolsFor has them all. Lesson 65.
func (c *Config) DeferredFor(m models.Info) []codexapi.Tool {
	_, b, _ := c.requests(m)
	return b.later
}

// Offers says which tools a turn with the model m has, by name, however it
// gets them: in its requests, looked for (DeferredFor), or from a script.
// Lesson 78: the instructions speak of no other.
func (c *Config) Offers(m models.Info) func(name string) bool {
	all, _ := c.allRequests(m)
	return func(name string) bool {
		return slices.ContainsFunc(all.Tools, func(t codexapi.Tool) bool { return t.Type != "namespace" && t.Name == name })
	}
}

// besides is what the calls of a turn find besides the tools of its
// requests: later, those the model has to look for (Lesson 65), and
// scripts, those its scripts may call, later's not among them (Lesson 70).
// Up to lesson 71 those were the requests' own; now they are whatever the
// model gets in exec, or beside it.
type besides struct{ later, scripts []codexapi.Tool }

// toolMode is how the model m gets its tools, if it can write scripts at
// all (tools.CodeMode is among them): as the program says; else as m's
// entry does, for the model was trained one way and not the other; else
// with exec beside them. In Codex the entry goes before the config: a
// feature there cannot give gpt-6-luna its tools beside exec
// (requested_tool_mode, core/src/tools/mod.rs). Lesson 71.
func (c *Config) toolMode(m models.Info) string {
	return cmp.Or(c.ToolMode, m.ToolMode, models.ToolModeCodeMode)
}

// requests is c.Engine as a turn's requests send it: with Lookup, the
// effort, the summary, the verbosity and the tier worked out from the
// entry of the model, m, and Responses Lite if the entry says so (Lesson
// 25), and no shell tools if the entry says shell_type "disabled"
// (Lesson 50), one tool to ask the user with (Lesson 62), and the entry's
// prefixes on the tools' descriptions (Lesson 58); the error says which of
// the entry's words cannot be used, and are not. Without, it is c.Engine
// as it is. exec_command has the parameters that go with NoTTY (Lesson
// 51), Shell and NoLoginShell (Lesson 54), and one way to search the web
// if WebSearch says so (withSearch), either way. Of the tools, some are
// left out, for the model to look for (withToolSearch, Lesson 65). exec, the
// tool that runs scripts, tells of them all (Lesson 70); it may be the only
// one the model gets, or not be there (toolMode, Lesson 71). It changes
// neither c nor what c points to: the Reasoning is a new one, Context kept.
func (c *Config) requests(m models.Info) (cfg engine.Config, b besides, err error) {
	cfg, err = c.allRequests(m)
	cfg.Model = c.speaks(cfg.Model) // Lesson 108
	mode := c.toolMode(m)
	if mode == models.ToolModeDirect {
		cfg.Tools = tools.WithoutScripts(cfg.Tools)
	}
	only := mode == models.ToolModeCodeModeOnly && tools.WritesScripts(cfg.Tools)
	cfg.Tools, b.later = c.withToolSearch(cfg.Tools, m, only)
	b.scripts = slices.Clone(cfg.Tools) // before exec tells of them: a script needs no description of itself
	if only {
		cfg.Tools = tools.OnlyScripts(cfg.Tools, b.later, c.chosen)
	} else {
		cfg.Tools = tools.ForScripts(cfg.Tools, b.later)
	}
	return cfg, b, err
}

// chosen says whether tool_choice names the tool name: the server looks for
// it among the request's tools, and refuses the request without.
func (c *Config) chosen(name string) bool {
	tc := c.Engine.ToolChoice
	return tc != nil && (name == tc.Function || slices.Contains(tc.Allowed, name))
}

// OnlyLooks says whether the commands that only look are all that run: nobody is asked
// about the others. Lesson 111.
func (c *Config) OnlyLooks() bool {
	nobody := c.Approvals == ApprovalsNobody || c.Approvals == ApprovalsAsk && c.Settings().Approval == ApprovalNever
	return nobody && len(c.ReadOnly.Names()) > 0
}

// allRequests is requests with all the tools there are, those that may
// wait marked (codexapi.Tool.DeferLoading): what is done to a tool for the
// model it is done to those too, before they are left out.
func (c *Config) allRequests(m models.Info) (engine.Config, error) {
	cfg := c.Engine
	cfg.Tools = slices.Clone(cfg.Tools)
	for i, t := range cfg.Tools {
		switch {
		case c.Approvals != ApprovalsOff && len(c.ReadOnly.Names()) > 0: // Lesson 111
			cfg.Tools[i] = tools.OfferListed(t, c.NoTTY, c.commands(nil), c.ReadOnly, !c.OnlyLooks())
		case c.Approvals == ApprovalsAsk: // Lesson 110
			cfg.Tools[i] = tools.OfferAsked(t, c.NoTTY, c.commands(nil))
		default:
			cfg.Tools[i] = tools.Offer(t, c.NoTTY, c.commands(nil))
		}
	}
	if c.Lookup == nil {
		cfg.Tools = c.withSearch(c.withDrawing(cfg.Tools, m), cfg.ResponsesLite)
		return cfg, nil
	}
	p := m.Params(c.requested())
	var context string
	if r := cfg.Reasoning; r != nil {
		context = r.Context
	}
	cfg.Reasoning = nil
	if p.Effort != "" || p.Summary != "" || context != "" {
		cfg.Reasoning = &codexapi.Reasoning{Effort: p.Effort, Summary: p.Summary, Context: context}
	}
	cfg.Text = nil
	if p.Verbosity != "" {
		cfg.Text = &codexapi.TextControls{Verbosity: p.Verbosity}
	}
	cfg.ServiceTier = p.ServiceTier
	cfg.ResponsesLite = m.UseResponsesLite
	if m.ApplyPatchToolType == models.ApplyPatchFreeform { // Lesson 56
		freeform(cfg.Tools)
	}
	if m.ShellType == models.ShellDisabled {
		withoutShell(&cfg)
	}
	if !m.TellsTime() { // Lesson 68
		cfg.Tools = tools.WithoutClock(cfg.Tools)
	}
	cfg.Tools = c.withDrawing(cfg.Tools, m) // Lesson 69
	var badMessage, badPrefixes, badLeft, badNew error
	cfg.Tools, badMessage = oneQuestionTool(cfg.Tools, m) // Lesson 62
	for i, t := range cfg.Tools {                         // Lessons 106 and 107
		switch words := m.ModelMessages.Tools.ContextManagement; {
		case t.Type == "function" && t.Name == "get_context_remaining":
			cfg.Tools[i], badLeft = tools.WithMessage(t, words.GetContextRemaining)
		case t.Type == "function" && t.Name == tools.NewContextName:
			cfg.Tools[i], badNew = tools.WithNewContextWords(t, words.NewContext)
		}
	}
	// last: the prefixes are for the tools as the model gets them
	cfg.Tools, badPrefixes = tools.WithPrefixes(cfg.Tools, m.ModelMessages.Tools.Prefixes)
	// Lessons 63 and 64: the server's own has no description to add to,
	// and web.run's is Codex's, in a namespace, where no prefix goes.
	cfg.Tools = c.withSearch(cfg.Tools, cfg.ResponsesLite)
	guidance, badGuidance := fragment.FilterWords(m) // Lesson 79
	if guidance.Catalog {
		cfg.FilterGuidance = guidance.Text
	}
	return cfg, errors.Join(badMessage, badLeft, badNew, badPrefixes, badGuidance)
}

// oneQuestionTool leaves the model one way to ask the user, of the two ts
// may have: request_user_input_async if the model's entry lists it, in the
// entry's words if it has any; else request_user_input, which waits. With
// both, gpt-6-luna took the one that does not wait each time it was tried,
// and wrote its arguments half in the other's form. ts is the caller's
// own, and is changed.
//
// Codex gives a model both, and the first answers only in Plan mode. As
// with freeform, a call to the one left out still runs: the history may
// hold such calls, from before the model was switched. Lesson 62.
func oneQuestionTool(ts []codexapi.Tool, m models.Info) ([]codexapi.Tool, error) {
	named := func(name string) func(codexapi.Tool) bool {
		return func(t codexapi.Tool) bool { return t.Type != "namespace" && t.Name == name }
	}
	i := slices.IndexFunc(ts, named(ask.AsyncTool))
	if i < 0 {
		return ts, nil
	}
	if !m.AsksWithoutWaiting() {
		return slices.Delete(ts, i, i+1), nil
	}
	var err error
	ts[i], err = tools.WithMessage(ts[i], m.ModelMessages.Tools.SendUserMessageAsync)
	return slices.DeleteFunc(ts, named("request_user_input")), err
}

// freeform gives the tools that have two forms, apply_patch above all, the
// custom one: the model writes its patch as it is, not in a JSON string.
// The catalog says only of apply_patch how a model wants it; one trained
// to write a patch as text writes the rest as text too. Without a catalog
// entry, or over an API without custom tools (model.Capabilities), they
// stay functions. Whichever it is, a call of either kind runs: the history
// may hold calls of the other kind, from before the model was switched,
// and a model does as it sees done. Lesson 56.
func freeform(ts []codexapi.Tool) {
	for i, t := range ts {
		if t.Type == "namespace" {
			ts[i].Tools = slices.Clone(t.Tools) // the Config's own: not to be changed
			freeform(ts[i].Tools)
		} else if t.Freeform != nil {
			ts[i] = *t.Freeform
			ts[i].DeferLoading = t.DeferLoading // Lesson 65: the same tool, which may wait or not
		}
	}
}

// withoutShell takes the tools that run commands out of cfg: the model
// does not see them, and a call to one is to a tool it does not have.
// A model whose catalog entry says shell_type "disabled" gets no shell
// tool in Codex either (add_shell_tools, core/src/tools/spec_plan.rs);
// Codex answers a call to one "unsupported call: exec_command", kcodex
// what it answers a call to any tool it does not have. Lesson 50.
func withoutShell(cfg *engine.Config) {
	shell := func(namespace, name string) bool { return namespace == "" && tools.IsShell(name) }
	cfg.Tools = slices.DeleteFunc(slices.Clone(cfg.Tools), func(t codexapi.Tool) bool { return t.Type == "function" && shell("", t.Name) })
	refuse := func(call codexapi.Item) string { return "error: unknown tool " + call.QualifiedName() }
	if run := cfg.RunOutput; run != nil { // Lesson 59: a way to run calls that is left out here gives the shell back
		cfg.RunOutput = func(ctx context.Context, call codexapi.Item) (codexapi.Result, bool) {
			if shell(call.Namespace, call.Name) {
				return codexapi.Result{Text: refuse(call)}, false
			}
			return run(ctx, call)
		}
	}
	if run := cfg.RunCall; run != nil {
		cfg.RunCall = func(ctx context.Context, call codexapi.Item) (string, bool) {
			if shell(call.Namespace, call.Name) {
				return refuse(call), false
			}
			return run(ctx, call)
		}
	}
	if run := cfg.RunTool; run != nil {
		cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
			if shell(call.Namespace, call.Name) {
				return refuse(call)
			}
			return run(ctx, call)
		}
	}
}

// model is the catalog's entry for the model c asks for; the zero Info
// without Lookup. Its window is as large as the server takes, if that is known
// to be less (Lesson 97).
func (c *Config) model() models.Info {
	var m models.Info
	if c.Lookup != nil {
		m = c.Lookup(c.Engine.ModelName)
	}
	return c.windows.on(c.Engine.ModelName, m)
}

// Model is the catalog's entry for the model in force: the one the next
// turn asks for, as the settings say now. The zero Info if the session
// has no Config.Lookup.
func (s *Session) Model() models.Info { return s.cfg.Load().model() }
