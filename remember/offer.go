package remember

// Offer is one of the rules that a yes from now on would keep, for the user to read before they
// say so.
type Offer struct {
	Words []string `json:"words"`
	// Project: it runs what the project has under that name, and that may change.
	Project bool `json:"project,omitempty"`
	// As is a command that would run by it, and Not one that the user is still asked about.
	// Both are tried before anybody reads them; "": there is none to show.
	As  string `json:"as,omitempty"`
	Not string `json:"not,omitempty"`
}
