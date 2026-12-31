package handoff

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/excerpt"
)

// The draft: a Brief as a text that a person reads and changes before it is used. Whoever
// writes under a heading speaks in the voice of that heading, and in no other: so a wish of
// theirs goes under one of the first two, and what they change in the notes stays a note.
//
// So it has to be plain under which heading a line stands. A heading that was translated, or
// taken out, would hand what the model wrote to the one before it, and that is the user's: Parse
// asks then, and does not guess.
const (
	title        = "# Hand-off"
	jobHeading   = "Job"
	saidHeading  = "What I said before, and still holds"
	notesHeading = "Notes of the model that handed off"
	fromHeading  = "Where this comes from"

	mark    = "<!-- kcodex:" // starts what kcodex says to the reader: no part of the Brief
	markEnd = "-->"
	facts   = mark + "from " // and this, what it reads back
)

// Markdown is b as a draft.
func (b *Brief) Markdown() string {
	var w strings.Builder
	w.WriteString(title + "\n\n")
	remark(&w, "What stands under a heading is said in that voice. What you want, write under the first two: they are yours, and the model goes by them. The notes are the old session's model's, and are told as such. Leave the four headings as they are; there may be nothing under one.")
	fmt.Fprintf(&w, "\n## %s\n\n%s\n", jobHeading, shield(strings.TrimSpace(b.Job)))
	fmt.Fprintf(&w, "\n## %s\n", saidHeading)
	if len(b.Said) > 0 {
		w.WriteString("\n" + shield(list(b.Said)) + "\n")
	}
	if len(b.Left) > 0 {
		w.WriteString("\n")
		remark(&w, "You said this as well, and the model did not take it over. If something of it still holds, move it out of here:\n"+list(b.Left))
	}
	fmt.Fprintf(&w, "\n## %s\n", notesHeading)
	if b.Wrote != "" {
		w.WriteString("\n" + shield(strings.TrimSpace(b.Wrote)) + "\n")
	}
	fmt.Fprintf(&w, "\n## %s\n\n", fromHeading)
	remark(&w, "What kcodex knows by itself. To change it here changes nothing.")
	w.WriteString("\n" + shield(b.From.String()) + "\n\n")
	j, _ := json.Marshal(b.From) // it has no > in it as such: the comment ends where it should
	w.WriteString(facts + string(j) + " " + markEnd + "\n")
	return w.String()
}

func remark(w *strings.Builder, text string) {
	end := " "
	if strings.Contains(text, "\n") {
		end = "\n" // by itself: its last line can be moved out as the others can
	}
	w.WriteString(mark + " " + strings.ReplaceAll(text, markEnd, "-- >") + end + markEnd + "\n")
}

// ErrNoJob: a draft says nothing of what is to be done.
var ErrNoJob = errors.New("the hand-off has no job: say what is to be done under \"## " + jobHeading + "\"")

// headings are all there are, in their order.
var headings = []string{jobHeading, saidHeading, notesHeading, fromHeading}

// heading is which of them line is, "" if it is none, and what it says if it is another.
func heading(line string) (name, other string) {
	text, ok := strings.CutPrefix(line, "## ")
	if !ok {
		return "", ""
	}
	text = strings.Join(strings.Fields(text), " ")
	for _, h := range headings {
		if strings.EqualFold(text, h) {
			return h, ""
		}
	}
	return "", text
}

