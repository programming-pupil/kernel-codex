// Package manual is the description of exec, taken apart: what stays as it is,
// and of each tool, and of each namespace, a piece with a name of its own.
// Lesson 86.
//
// A model that is given exec alone reads of all its tools in there (Lesson 71).
// So one tool more is another description of exec: with 20 tools and a till,
// 2,400 tokens to say what takes 45. Taken apart, it can be said that this piece
// is new, that one another, and that one gone.
//
// Codex builds its pieces as it renders the description (ExecDefinition,
// code-mode-protocol/src/description.rs), and keeps a hash of each beside the
// history. Here a description is also taken apart again (Read): what the model
// was told is read from the history, as package declared does.
package manual

import (
	"regexp"
	"slices"
	"strings"
)

// Exec is the name of the tool whose description it is.
const Exec = "exec"

// Mark ends what stays the same, and the pieces come after it.
const Mark = "Your tools. Each gives a promise of what comes after the colon:\n"

// between is what is between two pieces, and in none.
const between = "\n\n"

// Manual is a description of exec.
type Manual struct {
	// Fixed is all up to the first piece, Mark at its end: how to write a
	// script, what a script has besides the tools.
	Fixed string
	Parts []Part
}

// Part is what a description says of one tool, or of one namespace.
type Part struct {
	// Tool is the tool, by the name a script has for it: till__refund. "":
	// this is about a namespace.
	Tool string
	// Space is the namespace it is about, or the one the tool is in; "" for a
	// tool that is in none.
	Space string
	Text  string
	// Itself is the tool's name where the model calls it by itself: till.refund.
	// Read does not know it.
	Itself string
	// Later: the description leaves it out, for a script to find. A model that
	// was told of it before may have it all the same.
	Later bool

	// after is the tool that Text ends with, if Read could not tell where what
	// the namespace says is over and what the tool says begins.
	after string
}

// String is the description, all of it. A blank line is before each piece, but
// not between what a namespace says of itself and the first of its tools.
func (m *Manual) String() string {
	var b strings.Builder
	b.WriteString(m.Fixed)
	sep := "\n"
	for _, p := range m.Parts {
		if p.Later {
			continue
		}
		b.WriteString(sep + p.Text)
		if sep = between; p.Tool == "" {
			sep = "\n"
		}
	}
	return b.String()
}

// Read takes a description apart. ok is false if it is no such description, or
// one that something was cut out of.
//
// What a namespace says of itself is followed by its first tool, on the next
// line, and either may be of several lines: nothing in the text says where the
// one is over. Such a piece is both, and only a Manual that knows the two apart
// can tell whether they are what it has (same).
func Read(description string) (m *Manual, ok bool) {
	fixed, list, ok := strings.Cut(description, Mark)
	if !ok {
		return nil, false
	}
	m = &Manual{Fixed: fixed + Mark}
	if list = strings.TrimPrefix(list, "\n"); list == "" {
		return m, true
	}
	for text := range strings.SplitSeq(list, between) {
		p, ok := piece(text)
		if !ok || p.Tool == "" {
			return nil, false
		}
		if space, ok := spaceOf(text); ok {
			p.Space, p.after = space, p.Tool
			m.put(Part{Space: space, Text: text, after: p.Tool})
		}
		m.put(p)
	}
	return m, true
}

var (
	call    = regexp.MustCompile(`^tools\.([A-Za-z_$][\w$]*)\(`)
	heading = regexp.MustCompile(`^// ## ([\w-]+)(?:: |\n|$)`)
)

// piece reads text, one piece: lines of comment, whatever they say, and for a
// tool, at the end, the one that calls it.
func piece(text string) (Part, bool) {
	lines := strings.Split(text, "\n")
	last := len(lines) - 1
	for _, l := range lines[:last] {
		if !strings.HasPrefix(l, "//") {
			return Part{}, false
		}
	}
	if c := call.FindStringSubmatch(lines[last]); c != nil {
		return Part{Tool: c[1], Text: text}, true
	}
	space, ok := spaceOf(text)
	return Part{Space: space, Text: text}, ok && strings.HasPrefix(lines[last], "//")
}

func spaceOf(text string) (string, bool) {
	h := heading.FindStringSubmatch(text)
	if h == nil {
		return "", false
	}
	return h[1], true
}

func (m *Manual) find(p Part) *Part {
	i := slices.IndexFunc(m.Parts, func(q Part) bool {
		return q.Tool == p.Tool && (p.Tool != "" || q.Space == p.Space)
	})
	if i < 0 {
		return nil
	}
	return &m.Parts[i]
}

// put has p in the place of what m has of the same tool, or namespace.
func (m *Manual) put(p Part) {
	if q := m.find(p); q != nil {
		*q = p
		return
	}
	m.Parts = append(m.Parts, p)
}
