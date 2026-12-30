package codexapi

// Note says of one part of a message what it is, and who wrote it. kcodex
// makes it with the part, and never reads it off the words: anyone can write
// any mark, and the user does each time they paste some. A message has one for
// each part of its Content, in the same order (Item.Notes): a picture and the
// label before it are in one message, and are not the same person's. Lesson 87.
//
// It is not in a request. The server takes it, counts not one token for it, and
// the model is none the wiser: asked which of two blocks alike the user had
// pasted, gpt-6-luna could not tell, three times of three, with the notes sent
// as without. Codex sends the first half to OpenAI, and both to the models of
// Responses Lite; there are servers that speak the same API and refuse a
// request that has them (openai/codex#43733).
type Note struct {
	// Kind is what the part is, "<feature>.<name>": "user.text",
	// "environments.environment_context". Codex's ContentItemKind.
	Kind string
	By   Author
}

// Author is who wrote a part of a message: the second half of a Note. It is
// what still tells the user's words from others' where the first half is a
// name nobody knows any more, or not yet. Codex's ContentItemProvenance.
type Author struct {
	Type string
	// Namespace is the tool's, of ByTool.
	Namespace string
}

// The types of Author. They are Codex's, but for ByProgram.
const (
	ByUnknown      = "unknown"
	ByUser         = "user"
	ByHarness      = "harness"                // kcodex itself
	ByInstructions = "developer_instructions" // whoever wrote developer_instructions in config.toml
	ByAdmin        = "administrator"          // the same, of the administrator: Codex has a flag for it
	ByAgentsMD     = "agents_md"              // whoever wrote the project's rules
	ByTool         = "tool"
	// ByProgram is the program kcodex runs in, with what it brings (Lesson
	// 82). To Codex that is the harness's like the rest.
	ByProgram = "program"
)

// The Kinds of what a user says. All start with UserKind.
const (
	UserKind  = "user."
	UserText  = "user.text"
	UserImage = "user.image"
)
