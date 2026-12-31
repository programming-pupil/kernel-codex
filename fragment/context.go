package fragment

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 82: what a program brings with a turn (package hostcontext), under a
// name of its own, the key: the file that is open, the ticket the user looks
// at. The marks are made of the key; so there is no Kind for each.

// externalPrefix starts the name of the marks of what is from outside.
const externalPrefix = "external_"

// brought starts the name, in the notes, of what a program brought; the key
// follows. Codex's (context-fragments/src/additional_context.rs).
const brought = "additional_content."

// HostContext is the message that tells of text, under key: a developer's if
// it is trusted, the program's own words; else the user's, External.
func HostContext(key, text string, trusted bool) codexapi.Item {
	it := codexapi.UserMessage(External(key, text))
	if trusted {
		it = codexapi.DeveloperMessage(keyed(key, text))
	}
	it.Notes = []codexapi.Note{{Kind: brought + key, By: codexapi.Author{Type: codexapi.ByProgram}}}
	return it
}

// IsHostContext says whether it reads like a HostContext of key: by the role and
// the marks, which is all the model has to go by. Whether a program brought it
// is for IsBrought to say.
func IsHostContext(it codexapi.Item, key string, trusted bool) bool {
	role, name := User, externalPrefix+key
	if trusted {
		role, name = Developer, key
	}
	return it.Type == "message" && it.Role == role && len(it.Content) == 1 &&
		strings.HasPrefix(it.Content[0].Text, "<"+name+">") && strings.HasSuffix(it.Content[0].Text, "</"+name+">")
}

// IsBrought says whether a program brought it, which IsHostContext of some key,
// or somebody else wrote it to look so. One without notes, from the file of a
// kcodex before Lesson 87, is what it looks like.
func IsBrought(it codexapi.Item) bool {
	_, ok := HostKey(it)
	return ok || it.Notes == nil
}

// HostContextGone is the message that says what was told under key does not
// hold any more. Codex says nothing of it: the file the user has closed is
// still the open one for the model. (gpt-6-luna, asked which file is open,
// named the closed one, 2 of 2; told this, it said none was, 2 of 2.)
func HostContextGone(key string) codexapi.Item {
	return New(ContextGone, "\nThe previously provided \""+key+"\" context no longer applies.\n")
}

// HostKey is the key of what a program brought, if that is what it is: by its
// note, or because it is a tool's output nobody asked for, which no user can
// send.
func HostKey(it codexapi.Item) (string, bool) {
	if it.IsContextOutput() && it.Namespace == codexapi.ContextNamespace {
		return it.Name, true
	}
	if len(it.Notes) != 1 {
		return "", false
	}
	return strings.CutPrefix(it.Notes[0].Kind, brought)
}

// HostText is the text of it, what a program brought (HostKey), as the program gave it: but
// for an end of the marks in it, which is as keyed has left it. Lesson 100.
func HostText(it codexapi.Item) string {
	if it.IsContextOutput() || len(it.Content) == 0 {
		return it.Output
	}
	_, text, _ := strings.Cut(it.Content[0].Text, ">")
	if i := strings.LastIndex(text, "</"); i >= 0 {
		text = text[:i]
	}
	return text
}

// What kcodex itself brings the way a program does, under these keys, for it is not
// its to say: words of the model's, or of a script's. Lesson 99.
const (
	StartedEarlier = "started_earlier" // what the model has going (worldstate.Started)
	ScriptSays     = "script_says"     // what a script said whose call is gone
	HadEarlier     = "had_earlier"     // what the model can have again (worldstate.Had). Lesson 100.
	HandoffNotes   = "handoff_notes"   // what the model of another session wrote down for this one (package handoff). Lesson 109.
)

// Own says whether kcodex itself brings something under key, and no program.
func Own(key string) bool {
	return key == StartedEarlier || key == ScriptSays || key == HadEarlier || key == HandoffNotes
}

// Reserved says whether key would make marks that kcodex uses for something
// else, or is one it brings something under itself.
func Reserved(key string) bool {
	return strings.HasPrefix(key, externalPrefix) || Own(key) ||
		slices.ContainsFunc(specs, func(s Spec) bool { return s.Open == "<"+key+">" })
}

// IsExternal says whether text is External's, of any key.
func IsExternal(text string) bool {
	name, _, ok := strings.Cut(text, ">")
	return ok && strings.HasPrefix(name, "<"+externalPrefix) && strings.HasSuffix(text, "</"+name[1:]+">")
}

// External is text between the marks of something from outside, in a message of
// the user's, for a model or an API that takes no tool output without a call.
// Codex's ContextualUserFragment (context-fragments/src/additional_context.rs).
func External(key, text string) string { return keyed(externalPrefix+key, text) }

// keyed is text between the marks of name. A closing mark in text is spelled
// another way: whoever wrote the page could end the frame there, and go on in
// the user's voice. That stops the letter of it, and a model does not read by
// the letter: it is still for the model to see through the page. Codex leaves
// text as it is ("Values are not escaped", openai/codex#24154).
func keyed(name, text string) string {
	return "<" + name + ">" + noEnd(name, text) + "</" + name + ">"
}

func noEnd(name, text string) string {
	return strings.ReplaceAll(text, "</"+name+">", "<\\/"+name+">")
}

// Theirs is text, someone else's words, for New to put between the marks of k,
// which has some: a closing mark in it is spelled another way, as for what a
// program brings. Lesson 84.
func Theirs(k Kind, text string) string { return noEnd(string(k), text) }
