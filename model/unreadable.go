package model

import (
	"errors"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dialect"
)

// Lesson 103: a conversation has things in it that only a server can read: what the model
// thought (Item.EncryptedContent of a "reasoning"), and what the server made of a
// conversation that got long (Item.IsSealed). It opens them each time the conversation is
// sent. If it cannot, it answers with a 400, to this request and to every one after it, for
// they all have the thing in them. Nothing is wrong with the user's words, and the same
// conversation without that thing goes through.

// The codes for it. OpenAI has them in its guide to error codes, and Codex in no place at
// all (v0.172): there such a session is stuck (openai/codex#71467, #53713).
const (
	// codeIncompatible: the server made it short with a model of another family. Its param
	// is "model", and it does not say which item.
	codeIncompatible = "compaction_model_incompatible"
	// codeInvalid: it does not open. Made by another server, or with a key of another
	// organization, or changed on the way. The same code for both kinds of thing.
	codeInvalid = "invalid_encrypted_content"
)

// Unreadable is what a server said of a thing in the request that it cannot open.
type Unreadable struct {
	// Sealed: it is what the server made of a conversation, by the code alone. false: it
	// may be either kind; Names may tell.
	Sealed bool
	words  string
}

// AsUnreadable says whether err means that the server could not open something in the
// request that only a server can. It goes by the codes, and not by the words: "could not be
// verified" is said of other things, too. Or it says that it does not know the type of what a
// server made of a conversation, as it says of any other type.
func AsUnreadable(err error) (Unreadable, bool) {
	var code, words string
	var ae *codexapi.APIError
	var se *codexapi.StreamError
	switch {
	case errors.As(err, &ae):
		code, words = ae.Code, ae.Message+" "+ae.Param
	case errors.As(err, &se):
		code, words = se.Code, se.Message
	}
	if typ := dialect.UnknownType(err); (codexapi.Item{Type: typ}).IsSealed() {
		// It does not know that there is such a thing: openai/codex#26493. Lesson 108.
		return Unreadable{Sealed: true, words: words}, true
	}
	if code != codeIncompatible && code != codeInvalid {
		return Unreadable{}, false
	}
	return Unreadable{Sealed: code == codeIncompatible, words: words}, true
}

// Names says whether the server named it, by its id: "The encrypted content for item
// rs_0a1b… could not be verified". The first that it comes to is the one it names, and no
// other. An item without an id it cannot name.
func (u Unreadable) Names(it codexapi.Item) bool {
	return it.NamedIn(u.words)
}
