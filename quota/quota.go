// Package quota knows what a server said of an account's limits: how much of
// them is used, when they start over, and what that is still worth by now.
//
// What a session used it can count itself (package spend). A limit it cannot:
// it is the whole account's, other programs and other computers use it up
// too, and the count is the server's. All kcodex ever has is what the server
// said last, in passing, with a reply. So everything here is a word somebody
// said at some moment, and carries that moment (Span): what was not said is
// not zero, what was said an hour ago may be otherwise by now, and what was
// said of a week that is over says nothing of this one.
//
// There are two kinds of accounts. One signed in with ChatGPT has windows: so
// many percent of five hours used, of a week (Window). One that pays by the
// API key has rates: so many requests and tokens at a time, full again within
// a minute (Rate), and a balance and limits on spending that no reply tells
// of, until one is refused (Explain). kcodex has API keys only: it reads the
// windows all the same, for a gateway of yours may send them. Lesson 90.
package quota

import "time"

// Span is when something was said: at some moment after Asked, when the
// request went out, and before Got, when the word came. The server does not
// say which: so of two words whose spans overlap nobody knows by the clock
// which one is the later.
type Span struct {
	Asked time.Time `json:"asked"`
	Got   time.Time `json:"got"`
}

// Before reports whether s was said before t was, for certain.
func (s Span) Before(t Span) bool { return !s.Got.After(t.Asked) }

// Window is a limit on how much may be used in so long a time, five hours or
// a week. How much that is, the server does not say, only how many percent of
// it are gone. Codex's RateLimitWindow.
type Window struct {
	Used float64 `json:"used_percent"` // of 100; it can be more
	// Minutes is how long the window is. 0: not said.
	Minutes int64 `json:"window_minutes,omitempty"`
	// Resets is when the window is over, and the next one starts at 0, by
	// this computer's clock, not the server's (Skew). Zero: not said.
	Resets time.Time `json:"resets,omitzero"`
	// Told is how high it was when the user was last told of it, one of
	// levels: 0, not yet.
	Told int `json:"told,omitempty"`
	Span
}

// Rate is a limit an API key has on a model: how many requests, or tokens, at
// a time. It fills up all the while: a minute later it is another number.
type Rate struct {
	Limit int64 `json:"limit"` // how many when it is full
	Left  int64 `json:"left"`
	// Full is when it is full again if nothing else is sent, by this
	// computer's clock. It is no time to try again at: OpenAI's guide says
	// not to use it for that. Zero: not said.
	Full time.Time `json:"full,omitzero"`
	Span
}

// Credits are what an account goes on with once its windows are used up.
// Codex's CreditsSnapshot.
type Credits struct {
	Has       bool   `json:"has"`
	Unlimited bool   `json:"unlimited,omitempty"`
	Balance   string `json:"balance,omitempty"` // the server's words
	Span
}

// Group is what was said of one limit, or of the limits that go together. An
// account has a few: "codex" for most models, one more for a model that has
// its own, and with an API key one for each model. nil is not said, never 0.
type Group struct {
	// ID is the server's name for it, "codex", in lower case, with _ for -.
	// "" for an API key's, which Model tells apart.
	ID    string `json:"id,omitempty"`
	Model string `json:"model,omitempty"`
	// Name is what the server would have people call it, and Plan the plan
	// the account is on. A stranger's words, made plain.
	Name string `json:"name,omitempty"`
	Plan string `json:"plan,omitempty"`

	Primary   *Window  `json:"primary,omitempty"`
	Secondary *Window  `json:"secondary,omitempty"`
	Credits   *Credits `json:"credits,omitempty"`

	Requests      *Rate `json:"requests,omitempty"`
	Tokens        *Rate `json:"tokens,omitempty"`
	ProjectTokens *Rate `json:"project_tokens,omitempty"`
}

// says reports whether there is anything in g. A name alone is nothing.
func (g Group) says() bool {
	return g.Primary != nil || g.Secondary != nil || g.Credits != nil ||
		g.Requests != nil || g.Tokens != nil || g.ProjectTokens != nil
}
