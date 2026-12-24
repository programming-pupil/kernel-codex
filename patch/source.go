package patch

import (
	"slices"
	"strings"
)

// source is a file's text as lines, each with the ending it has: "\n",
// "\r\n", "\r", or "", the last line's if the file does not end in one. A
// line a patch leaves alone keeps its ending, whatever the others have;
// Codex does so too (text_file.rs).
type source struct {
	bom   string // a byte order mark, which is no part of the first line
	lines []string
	ends  []string
}

const byteOrderMark = "\ufeff"

func parseSource(text string) *source {
	s := &source{}
	if rest, ok := strings.CutPrefix(text, byteOrderMark); ok {
		s.bom, text = byteOrderMark, rest
	}
	for text != "" {
		line, end := text, ""
		if i := strings.IndexAny(text, "\r\n"); i >= 0 {
			line, end = text[:i], text[i:i+1]
			if strings.HasPrefix(text[i:], "\r\n") {
				end = "\r\n"
			}
		}
		s.lines, s.ends = append(s.lines, line), append(s.ends, end)
		text = text[len(line)+len(end):]
	}
	return s
}

// splice puts put in the place of the n lines from line at on.
type splice struct {
	at, n int
	put   []string
}

// splice is the text with the splices done. They must not overlap. The
// lines that come get the file's own ending, the first it has. The last
// line gets one if it had none: Codex's patches always end a file with a
// newline, and its scenario 014 says so.
func (s *source) splice(splices []splice) string {
	slices.SortStableFunc(splices, func(a, b splice) int { return a.at - b.at })
	own := "\n"
	if len(s.ends) > 0 && s.ends[0] != "" {
		own = s.ends[0]
	}
	var b strings.Builder
	b.WriteString(s.bom)
	write := func(line, end string) {
		b.WriteString(line)
		if end == "" {
			end = own
		}
		b.WriteString(end)
	}
	next := 0
	for _, sp := range append(splices, splice{at: len(s.lines)}) {
		for ; next < sp.at; next++ {
			write(s.lines[next], s.ends[next])
		}
		for _, line := range sp.put {
			write(line, own)
		}
		next += sp.n
	}
	return b.String()
}
