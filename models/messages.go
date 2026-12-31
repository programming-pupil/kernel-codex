package models

import "maps"

// Lesson 58: words a catalog has for one model. What a tool's description
// says, it says to every model, and they do not read it alike: the same
// sentence makes one use the tool and another put off using it. The
// catalog can add to a description for the one model that needs it, and
// say so to a kcodex already installed.

// ModelMessages are the words a model's catalog entry has for it. Codex's
// has more: how it is to be told of approvals, of modes, of plugins. Only
// what kcodex reads is here; whether a text in it is used, its Rule says
// (Lesson 79).
type ModelMessages struct {
	// InstructionsTemplate, if not nil, is the system prompt for the model:
	// what a session on it starts with, whole and as it is, even if it is
	// "": the entry wants none then. nil: the entry has none, and kcodex's
	// own is used (package instructions). An older catalog has it beside
	// model_messages, as base_instructions; read, it is here
	// (Info.UnmarshalJSON). It was once a template, with a gap for the
	// personality, and has kept the name. Lesson 78.
	InstructionsTemplate *string `json:"instructions_template,omitempty"`
	// ContentFilterGuidance, if not nil, is what the model is told when a
	// content filter stops its answer. Missing, blank, or more than 512
	// bytes: kcodex's own words (fragment.FilterWords). None of the models
	// in Codex's list has it. Lesson 79.
	ContentFilterGuidance *string      `json:"content_filter_guidance,omitempty"`
	Tools                 ToolMessages `json:"tools,omitzero"`
	// TokenBudget is for the word that there is little left in the conversation. Lesson 106.
	TokenBudget TokenBudgetMessages `json:"token_budget,omitzero"`
}

// TokenBudgetMessages are when the model is told that little more goes into the conversation, and
// how. Codex's has more: what to do before a new window is started, which kcodex has not.
//
// Codex's own list has the same for each model that has any: 6,144 tokens, and words that send
// the model to the tools notes and new_context. kcodex has neither, so its list is without them
// (gen.go); and where a catalog brings such words, they are not used (fragment.LowWords).
type TokenBudgetMessages struct {
	// ReminderThresholdTokens is with how many tokens left; 0: the entry does not say.
	ReminderThresholdTokens int64 `json:"reminder_threshold_tokens,omitempty"`
	// ReminderMessageTemplate is what it is told, with {n_remaining} where the number goes.
	ReminderMessageTemplate *string `json:"reminder_message_template,omitempty"`
}

// ToolMessages are those about tools.
type ToolMessages struct {
	// Prefixes go in front of the descriptions of the tools they name:
	// kcodex's own and the program's, not those in a namespace.
	// tools.WithPrefixes puts them there.
	Prefixes map[string]string `json:"functions_namespace_functions_description_prefixes,omitempty"`
	// SendUserMessageAsync takes the place of what request_user_input_async
	// says of itself; the key is the name the tool had before September
	// 2026. Codex's catalog can do the same to other tools, which kcodex
	// has not yet. Lesson 62.
	SendUserMessageAsync *ToolMessage `json:"send_user_message_async,omitempty"`
	// ContextManagement is for the tools about the conversation itself. Lesson 106.
	ContextManagement ContextManagementMessages `json:"context_management,omitzero"`
}

// ContextManagementMessages are for get_context_remaining, and for new_context (Lesson 107), under
// Codex's keys. Codex's catalog has words for neither, up to rust-v0.172.0.
type ContextManagementMessages struct {
	GetContextRemaining *ToolMessage `json:"get_context_remaining,omitempty"`
	NewContext          *ToolMessage `json:"new_context,omitempty"`
}

// ToolMessage takes the place of a tool's own words, where a prefix goes
// in front of them. tools.WithMessage puts it there. Lesson 62.
type ToolMessage struct {
	// Description, if not nil, is the tool's description, even if it is
	// "": the entry wants none then, not the tool's own.
	Description *string `json:"description,omitempty"`
	// Parameters, if not nil, is the tool's schema: JSON, in a string. It
	// changes what the model is told, not what the tool takes.
	Parameters *string `json:"parameters,omitempty"`
}

// clone is m with its own map and messages. What a message points to is
// text nobody changes.
func (m ToolMessages) clone() ToolMessages {
	m.Prefixes = maps.Clone(m.Prefixes)
	for _, t := range []**ToolMessage{&m.SendUserMessageAsync, &m.ContextManagement.GetContextRemaining, &m.ContextManagement.NewContext} {
		if *t != nil {
			c := **t
			*t = &c
		}
	}
	return m
}
