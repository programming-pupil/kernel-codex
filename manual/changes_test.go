package manual

import (
	"slices"
	"strings"
	"testing"
)

// with is till with the text of one piece, of a tool or of a namespace, another;
// "" takes it out.
func with(tool, space, text string) *Manual {
	m := till()
	i := slices.IndexFunc(m.Parts, func(p Part) bool { return p.Tool == tool && (tool != "" || p.Space == space) })
	switch {
	case i < 0:
		m.Parts = append(m.Parts, Part{Tool: tool, Space: space, Text: text})
	case text == "":
		m.Parts = slices.Delete(m.Parts, i, i+1)
	default:
		m.Parts[i].Text = text
	}
	return m
}

func moved(tool string, later bool) *Manual {
	m := till()
	i := slices.IndexFunc(m.Parts, func(p Part) bool { return p.Tool == tool })
	p := m.Parts[i]
	p.Later = later
	m.Parts = append(slices.Delete(m.Parts, i, i+1), p)
	return m
}

// TestChanges: what whoever read the description of till's tools is told when
// they are others, and that it is not told the same again.
func TestChanges(t *testing.T) {
	const space, first = "// ## till: The till.\n// Open till six.", "// Shows an order.\n// All of it.\ntools.till__order(args: { id: string }): string"
	for _, tt := range []struct {
		name string
		now  *Manual
		want string // what is said, and "no …" for each that is gone
	}{
		{"nothing", till(), ""},
		{"one more", with("list", "", "tools.list(): string"), "tools.list(): string"},
		{"another", with("till__pay", "", "tools.till__pay(args: { fen: number }): string"), "tools.till__pay(args: { fen: number }): string"},
		{"in another order", moved("read", false), ""},
		{"one gone", with("till__pay", "", ""), "no till__pay"},
		{"one to look for now", moved("till__pay", true), ""},
		// The first of a namespace: the two cannot be told apart, and both are said.
		{"the first of a namespace is another", with("till__order", "", "tools.till__order(): string"), space + "\n\ntools.till__order(): string"},
		{"the namespace says something else", with("", "till", "// ## till: Closed."), "// ## till: Closed.\n\n" + first},
		{"it says a line less", with("", "till", "// ## till: The till."), "// ## till: The till.\n\n" + first},
		{"its first tool does", with("till__order", "", strings.TrimPrefix(first, "// Shows an order.\n")), space + "\n\n" + strings.TrimPrefix(first, "// Shows an order.\n")},
		{"it says nothing any more", with("", "till", "// ## till"), "// ## till: its earlier instructions no longer apply, and it has none now\n\n" + first},
		{"the first of a namespace is gone", with("till__order", "", ""), space + " no till__order"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, ok := Read(till().String())
			if !ok {
				t.Fatal("not read")
			}
			news, gone := m.Changes(tt.now)
			said := Text(news)
			for _, name := range gone {
				said += " no " + name
			}
			if said = strings.TrimSpace(said); said != tt.want {
				t.Errorf("it is told\n%s\nwant\n%s", said, tt.want)
			}
			m.Take(Text(news))
			m.Drop(func(tool string) bool { return slices.Contains(gone, tool) })
			if news, gone := m.Changes(tt.now); news != nil || gone != nil {
				t.Errorf("and told again: %q, gone %q", Text(news), gone)
			}
			back, gone := m.Changes(till())
			m.Take(Text(back))
			m.Drop(func(tool string) bool { return slices.Contains(gone, tool) })
			if again, gone := m.Changes(till()); again != nil || gone != nil {
				t.Errorf("all as it was, and told again: %q, gone %q", Text(again), gone)
			}
		})
	}
}

// TestLater: of the tools there are to look for, it is told only of one it knows.
func TestLater(t *testing.T) {
	m, _ := Read(till().String())
	now := moved("till__pay", true)
	now.Parts[len(now.Parts)-1].Text = "tools.till__pay(args: { fen: number }): string"
	now.Parts = append(now.Parts, Part{Space: "bank", Text: "// ## bank: The bank.", Later: true}, Part{Tool: "bank__open", Space: "bank", Text: "tools.bank__open(): string", Later: true})
	if news, gone := m.Changes(now); Text(news) != "tools.till__pay(args: { fen: number }): string" || gone != nil {
		t.Errorf("it is told %q, gone %q", Text(news), gone)
	}
	bare := till()
	bare.Parts = append(bare.Parts, Part{Space: "bank", Text: "// ## bank"}, Part{Tool: "bank__open", Space: "bank", Text: "tools.bank__open(): string"})
	if news, _ := m.Changes(bare); Text(news) != "tools.bank__open(): string" {
		t.Errorf("of a namespace that says nothing it is told %q", Text(news))
	}
}

// TestTakeWords: what a tool says of itself is about it, and about no namespace,
// also if it looks like that.
func TestTakeWords(t *testing.T) {
	m, _ := Read(till().String())
	m.Take("// ## till: Closed.\n\n// ## till: Open.\ntools.sign(): string\n\nWhatever this is.")
	if p := m.find(Part{Space: "till"}); p.Text != "// ## till: Closed." {
		t.Errorf("of the till it knows %q", p.Text)
	}
	if m.find(Part{Tool: "sign"}) == nil || len(m.Parts) != 7 {
		t.Errorf("it has %+v", m.Parts)
	}
}
