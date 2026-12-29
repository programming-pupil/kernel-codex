package manual

import (
	"slices"
	"strings"
)

// Take adds what text says, pieces with a blank line between them, each in the
// place of what m had of the same tool, or namespace. What is no piece is left
// out.
func (m *Manual) Take(text string) {
	for one := range strings.SplitSeq(text, between) {
		if p, ok := piece(one); ok {
			m.put(p)
		}
	}
}

// Drop takes the tools out that gone names.
func (m *Manual) Drop(gone func(tool string) bool) {
	m.Parts = slices.DeleteFunc(m.Parts, func(p Part) bool { return p.Tool != "" && gone(p.Tool) })
}

// Has says whether the tool that is called itself outside of scripts is in m, or
// is there to be looked for. A nil m has none.
func (m *Manual) Has(itself string) bool {
	return m != nil && slices.ContainsFunc(m.Parts, func(p Part) bool { return p.Tool != "" && p.Itself == itself })
}

// HasSpace is Has for a namespace: whether one tool of it is.
func (m *Manual) HasSpace(name string) bool {
	return m != nil && slices.ContainsFunc(m.Parts, func(p Part) bool { return p.Tool != "" && p.Space == name })
}

// Changes is what whoever has read m is to be told, to know what now says: the
// pieces that are new, or others, and the tools that are gone. In another order
// they say the same.
//
// Of a tool that is to be looked for by now it is told only if it knew the tool,
// and that is another. A namespace is not gone when its tools are: what it says
// is about them, and says nothing without them.
func (m *Manual) Changes(now *Manual) (news []Part, gone []string) {
	for _, p := range now.Parts {
		had := m.find(p)
		switch {
		case had == nil && (p.Later || p.empty()):
		case p.Later && p.Tool == "":
		case had != nil && (had.same(p, now) || p.empty() && had.Text == p.Text+noMore):
		default:
			if p.empty() {
				p.Text += noMore
			}
			news = append(news, p)
		}
	}
	for _, p := range m.Parts {
		if p.Tool != "" && now.find(p) == nil {
			gone = append(gone, p.Tool)
		}
	}
	return news, gone
}

// same says whether q, what now has of the same tool or namespace, is what p
// says. Where Read could not part a namespace from its first tool, both are the
// same if together they are, and neither is known to be, otherwise.
func (p *Part) same(q Part, now *Manual) bool {
	if p.after == "" || p.Text == q.Text {
		return p.Text == q.Text
	}
	space, tool := now.find(Part{Space: q.Space}), now.find(Part{Tool: p.after})
	return space != nil && tool != nil && p.Text == space.Text+"\n"+tool.Text
}

// noMore is what a namespace is told to say that said something, and says nothing
// now. In the description there is its name, and that is all. As a piece that was
// not enough: its one rule, to list an order's refunds too, was taken back, and
// told "// ## till" gpt-6-luna kept to it, three times of three. Nor do these words
// do much: two of three. What makes it do otherwise is another rule, not none.
const noMore = ": its earlier instructions no longer apply, and it has none now"

// empty says whether p is a namespace that says nothing of itself.
func (p *Part) empty() bool { return p.Tool == "" && p.Text == "// ## "+p.Space }

// Text is parts as a message says them, for Take to read.
func Text(parts []Part) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = p.Text
	}
	return strings.Join(texts, between)
}
