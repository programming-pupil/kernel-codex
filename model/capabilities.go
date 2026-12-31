package model

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 31: what a Model cannot carry, the engine must know before it
// asks. A Model that refuses (Unsupported) keeps nothing from being lost
// on the way, but the turn fails; better the session never asks. So a
// Model says what it can carry, and the session asks for no more: the
// model's catalog entry says what the model takes, the Model's
// capabilities what its API carries, and a request gets what both allow.
// Codex has the same upper bound on each provider (ProviderCapabilities
// in model-provider/src/capabilities.rs): its reasoning summaries, web
// search, image generation and remote compaction.

// Capabilities are the features of the Responses API that a Model's API
// carries, of those the session uses. The lessons that use more add them.
type Capabilities struct {
	// API names the API, for the user's warnings.
	API string
	// ReasoningSummaries: a request may ask for a summary of the
	// reasoning (reasoning.summary). Lesson 24.
	ReasoningSummaries bool
	// ResponsesLite: a request may go in Responses Lite's way. Lesson 25.
	ResponsesLite bool
	// EffortUpdates: a change of effort may go as a configuration_update
	// item, the request's own effort kept. Lesson 24.
	EffortUpdates bool
	// CustomTools: a tool may be a custom one, its input text. Lesson 56.
	CustomTools bool
	// ToolImages: a tool's result may hold images. Lesson 59.
	ToolImages bool
	// WebSearch: the server has a web_search tool of its own to run.
	// Lesson 63.
	WebSearch bool
	// ToolSearch: the model may look for tools with tool_search, and a
	// tool_search_output gives them to it. Lesson 65.
	ToolSearch bool
	// Compaction: the server makes a conversation short itself, asked with a
	// compaction_trigger. Which servers do, the provider says besides
	// (provider.Info.Compacts). Lesson 102.
	Compaction bool
	// Encrypted: a request may carry what only a server can read, the thoughts of a model
	// and what a server made of a conversation. Lesson 103.
	Encrypted bool
	// NotRead is what of a conversation the API has no place for: Translated writes it
	// another way. The fields above say what a session is not to ask for from here on; this,
	// what becomes of what it has asked for elsewhere. Lesson 108.
	NotRead dialect.Set
}

// AllCapabilities are the Responses API's: all of them.
var AllCapabilities = Capabilities{API: "Responses", ReasoningSummaries: true, ResponsesLite: true, EffortUpdates: true,
	CustomTools: true, ToolImages: true, WebSearch: true, ToolSearch: true, Compaction: true, Encrypted: true}

// Capable is a Model that says what its API carries.
type Capable interface {
	Capabilities() Capabilities
}

// CapabilitiesOf is what m's API carries: m's own say, or, for a Model
// that does not say (Responses, Streaming, a fake), AllCapabilities.
func CapabilitiesOf(m Model) Capabilities {
	if c, ok := m.(Capable); ok {
		return c.Capabilities()
	}
	return AllCapabilities
}

// Capabilities: Chat Completions has none of them. Lesson 31.
func (Chat) Capabilities() Capabilities {
	return Capabilities{API: "Chat Completions", NotRead: dialect.ChatCompletions}
}

// Limit is info as far as c allows: what the catalog says the model
// takes and c does not carry is turned off. The session follows the
// entry it gets, so it never asks for it: no summary in the request,
// tools in the tools field and not Responses Lite's item, all of them and
// no tool_search, a change of effort in the request's effort and not in an
// item, apply_patch as a function. (Codex does the last for Google's
// Vertex, whose Responses API has no custom tools: there the model gets no
// apply_patch at all.)
func (c Capabilities) Limit(info models.Info) models.Info {
	info.SupportsReasoningSummaryParameter = info.SupportsReasoningSummaryParameter && c.ReasoningSummaries
	info.UseResponsesLite = info.UseResponsesLite && c.ResponsesLite
	info.SupportsReasoningEffortUpdates = info.SupportsReasoningEffortUpdates && c.EffortUpdates
	info.SupportsSearchTool = info.SupportsSearchTool && c.ToolSearch // Lesson 65
	if !c.CustomTools {
		info.ApplyPatchToolType = ""
	}
	return info
}

// Warnings say what of r, the settings the user set, the requests leave
// out because c does not carry it: a summary of the reasoning. The rest
// changes how a request is written, not what the user gets.
func (c Capabilities) Warnings(r models.Requested) []string {
	if !c.ReasoningSummaries && r.Summary != "" && r.Summary != models.SummaryNone {
		return []string{fmt.Sprintf("model_reasoning_summary = %q is ignored: the %s API has no summaries of the reasoning", r.Summary, c.API)}
	}
	return nil
}
