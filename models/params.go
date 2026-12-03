package models

import (
	"cmp"
	"fmt"
)

// Lesson 24: what a request asks for, model by model. The user sets an
// effort, a summary, a verbosity, a service tier, or leaves them; the
// model's entry says what each comes to: its own default for what is not
// set, a value it takes for an alias, nothing at all for what it does
// not take. Codex decides it the same way, for each request, from the
// entry of the model that request asks for (build_reasoning and
// build_responses_request in core/src/client.rs): change the model, and
// what is not set follows the new model's entry.

// Requested are the settings a request starts from, as the user set them:
// "" for what they did not set. Codex's keys: model_reasoning_effort,
// model_reasoning_summary, model_verbosity, service_tier.
type Requested struct {
	Effort      string
	Summary     string
	Verbosity   string
	ServiceTier string
}

// Params are what a request for the model sends: reasoning.effort,
// reasoning.summary, text.verbosity, service_tier. "" leaves the field
// out.
type Params struct {
	Effort      string
	Summary     string
	Verbosity   string
	ServiceTier string
}

// The summaries a request may ask for. SummaryNone asks for none, and is
// never sent.
const (
	SummaryAuto     = "auto"
	SummaryConcise  = "concise"
	SummaryDetailed = "detailed"
	SummaryNone     = "none"
)

// Summaries are the values model_reasoning_summary takes.
var Summaries = []string{SummaryAuto, SummaryConcise, SummaryDetailed, SummaryNone}

// The service tiers kcodex knows by name. TierDefault is no tier: it asks
// for the standard one, and is never sent. Codex calls it a sentinel
// (SERVICE_TIER_DEFAULT_REQUEST_VALUE, protocol/src/config_types.rs); it
// is how a user says "not the fast one" when a client would otherwise
// pick that one for them.
const (
	TierDefault  = "default"
	TierPriority = "priority"
	TierFlex     = "flex"
)

// NormalizeServiceTier turns what a user may write for a tier into what a
// request says: "fast", the name Codex shows, is "priority".
func NormalizeServiceTier(tier string) string {
	if tier == "fast" {
		return TierPriority
	}
	return tier
}

// Params says what a request for m sends, given what the user set:
//
//   - the effort: r.Effort, or else the model's default; then an alias is
//     resolved (ResolveEffort);
//   - the summary: r.Summary, or else the model's default: "none" for
//     every model in the built-in catalog, "auto" for an entry that does
//     not say, Fallback's among them; sent only if the model takes the
//     parameter, and never "none";
//   - the verbosity: r.Verbosity, or else the model's default, only if
//     the model takes it (Warnings says so if it does not);
//   - the service tier: r.ServiceTier, if the model lists it, or it is
//     flex; never TierDefault.
func (m Info) Params(r Requested) Params {
	var p Params
	p.Effort = m.ResolveEffort(cmp.Or(r.Effort, m.DefaultReasoningLevel))
	if s := cmp.Or(r.Summary, m.DefaultReasoningSummary, SummaryAuto); m.SupportsReasoningSummaryParameter && s != SummaryNone {
		p.Summary = s
	}
	if m.SupportVerbosity {
		p.Verbosity = cmp.Or(r.Verbosity, m.DefaultVerbosity)
	}
	if t := NormalizeServiceTier(r.ServiceTier); t != TierDefault && m.SupportsServiceTier(t) {
		p.ServiceTier = t
	}
	return p
}

// Warnings says which of the settings in r a request for m leaves out,
// though the user set them: a verbosity the model does not take, a tier
// it does not list. The words are Codex's: it logs the first for each
// request, and tells the user the second when the session starts
// (unsupported_service_tier_warning in core/src/session/mod.rs).
func (m Info) Warnings(r Requested) []string {
	var w []string
	if r.Verbosity != "" && !m.SupportVerbosity {
		w = append(w, fmt.Sprintf("model_verbosity is set but ignored as the model does not support verbosity: %s", m.Slug))
	}
	if t := NormalizeServiceTier(r.ServiceTier); t != "" && t != TierDefault && !m.SupportsServiceTier(t) {
		w = append(w, fmt.Sprintf("Configured service tier `%s` is not advertised as supported for model `%s` and will be omitted from requests.", t, m.Slug))
	}
	return w
}

// ResolveEffort turns an effort into what a request sends for m. Two of
// them are not the API's words, and stand for something else:
//
//   - "ultra" is a mode, agents working side by side: a request sends
//     the effort each works at, m.MultiAgentReasoningEffort; without one,
//     "max" if m takes it, or else the highest effort m takes, or else
//     "medium";
//   - "persistent" is what the API calls "disabled".
//
// Any other effort goes as it is, one m does not list too: the model has
// the last word. Codex's resolve_reasoning_effort
// (protocol/src/openai_models/reasoning_effort.rs) does the same.
func (m Info) ResolveEffort(effort string) string {
	switch effort {
	case "ultra":
		if e := m.MultiAgentReasoningEffort; e != "" && e != "ultra" && m.takes(e) {
			return e
		}
		if m.takes("max") {
			return "max"
		}
		for i := len(m.SupportedReasoningLevels) - 1; i >= 0; i-- {
			if e := m.SupportedReasoningLevels[i].Effort; e != "ultra" {
				return e
			}
		}
		return "medium"
	case "persistent":
		return "disabled"
	}
	return effort
}

// takes reports whether effort is one m lists.
func (m Info) takes(effort string) bool {
	for _, l := range m.SupportedReasoningLevels {
		if l.Effort == effort {
			return true
		}
	}
	return false
}

// SupportsServiceTier reports whether a request for m may ask for tier:
// flex always, since it is the API's to offer whatever the catalog says;
// any other tier only if m lists it. Codex's supports_service_tier.
func (m Info) SupportsServiceTier(tier string) bool {
	if tier == TierFlex {
		return true
	}
	for _, t := range m.ServiceTiers {
		if t.ID == tier {
			return true
		}
	}
	return false
}
