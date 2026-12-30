// Package models is what kcodex knows of each model: how big its context
// window is, how much of a tool's output to keep, which reasoning efforts
// it takes and which one it uses unless told, what it accepts and which
// tools suit it. Lesson 22 adds it.
//
// None of it is written into the code, model by model. It is data: a
// catalog, one entry per model, built into kcodex (models.json, next to
// this file). Codex keeps the same facts the same way, in its
// codex-models-manager crate: models.json there, one ModelInfo per model
// (protocol/src/openai_models.rs). kcodex's models.json is Codex's, cut
// down to the fields kcodex reads (gen.go); a field later lessons read is
// added to Info then, and models.json made again.
//
//go:generate go run gen.go -codex $CODEX_RS/models-manager/models.json -o models.json
package models

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Info is one model's entry in the catalog. The field names in JSON are
// Codex's. A field the catalog leaves out has Codex's default, which is
// not always Go's zero value (UnmarshalJSON).
type Info struct {
	// Slug is the model's name, as requests send it: gpt-6-luna.
	Slug string `json:"slug"`
	// DisplayName is the name a model picker shows.
	DisplayName string `json:"display_name"`
	// Visibility is whether a picker lists the model: "list", "hide" or
	// "none".
	Visibility string `json:"visibility"`
	// Priority orders the models in a picker, lowest first.
	Priority int `json:"priority"`
	// SupportedInAPI reports whether an API key may use the model, not
	// only a ChatGPT login.
	SupportedInAPI bool `json:"supported_in_api"`

	// ContextWindow is how many tokens the model reads at most: the
	// request and the reply together. 0: not given, MaxContextWindow
	// then.
	ContextWindow int64 `json:"context_window,omitempty"`
	// MaxContextWindow is the most the config may raise ContextWindow to
	// (model_context_window).
	MaxContextWindow int64 `json:"max_context_window,omitempty"`
	// AutoCompactTokenLimit is when the history is compacted, in tokens;
	// 0: at 90% of the window (AutoCompactThreshold).
	AutoCompactTokenLimit int64 `json:"auto_compact_token_limit,omitempty"`
	// CompHash names a family of models that can read what the server made of a
	// conversation for one of them, sealed ("Opaque identifier for
	// compaction-compatible model configurations"). "": not known. Lesson 98.
	CompHash string `json:"comp_hash,omitempty"`
	// EffectiveContextWindowPercent is the part of the window left for
	// the input, once room is kept for the reply: 95 unless said.
	EffectiveContextWindowPercent int64 `json:"effective_context_window_percent"`

	// TruncationPolicy is how much of a tool's output goes into the
	// history (package excerpt, Lesson 91).
	TruncationPolicy TruncationPolicy `json:"truncation_policy"`

	// DefaultReasoningLevel is the effort the model uses when none is set.
	DefaultReasoningLevel string `json:"default_reasoning_level,omitempty"`
	// SupportedReasoningLevels are the efforts the model takes, lowest
	// first.
	SupportedReasoningLevels []ReasoningLevel `json:"supported_reasoning_levels"`
	// MultiAgentReasoningEffort is what effort "ultra" stands for: Ultra
	// is a mode where agents work side by side, each at this effort
	// (ResolveEffort). Lesson 24.
	MultiAgentReasoningEffort string `json:"multi_agent_reasoning_effort,omitempty"`
	// SupportsReasoningSummaryParameter reports whether a request may send
	// reasoning.summary: true unless said.
	SupportsReasoningSummaryParameter bool `json:"supports_reasoning_summary_parameter"`
	// SupportsReasoningEffortUpdates reports whether the model reads a
	// configuration_update item in the input: a change of effort that
	// leaves the cached prefix alone. False unless said. Lesson 24.
	SupportsReasoningEffortUpdates bool `json:"supports_reasoning_effort_updates"`
	// DefaultReasoningSummary is the summary asked for when none is set:
	// "auto", "concise", "detailed" or "none". "": "auto".
	DefaultReasoningSummary string `json:"default_reasoning_summary,omitempty"`
	// SupportVerbosity reports whether a request may send text.verbosity;
	// DefaultVerbosity is what it sends when none is set.
	SupportVerbosity bool   `json:"support_verbosity"`
	DefaultVerbosity string `json:"default_verbosity,omitempty"`
	// ServiceTiers are the tiers a request for the model may ask for,
	// besides flex, which any may. Lesson 24.
	ServiceTiers []ServiceTier `json:"service_tiers"`

	// InputModalities are what the model reads: "text", "image".
	// Text and image unless said.
	InputModalities []string `json:"input_modalities"`
	// SupportsImageDetailOriginal reports whether the model takes a big
	// picture as it is: up to images.Original, not images.High. False
	// unless said. Lesson 59.
	SupportsImageDetailOriginal bool `json:"supports_image_detail_original"`
	// ShellType is how the model runs commands: ShellUnifiedExec, or
	// ShellDisabled for no shell tool.
	ShellType string `json:"shell_type"`
	// ApplyPatchToolType is how the model writes apply_patch's patches:
	// ApplyPatchFreeform, or "" for a model the catalog does not say it
	// of. Codex gives such a model no apply_patch; kcodex gives it the
	// function (Lesson 56).
	ApplyPatchToolType string `json:"apply_patch_tool_type,omitempty"`
	// ExperimentalSupportedTools are tools the catalog turns on for this
	// model, by name: each was tried with it. kcodex has one of them
	// (AsksWithoutWaiting). Lesson 62.
	ExperimentalSupportedTools []string `json:"experimental_supported_tools,omitempty"`
	// SupportsSearchTool reports whether the model knows tool_search, and
	// calls the tools it finds with it: those from GPT-5.4 on do. False
	// unless said. Lesson 65.
	SupportsSearchTool bool `json:"supports_search_tool"`
	// ToolMode is how the model gets its tools: ToolModeDirect,
	// ToolModeCodeMode or ToolModeCodeModeOnly; "": the entry does not
	// say. A mode this kcodex does not know is as if there were none: a
	// catalog from the server may be newer than the program. Lesson 71.
	ToolMode string `json:"tool_mode,omitempty"`
	// UseResponsesLite reports whether requests take the Responses API's
	// lighter form for this model.
	UseResponsesLite bool `json:"use_responses_lite"`
	// AvailableAccessPrograms, if not nil, are the access programs a
	// request for the model may ask for, as the server worked them out for
	// the account that fetched the catalog (Lesson 37). Nil: the catalog
	// does not say, which is not the same as none. The catalog built into
	// kcodex never says: it is the same for every account.
	AvailableAccessPrograms *AccessPrograms `json:"available_access_programs,omitempty"`
	// ModelMessages are words for this model (messages.go). The catalog
	// built into kcodex has none: they come from a server, or from a
	// catalog the user writes (model_catalog_json). Codex's has a system
	// prompt for each model, 8 between 14; kcodex, whose prompt is its own,
	// leaves them out (gen.go). Lessons 58, 62, 78.
	ModelMessages ModelMessages `json:"model_messages,omitzero"`

	// Origin is where this entry came from. The catalog does not say it;
	// Lookup does.
	Origin Origin `json:"-"`
}

