package models

// Lesson 58: words a catalog has for one model. What a tool's description
// says, it says to every model, and they do not read it alike: the same
// sentence makes one use the tool and another put off using it. The
// catalog can add to a description for the one model that needs it, and
// say so to a kcodex already installed.

// ModelMessages are the words a model's catalog entry has for it. Codex's
// has more: how it is to be told of approvals, of modes, of plugins. Only
// what kcodex reads is here.
type ModelMessages struct {
	Tools ToolMessages `json:"tools,omitzero"`
}

// ToolMessages are those about tools. In Codex's, some tools also have a
// description and parameters that take the place of their own
// (ToolMessage); kcodex has none of those tools yet.
type ToolMessages struct {
	// Prefixes go in front of the descriptions of the tools they name:
	// kcodex's own and the program's, not those in a namespace.
	// tools.WithPrefixes puts them there.
	Prefixes map[string]string `json:"functions_namespace_functions_description_prefixes,omitempty"`
}