// Parse is the Brief that a draft says, as it is now.
//
// A draft with none of the headings is an error, and not a job with a long text: somebody
// gave another file. So is one that kcodex wrote and that has lost a heading, and a line that
// stands where it is in nobody's voice: nothing the user wrote is passed over, and nothing is
// taken for theirs that may not be. A person may write one from the start, with "## Job"
// alone.
func Parse(draft string) (*Brief, error) {
	b := &Brief{}
	draft = strings.ReplaceAll(draft, "\r\n", "\n")
	ours := strings.Contains("\n"+draft, "\n"+mark) // kcodex wrote it
	draft, from, after, err := withoutRemarks(draft)
	if err != nil {
		return nil, err
	}
	if from != "" {
		if err := json.Unmarshal([]byte(from), &b.From); err != nil {
			return nil, fmt.Errorf("the hand-off's last line, which kcodex wrote for itself, is damaged: %w", err)
		}
	}
	under, at, above := map[string]string{}, "", ""
	for line := range strings.Lines(draft) {
		name, other := heading(line)
		if name != "" {
			if _, twice := under[name]; twice {
				return nil, fmt.Errorf("the hand-off has %q twice", "## "+name)
			}
			at, under[name] = name, ""
			continue
		}
		if other != "" && at == saidHeading {
			// What comes after it was said by whoever it says, and that is not to be read here.
			return nil, fmt.Errorf("the hand-off has %q under %q: whose words come after it? Its headings are %s; for one of your own there, write ###", "## "+other, "## "+at, listed())
		}
		if at == "" {
			if !strings.EqualFold(strings.TrimSpace(line), title) {
				above += line
			}
			continue
		}
		under[at] += unshield(line)
	}
	if len(under) == 0 {
		return nil, errors.New("this is no hand-off: it has none of the headings")
	}
	if _, ok := under[fromHeading]; ok {
		ours = true // who writes one from the start has no use for it
	}
	for _, h := range headings {
		if _, ok := under[h]; !ok && ours {
			return nil, fmt.Errorf("the hand-off has no %q any more, so it cannot be told whose words are whose: put the heading back, in these words; there may be nothing under it", "## "+h)
		}
	}
	for _, stray := range []struct{ text, where string }{{above, "above the first heading"}, {after, "below its last line"}} {
		if text := strings.TrimSpace(stray.text); text != "" {
			return nil, fmt.Errorf("the hand-off says %q %s, where nobody would read it: move it under %q, or under %q", excerpt.Middle(text, excerpt.InTokens(30)), stray.where, "## "+jobHeading, "## "+saidHeading)
		}
	}
	if b.Job = strings.TrimSpace(under[jobHeading]); b.Job == "" {
		return nil, ErrNoJob
	}
	b.Said, b.Wrote = unlist(under[saidHeading]), strings.TrimSpace(under[notesHeading])
	return b, nil
}

func listed() string {
	var all []string
	for _, h := range headings {
		all = append(all, fmt.Sprintf("%q", "## "+h))
	}
	return strings.Join(all, ", ")
}

// withoutRemarks is draft without what kcodex says in it to the reader, and what it wrote for
// itself, "" if somebody took that out; after is what comes below that.
func withoutRemarks(draft string) (rest, from, after string, err error) {
	var b strings.Builder
	for {
		before, tail, ok := strings.Cut("\n"+draft, "\n"+mark)
		b.WriteString(strings.TrimPrefix(before+"\n", "\n"))
		if !ok {
			return strings.TrimSuffix(b.String(), "\n"), from, "", nil
		}
		text, more, closed := strings.Cut(tail, markEnd)
		if !closed {
			return "", "", "", fmt.Errorf("the hand-off has %q without %q after it: where does that end?", mark, markEnd)
		}
		if f, is := strings.CutPrefix(text, strings.TrimPrefix(facts, mark)); is {
			from = f
			if !strings.Contains(more, "\n## ") { // else somebody moved the sections about
				return b.String(), from, more, nil
			}
		}
		draft = strings.TrimPrefix(more, "\n")
	}
}

// shield has no line of text taken for one of the draft's own: a \ goes before it.
// unshield takes it away from one that has it.
func shield(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if special(strings.TrimLeft(l, `\`)) {
			lines[i] = `\` + l
		}
	}
	return strings.Join(lines, "\n")
}

func unshield(line string) string {
	if s, ok := strings.CutPrefix(line, `\`); ok && special(strings.TrimLeft(s, `\`)) {
		return s
	}
	return line
}

func special(line string) bool {
	return strings.HasPrefix(line, "## ") || strings.HasPrefix(line, mark)
}

// unlist reads back what list wrote, or what a person made of it: each "- " at the start of a
// line begins another; lines before the first are one by themselves.
func unlist(text string) (said []Said) {
	var one []string
	flush := func() {
		if s := strings.TrimSpace(strings.Join(one, "\n")); s != "" {
			said = append(said, Said{Text: s})
		}
		one = nil
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		if rest, ok := strings.CutPrefix(line, "- "); ok {
			flush()
			one = []string{rest}
			continue
		}
		one = append(one, strings.TrimPrefix(line, "  "))
	}
	flush()
	return said
}