// ReasoningLevel is one effort a model takes. Codex's
// ReasoningEffortPreset.
type ReasoningLevel struct {
	Effort      string `json:"effort"`
	Description string `json:"description,omitempty"`
}

// ServiceTier is one tier a model is served in: ID is what a request's
// service_tier says, Name and Description what a picker shows ("Fast",
// "1.5x speed"). Codex's ModelServiceTier.
type ServiceTier struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// TruncationPolicy is how much of a tool's output to keep: Limit bytes or
// Limit tokens, as Mode says.
type TruncationPolicy struct {
	Mode  string `json:"mode"`
	Limit int64  `json:"limit"`
}

// The modes of a TruncationPolicy.
const (
	Bytes  = "bytes"
	Tokens = "tokens"
)

// The shell types. Codex reads the older names, "default", "local" and
// "shell_command", as ShellUnifiedExec; so does kcodex.
const (
	ShellUnifiedExec = "unified_exec"
	ShellDisabled    = "disabled"
)

// How a model gets its tools (Info.ToolMode), Codex's ToolMode
// (protocol/src/openai_models.rs). It matters only if there is exec, the
// tool that runs scripts (tools.CodeMode, Lesson 70).
const (
	// ToolModeDirect: every tool by itself, and no scripts.
	ToolModeDirect = "direct"
	// ToolModeCodeMode: every tool by itself, and exec beside them.
	ToolModeCodeMode = "code_mode"
	// ToolModeCodeModeOnly: exec, and in it all the tools a script can
	// call. 13 of the 14 models in Codex's list have this one.
	ToolModeCodeModeOnly = "code_mode_only"
)

