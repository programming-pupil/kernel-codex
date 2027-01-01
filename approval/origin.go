package approval

// Lesson 114: where what is to run was first said, if it was not by the user.

// Origin is a piece of what is to run that the user never said, and that was there to
// read before the model wrote it: in a file, in what a command printed, on a page. Package
// provenance finds it, by comparing; nobody is asked, and no model. It is for the person
// who is to agree, and not for the model (Request).
//
// That there is none says nothing. The model may have put it in other words, or it may
// have had the idea from what it read, and written the command itself.
type Origin struct {
	// Text is the piece, as it is in what is to run: a command of the line, an address, a
	// long word. Or, if Site, the site of an address that is not itself anywhere.
	Text string `json:"text"`
	Site bool   `json:"site,omitempty"`
	From From   `json:"from"`
	// Of FromTool: the tool, and what it was called for, the command or the path; "" if
	// that cannot be told.
	Tool string `json:"tool,omitempty"`
	Call string `json:"call,omitempty"`
	// File, if not "", is the one of the files named in Call, a command, that has it in it,
	// as it is now.
	File string `json:"file,omitempty"`
}

// From is whose words they are in which a piece was first said.
type From string

const (
	// FromTool: a tool returned it. Who wrote it, nobody knows: what a command prints may
	// be from anywhere.
	FromTool From = "tool"
	// FromRules: it is in the rules of a project that the user has not said they trust.
	FromRules From = "agents_md"
	// FromSummary: it is in the summary that the model wrote of what was said before. Where
	// it was from is not to be known any more.
	FromSummary From = "summary"
)
