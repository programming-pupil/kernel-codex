package codexapi

// Lesson 102: the server makes a conversation short. Asked with a
// compaction_trigger at the end of the input, it answers with one item, which
// stands for all that came before it. That item is sealed: it has nothing in it
// but encrypted_content. The model reads it in the next request; nobody else can,
// neither the user nor kcodex, nor a model of another family.
//
// There are two more ways to have the server do it (OpenAI's guide to compaction).
// context_management in a request says from how many tokens on, and the server
// does it when it is due, and goes on to answer in the same stream: then it
// decides when, and nothing can be put beside the item before the model goes on.
// POST /responses/compact returns a whole new input, which is to go back as it is.
// A request in Responses Lite's way, as those to gpt-6-luna are, cannot have the
// first: "does not support server-side compaction" was the answer on 2026-12-31, a
// 400. The trigger it can.

// CompactionTrigger asks the server to make what stands before it short: the last
// item of an input, and of that request only. In a conversation it has no place.
// ("Compaction triggers are request controls, not durable response items",
// codex-rs/protocol/src/models.rs.)
func CompactionTrigger() Item { return Item{Type: "compaction_trigger"} }

// IsSealed says whether it is what the server made of a conversation. "compaction"
// is what a trigger returns; "context_compaction" Codex reads and keeps as well.
func (it Item) IsSealed() bool { return it.Type == "compaction" || it.Type == "context_compaction" }
