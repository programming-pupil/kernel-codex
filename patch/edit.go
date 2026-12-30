package patch

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/wash"
)

// edit is text, the file called name, with chunks applied, and what the
// model should know about how: which places were found by ignoring
// something, which lines are in the file more than once. It touches no
// file.
//
// Chunks are looked for from the top of the file down, each below the one
// before it.
func edit(name, text string, chunks []Chunk) (after string, notes []string, err error) {
	src := parseSource(text)
	e := editor{name: name, x: index{lines: src.lines}, taken: map[int]bool{}}
	for _, c := range chunks {
		if err := ours(name, texts(c.Lines, ' ', '-', '+'), src.lines); err != nil {
			return "", nil, err
		}
		if err := e.chunk(c); err != nil {
			return "", nil, err
		}
	}
	e.noteRepeats()
	return src.splice(e.splices), e.notes, nil
}

// ours is the error for lines, those of a patch to the file called name, if one of
// them is kcodex's and not the file's, which has the lines have: what stands
// there in place of lines that are all the same, in an output that the model read
// (Lesson 93). Among those to look for it would not be found, and the model would
// look at the file again and read the same; among those that come it would be in
// the file.
func ours(name string, lines, have []string) error {
	for _, l := range lines {
		if wash.IsNote(l) && !slices.Contains(have, l) {
			return mismatch("%q is not in %s. It is kcodex's, and says how often the lines above it are there: "+
				"leave it out, or write those lines out", strings.TrimSpace(l), name)
		}
	}
	return nil
}

// Mismatch is a patch that does not fit a file: lines that are not there,
// or are in several places. It says what the model should do about it.
type Mismatch string

func (m Mismatch) Error() string { return string(m) }

func mismatch(format string, args ...any) error { return Mismatch(fmt.Sprintf(format, args...)) }

type editor struct {
	name    string
	x       index
	from    int // the lines above are done with
	splices []splice
	notes   []string
	taken   map[int]bool // the lines chunks were found at
	repeats []repeat
}

// repeat is a chunk found at one line and, just as well, at others.
type repeat struct {
	at     int
	others []int
}

func (e *editor) chunk(c Chunk) error {
	from, sure, err := e.under(c)
	if err != nil {
		return err
	}
	lines := c.Lines
	if isGap(lines) { // nothing to look for: only lines that come
		at := len(e.x.lines)
		if len(c.Under) > 0 && !c.AtEnd {
			at = from + 1
			e.from = at
		}
		e.splices = append(e.splices, splice{at: at, put: texts(lines, '+')})
		return nil
	}

	var places []int
	var l level
	for atEnd := c.AtEnd; ; {
		places, l = e.x.find(texts(lines, ' ', '-'), from, atEnd)
		if places != nil {
			break
		}
		// An empty line at the end of the chunk may be none of the file's:
		// the gap a model leaves before the next header, or, if it says it
		// is one, the end of the file's last line, seen as a line of its
		// own.
		last := lines[len(lines)-1]
		if last.Op != ' ' || last.Text != "" {
			return e.notFound(c, from)
		}
		lines, atEnd = lines[:len(lines)-1], atEnd || !last.Bare
		if isGap(lines) {
			return e.notFound(c, from)
		}
	}
	at := places[0]
	if len(places) > 1 && !sure {
		if l >= around {
			return mismatch("Failed to find expected lines in %s:\n%s\nNothing matches exactly. Without regard to "+
				"indentation and typographic characters, they are at %s: copy them from the file as they are, "+
				"or name what they are under with @@", e.name, strings.Join(texts(lines, ' ', '-'), "\n"), numbers(places))
		}
		e.repeats = append(e.repeats, repeat{at, places[1:]})
	}
	e.taken[at] = true
	e.from = at + e.put(at, l, lines)
	return nil
}

// under finds what c is under: the last of its @@ lines, or the end of
// the chunk before it. sure says there is no other place that fits: the
// chunk is then the first one below it, though the same lines may follow
// once more further down.
//
// The chunk may start with the @@ line itself, so it is looked for from
// there on. Codex starts one line below, and goes on to the next line
// that looks the same: openai/codex issue 70041.
func (e *editor) under(c Chunk) (from int, sure bool, err error) {
	from = e.from
	for i, u := range c.Under {
		places, _ := e.x.find([]string{u}, from, false)
		if places == nil {
			return 0, false, mismatch("Failed to find context '%s' in %s", u, e.name)
		}
		if i == 0 {
			sure = len(places) == 1
		}
		if from = places[0]; i < len(c.Under)-1 {
			from++
		}
	}
	return from, sure, nil
}

// put replaces the lines found at line at, at level l, by what the chunk
// makes of them, and says how many there were. A context line stays as
// the file has it, whatever the patch wrote: it may have been found by
// ignoring how it is written.
func (e *editor) put(at int, l level, lines []Line) int {
	old, added := texts(lines, ' ', '-'), texts(lines, '+')
	var more, less string
	if l >= around && len(added) > 0 {
		var ok bool
		if more, less, ok = shift(e.x.lines[at:at+len(old)], old, added); !ok {
			e.note(at, "found without regard to the indentation, which differs by more than one step; "+
				"the added lines are as you wrote them, check their indentation")
		} else if more+less != "" {
			e.note(at, "found without regard to the indentation; the added lines were given the file's")
		}
		if l == folded {
			e.note(at, "the file has typographic quotes, dashes or spaces where the patch has plain ones; "+
				"the added lines are as you wrote them")
		}
	}
	sp := splice{at: at}
	flush := func() {
		if sp.n > 0 || sp.put != nil {
			e.splices = append(e.splices, sp)
		}
		sp = splice{at: sp.at + sp.n}
	}
	for _, line := range lines {
		switch line.Op {
		case '+':
			if text := line.Text; strings.TrimSpace(text) != "" {
				line.Text = more + strings.TrimPrefix(text, less)
			}
			sp.put = append(sp.put, line.Text)
		case '-':
			sp.n++
		default:
			flush()
			sp.at++
		}
	}
	flush()
	return len(old)
}

