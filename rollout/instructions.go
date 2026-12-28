package rollout

// Lesson 78: what a session told the model of its work is in the first line
// of its file.

// BaseInstructions are the instructions a session started with, whole. They
// are in its history too, the first message there; but a message does not
// say that it is the instructions, nor whose. The first line does: for who
// goes on from the file, and for a history that is written anew. Codex's
// BaseInstructions (protocol/src/models.rs), in the same form.
type BaseInstructions struct {
	// Text is what the model is told, "" if its catalog entry wants it told
	// nothing.
	Text       string     `json:"text"`
	Provenance Provenance `json:"provenance"`
}

// Provenance says where instructions came from. Custom ones the user or the
// program wrote, for any model; Model ones were the prompt for one model, and
// another may have another. A session keeps them all the same: whoever tells
// it, one day, of a prompt that suits its new model has to know which of the
// two it has.
type Provenance struct {
	Type string `json:"type"` // ProvenanceCustom or ProvenanceModel
	// Model is the model a ProvenanceModel prompt was for.
	Model string `json:"model,omitempty"`
}

// The kinds of Provenance.
const (
	ProvenanceCustom = "custom"
	ProvenanceModel  = "model"
)
