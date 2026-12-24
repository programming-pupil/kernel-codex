package session

import (
	"context"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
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

// forRequests is c.Engine as a turn's requests send it: with Lookup, the
// effort, the summary, the verbosity and the tier worked out from the
// entry of the model, m, and Responses Lite if the entry says so (Lesson
// 25), and no shell tools if the entry says shell_type "disabled"
// (Lesson 50); without, c.Engine as it is. exec_command has the parameters
// that go with NoTTY (Lesson 51), Shell and NoLoginShell (Lesson 54)
// either way. It changes neither c nor what
// c points to: the Reasoning is a new one, Context kept.
func (c *Config) forRequests(m models.Info) engine.Config {
	cfg := c.Engine
	cfg.Tools = slices.Clone(cfg.Tools)
	for i, t := range cfg.Tools {
		cfg.Tools[i] = tools.Offer(t, c.NoTTY, c.commands(nil))
	}
	if c.Lookup == nil {
		return cfg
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
	if m.ShellType == models.ShellDisabled {
		withoutShell(&cfg)
	}
	return cfg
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
// without Lookup.
func (c *Config) model() models.Info {
	if c.Lookup == nil {
		return models.Info{}
	}
	return c.Lookup(c.Engine.ModelName)
}

// Model is the catalog's entry for the model in force: the one the next
// turn asks for, as the settings say now. The zero Info if the session
// has no Config.Lookup.
func (s *Session) Model() models.Info { return s.cfg.Load().model() }