// shift is how the file is indented where the patch is not, or the other
// way round: by the same few characters more, or less, at the start of
// every line. Lines the model copied without their indentation, but whole
// as they stand to each other, can be put right by it. ok is false if the
// lines differ in some other way: tabs for spaces, say.
func shift(file, patch, added []string) (more, less string, ok bool) {
	first := true
	for i, p := range patch {
		if strings.TrimSpace(p) == "" {
			continue
		}
		f, p := leading(file[i]), leading(p)
		if first {
			first = false
			if s, ok := strings.CutSuffix(f, p); ok {
				more = s
			} else if s, ok := strings.CutSuffix(p, f); ok {
				less = s
			}
		}
		if rest, ok := strings.CutPrefix(p, less); !ok || more+rest != f {
			return "", "", false
		}
	}
	for _, s := range added {
		if strings.TrimSpace(s) != "" && !strings.HasPrefix(s, less) {
			return "", "", false
		}
	}
	return more, less, true
}

// leading is the space s starts with.
func leading(s string) string {
	return s[:len(s)-len(strings.TrimLeftFunc(s, unicode.IsSpace))]
}

func (e *editor) note(at int, text string) {
	e.notes = append(e.notes, fmt.Sprintf("%s, line %d: %s.", e.name, at+1, text))
}

// noteRepeats says which chunks fit in more than one place, now that it is
// known which of the others the later chunks took.
func (e *editor) noteRepeats() {
	for _, r := range e.repeats {
		var left []int
		for _, i := range r.others {
			if !e.taken[i] {
				left = append(left, i)
			}
		}
		if left != nil {
			e.note(r.at, "the lines changed here were also at "+numbers(left)+", left as they were; "+
				"if you meant another place, name what it is under with @@")
		}
	}
}

// notFound is the error for a chunk that is nowhere from line from on. It
// starts with Codex's words, and goes on with what the file does have, so
// that the model need not read it again to see what was wrong.
func (e *editor) notFound(c Chunk, from int) error {
	want := texts(c.Lines, ' ', '-')
	msg := fmt.Sprintf("Failed to find expected lines in %s:\n%s", e.name, strings.Join(want, "\n"))
	if places, _ := e.x.find(want, 0, false); places != nil {
		if places[len(places)-1] >= from {
			return mismatch("%s\nThey are at %s, not at the end of the file", msg, numbers(places))
		}
		return mismatch("%s\nThey are at %s, but were looked for from line %d on: "+
			"below the change before, or the @@ line. Write the changes from the top of the file down",
			msg, numbers(places), from+1)
	}
	if at, off := e.closest(want); at >= 0 {
		return mismatch("%s\nLine %d on comes closest, but line %d is not\n%s\nbut\n%s",
			msg, at+1, at+off+1, want[off], e.x.lines[at+off])
	}
	return Mismatch(msg)
}

// closest is where most of want is, at least half of it, and the first
// line of want that is not there; -1 if there is no such place.
func (e *editor) closest(want []string) (at, off int) {
	have := e.x.at(folded)
	at, best := -1, (len(want)+1)/2-1
	for i := 0; i+len(want) <= len(have); i++ {
		same, miss := 0, -1
		for j, w := range want {
			if folded.key(w) == have[i+j] {
				same++
			} else if miss < 0 {
				miss = j
			}
		}
		if same > best {
			at, off, best = i, miss, same
		}
	}
	return at, off
}

// isGap says whether lines have nothing to look for in the file: they only
// come, but for empty ones at the end that may be a gap in the patch.
func isGap(lines []Line) bool {
	for i, l := range lines {
		if l.Op != '+' && (!l.Bare || i+1 < len(lines) && lines[i+1].Op == '+') {
			return false
		}
	}
	return true
}

// texts are the lines of the kinds in ops.
func texts(lines []Line, ops ...byte) []string {
	var out []string
	for _, l := range lines {
		if strings.IndexByte(string(ops), l.Op) >= 0 {
			out = append(out, l.Text)
		}
	}
	return out
}

// numbers is lines, counted from 1, as text: "line 3", "lines 3 and 8",
// "lines 3, 8, 12 and 5 more".
func numbers(lines []int) string {
	const most = 3
	if len(lines) == 1 {
		return fmt.Sprintf("line %d", lines[0]+1)
	}
	var list []string
	for _, n := range lines[:min(most, len(lines))] {
		list = append(list, fmt.Sprint(n+1))
	}
	last := list[len(list)-1]
	if n := len(lines) - most; n > 0 {
		last = fmt.Sprintf("%d more", n)
	} else {
		list = list[:len(list)-1]
	}
	return "lines " + strings.Join(list, ", ") + " and " + last
}