// ApplyPatchFreeform is the one apply_patch tool type there is: a custom
// tool, its input the patch. Codex had "function" too, until May 2026.
// Lesson 56.
const ApplyPatchFreeform = "freeform"

// Origin is where a model's entry came from. Codex's ModelOrigin.
type Origin int

const (
	// Bundled: the catalog built into kcodex.
	Bundled Origin = iota
	// ExplicitConfig: the catalog the config names (model_catalog_json).
	ExplicitConfig
	// Synthetic: no catalog knows the model; the entry is Fallback's.
	Synthetic
	// Provider: the catalog a server sent (Manager). Lesson 34.
	Provider
)

func (o Origin) String() string {
	switch o {
	case Bundled:
		return "bundled"
	case ExplicitConfig:
		return "model_catalog_json"
	case Synthetic:
		return "fallback"
	case Provider:
		return "server"
	}
	return fmt.Sprintf("Origin(%d)", int(o))
}

// UnmarshalJSON reads an entry with Codex's defaults for what it leaves
// out: a window 95% of which is usable, the summary parameter supported,
// text and images read. Go would leave them 0, false and none: a window
// with nothing usable, a model that reads nothing.
func (m *Info) UnmarshalJSON(b []byte) error {
	type plain Info // no UnmarshalJSON: no loop
	p := plain{
		EffectiveContextWindowPercent:     95,
		SupportsReasoningSummaryParameter: true,
		InputModalities:                   []string{"text", "image"},
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	switch p.ShellType {
	case "default", "local", "shell_command":
		p.ShellType = ShellUnifiedExec
	}
	switch p.ToolMode {
	case ToolModeDirect, ToolModeCodeMode, ToolModeCodeModeOnly:
	default:
		p.ToolMode = ""
	}
	if p.ModelMessages.InstructionsTemplate == nil { // Lesson 78: where it was before
		var old struct {
			BaseInstructions *string `json:"base_instructions"`
		}
		if err := json.Unmarshal(b, &old); err != nil {
			return err
		}
		p.ModelMessages.InstructionsTemplate = old.BaseInstructions
	}
	*m = Info(p)
	return nil
}

// TakesImages says whether the model reads pictures.
func (m Info) TakesImages() bool { return slices.Contains(m.InputModalities, "image") }

// TellsTime says whether the model has the tools clock.curr_time and
// clock.sleep: the catalog lists clock for it, as it does for gpt-6 and
// later. Lesson 68.
func (m Info) TellsTime() bool { return slices.Contains(m.ExperimentalSupportedTools, "clock") }

// AsksWithoutWaiting says whether the model may ask the user and go on
// without the answer: the catalog lists request_user_input_async for it, or
// send_user_message_async, the tool's name before September 2026, which
// most entries still have. Codex looks for the two the same way. Lesson 62.
func (m Info) AsksWithoutWaiting() bool {
	return slices.ContainsFunc(m.ExperimentalSupportedTools, func(name string) bool {
		return name == "request_user_input_async" || name == "send_user_message_async"
	})
}

// ResolvedContextWindow is the model's window: ContextWindow, or else
// MaxContextWindow. 0: not known.
func (m Info) ResolvedContextWindow() int64 {
	if m.ContextWindow > 0 {
		return m.ContextWindow
	}
	return m.MaxContextWindow
}

// UsableContextWindow is the part of the window left for the input:
// EffectiveContextWindowPercent of it. What a client shows as the window.
func (m Info) UsableContextWindow() int64 {
	return m.ResolvedContextWindow() * m.EffectiveContextWindowPercent / 100
}

// AutoCompactThreshold is when the history is compacted, in tokens: the
// entry's AutoCompactTokenLimit, but 90% of the window at most; with no
// limit, 90% of the window. 0: never. Codex's auto_compact_token_limit().
func (m Info) AutoCompactThreshold() int64 {
	limit := m.ResolvedContextWindow() * 9 / 10
	if limit == 0 || (m.AutoCompactTokenLimit > 0 && m.AutoCompactTokenLimit < limit) {
		return m.AutoCompactTokenLimit
	}
	return limit
}
