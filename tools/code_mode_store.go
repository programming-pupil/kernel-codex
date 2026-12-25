package tools

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// Lesson 73: what scripts keep for each other. The model reads what there
// is, and how much, not what is in it: it cannot use what it has forgotten,
// and it did not store it to read it.

// kept is what the model reads of the store after a script: what the script
// put there, and which keys it looked for that have nothing. A script goes
// on with undefined, and what comes of that looks right: "no orders", for a
// key misspelled, or for a session resumed since. Codex says neither.
func (t *Cells) kept(out codemode.Outcome) string {
	const most = 10
	var said []string
	if len(out.Stored) > 0 {
		said = append(said, "Stored for later scripts: "+codemode.Sizes(out.Stored, most))
	}
	if len(out.Missed) > 0 {
		said = append(said, t.missed(out.Missed[:min(len(out.Missed), most)]))
	}
	return strings.Join(said, "\n")
}

func (t *Cells) missed(keys []string) string {
	for i, k := range keys {
		keys[i] = fmt.Sprintf("%q", clip(k, 200))
	}
	said := fmt.Sprintf("load found nothing under %s, and gave the script undefined.", strings.Join(keys, ", "))
	if t == nil {
		return said // no session, and nothing is stored for longer than a script
	}
	if all := t.store.List(); len(all) > 0 {
		said += " There is: " + codemode.Sizes(all, 10) + "."
	} else {
		said += " Nothing is stored."
	}
	if t.before {
		said += " What was stored before this session was resumed, or forked, is gone: get it anew."
	}
	return said
}
