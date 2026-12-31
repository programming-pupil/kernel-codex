package model

import (
	"errors"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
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
// verified" is said of other things, too.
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
	if code != codeIncompatible && code != codeInvalid {
		return Unreadable{}, false
	}
	return Unreadable{Sealed: code == codeIncompatible, words: words}, true
}

// Names says whether the server named it, by its id: "The encrypted content for item
// rs_0a1b… could not be verified". The first that it comes to is the one it names, and no
// other. An item without an id it cannot name.
func (u Unreadable) Names(it codexapi.Item) bool {
	if it.ID == "" {
		return false
	}
	for rest := u.words; ; {
		i := strings.Index(rest, it.ID)
		if i < 0 {
			return false
		}
		before, after := rest[:i], rest[i+len(it.ID):]
		if !inID(before, len(before)-1) && !inID(after, 0) {
			return true
		}
		rest = after
	}
}

// inID says whether the byte of s at i could be a part of an id: cmp_1 is not named where
// cmp_12 is.
func inID(s string, i int) bool {
	if i < 0 || i >= len(s) {
		return false
	}
	c := s[i]
	return c == '_' || c == '-' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
