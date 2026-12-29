package declared

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/manual"
)

// Lesson 86: a model that has exec alone. All its other tools are in what exec
// says of itself, and one that changes makes exec another tool, to be given anew:
// with 20 tools and a till, 2,409 tokens. But nothing about exec is another, what
// it takes and how it is called: only a piece of its description. So the piece is
// told, in a message: 123 tokens for a tool in the place of another.
//
// The model takes the message for what it is: of a tool that it had read of only
// there, or that takes other arguments now, gpt-6-luna wrote the right call, each
// time it was tried.

// execSays goes before the pieces: Codex's words (exec_tools_update_hint,
// prompts/src/model_messages/incremental_tools.rs). They do something. A tool was
// changed, and changed again, each time told in a message like this: without the
// words, gpt-6-luna called it as exec had first described it, five times of five;
// with them, as it was told last, five of five.
const execSays = "Use these definitions and namespace instructions with `functions.exec`. Each replaces its earlier version in full. Unlisted tools keep their latest definitions and `tools` methods."

// pieces is what to tell a model that has k, and exec as was, now that exec is t.
// ok is false if that cannot be told in pieces, and exec has to be given anew:
//
//   - what exec says of anything but its tools is another: how to write a script,
//     what there is in one;
//   - what the model has of it cannot be taken apart: it had exec beside its
//     tools till now, or something was cut out of the description;
//   - the pieces are longer than all of it: few tools are left of many.
//
// Codex, as of v0.172, tells the pieces and no more in the first case, and keeps
// the rest for when the history is summed up; pull request 63046 changed that.
func (k *known) pieces(was, t tool) (said []codexapi.Item, ok bool) {
	if k.manual == nil {
		return nil, false
	}
	was.Description, t.Description = k.manual.Fixed, inMarks(t.Manual.Fixed)
	if !was.same(t) {
		return nil, false
	}
	now := &manual.Manual{Fixed: t.Description, Parts: slices.Clone(t.Manual.Parts)}
	for i, p := range now.Parts {
		now.Parts[i].Text = inMarks(p.Text)
	}
	news, gone := k.manual.Changes(now)
	if len(news) > 0 {
		said = append(said, fragment.New(fragment.ExecTools, "\n"+execSays+"\n\n"+manual.Text(news)+"\n"))
	}
	if len(gone) > 0 {
		for i, name := range gone {
			gone[i] = inScripts + name
		}
		said = append(said, list(fragment.RemovedExecTools, goneTools, gone))
	}
	size := 0
	for _, it := range said {
		size += len(it.Content[0].Text)
	}
	return said, size < len(now.String())
}

// inScripts is before the name of a tool where it is called in a script.
const inScripts = "tools."

// inMarks is text as it stands in a message that tells pieces: so what exec said
// and what a message did can be compared.
func inMarks(text string) string { return fragment.Theirs(fragment.ExecTools, text) }

// hearExec takes up what pieces told the model, if items do.
func (k *known) hearExec(items []codexapi.Item) {
	if k.manual == nil {
		return // it is about an exec that was cut off
	}
	for body := range fragment.Said(items, fragment.ExecTools) {
		k.manual.Take(strings.TrimPrefix(strings.TrimSuffix(body, "\n"), "\n"))
	}
	for body := range fragment.Said(items, fragment.RemovedExecTools) {
		names := listed(body)
		k.manual.Drop(func(tool string) bool { return slices.Contains(names, inScripts+tool) })
	}
}
