package access

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// ReadFiles reads the table of a profile as it stands in a config file, which is
// permissions.<name>.filesystem in Codex's and in kcodex's:
//
//	":root" = "read"
//	"~/notes" = "deny"
//	[….filesystem.":workspace_roots"]
//	"." = "write"
//	"docs" = "read"
//	"**/*.env" = "deny"
//
// A mistake in it takes the whole table down, and the error says which line, and what would be
// right. To go on without the line would be worse: the one that is wrong may be the one that
// denies, and nobody would know until something has been read.
//
// A name with a colon that kcodex does not know may come from a newer one. To leave it out gives
// less than was written, if the line lets something be done; that is said (notes), and the rest
// holds. If it denies, leaving it out gives more, and it is a mistake like the others. Codex leaves
// both out, and says so.
func ReadFiles(table map[string]any) (lines []Line, notes []string, err error) {
	lines, notes, err = ReadLines(table, nil)
	if err == nil && len(lines) == 0 {
		notes = append(notes, "there is no line in the table: nothing may be read or written")
	}
	return lines, notes, err
}

// Source says where in a config file the line for sub below at is written, and which folder Workspace is in
// it (Line.From, Line.In). In a table with at = "read", sub is "".
type Source func(at, sub string) (from, in string)

// ReadLines is ReadFiles for a table that may not be all there is of the profile: what is above or below
// it in the config has more of it. of may be nil. Lesson 119.
func ReadLines(table map[string]any, of Source) (lines []Line, notes []string, err error) {
	strict := of != nil
	if of == nil {
		of = func(string, string) (string, string) { return "", "" }
	}
	var errs []error
	var from, in string
	where := func(line string) string {
		if from != "" {
			return from + ": " + line
		}
		return line
	}
	wrong := func(line string, err error) { errs = append(errs, fmt.Errorf("%s: %w", where(line), err)) }
	twice := map[Line]string{}
	for _, at := range slices.Sorted(maps.Keys(table)) {
		if at == "glob_scan_max_depth" {
			from, _ = of(at, "")
			notes = append(notes, where(at)+" is not needed: kcodex tries a pattern on each file as it opens it, and does not look for what fits beforehand")
			continue
		}
		subs, ok := table[at].(map[string]any)
		if !ok {
			subs = map[string]any{".": table[at]}
		}
		for _, sub := range slices.Sorted(maps.Keys(subs)) {
			name := at
			if from, in = of(at, ""); ok {
				name += " " + sub
				from, in = of(at, sub)
			}
			mode, err := readMode(subs[sub])
			if err != nil {
				wrong(name, err)
				continue
			}
			l, err := readLine(at, sub, mode)
			switch {
			case errors.Is(err, errUnknown) && mode != Deny:
				notes = append(notes, fmt.Sprintf("%s = %s is left out: this kcodex does not know %s", where(name), mode, at))
			case err != nil:
				wrong(name, err)
			default:
				what := Line{At: l.At, Sub: l.Sub}
				if was, ok := twice[what]; ok && strict && was != string(mode) {
					wrong(name, fmt.Errorf("the table has the same twice, as %s and as %s", was, mode))
				}
				twice[what] = string(mode)
				l.From = from
				if l.At == Workspace {
					l.In = in
				}
				lines = append(lines, l)
			}
		}
	}
	if len(errs) > 0 {
		return nil, notes, errors.Join(errs...)
	}
	return lines, notes, nil
}

func readMode(v any) (Mode, error) {
	switch v {
	case "deny", "none": // none is what Codex called it once
		return Deny, nil
	case "read", "write":
		return Mode(v.(string)), nil
	}
	return "", fmt.Errorf("%v is no access: it is deny, read or write, in quotes", v)
}

var errUnknown = errors.New("this kcodex does not know the name, and will not go on without a line that denies")

// readLine is the line for sub below at.
func readLine(at, sub string, mode Mode) (Line, error) {
	l := Line{At: at, Mode: mode}
	home := at == "~" || strings.HasPrefix(at, "~/")
	switch {
	case at == ":project_roots": // what Codex called it once
		l.At = Workspace
	case at == Minimal:
		if mode == Deny {
			return l, errors.New("no program starts without it")
		}
	case at == Root, at == Workspace, at == TmpDir, at == SlashTmp:
	case strings.HasPrefix(at, ":"):
		return l, errUnknown
	case !home && !strings.HasPrefix(at, "/"):
		return l, fmt.Errorf("where is that? A path here is absolute, or begins with ~/. One of the project's goes below %q", Workspace)
	case slices.Contains(strings.Split(at, "/"), ".."):
		return l, errors.New("it has .. in it: write where it leads")
	default:
		// A pattern may stand in the path itself: what comes before it is where to begin.
		l.At = path.Clean(at)
		if i := firstGlob(l.At); i >= 0 {
			if sub != "." {
				return l, errors.New("a pattern, and something below it")
			}
			l.At, sub = cmp.Or(l.At[:i], "/"), l.At[i+1:]
		}
	}
	if sub == "." || sub == "" {
		return l, nil
	}
	if at == TmpDir || at == SlashTmp || at == Minimal || at == Root {
		return l, fmt.Errorf("nothing can stand below %s: write the path itself", at)
	}
	if strings.HasPrefix(sub, "/") || strings.HasPrefix(sub, "~") || slices.Contains(strings.Split(sub, "/"), "..") {
		return l, fmt.Errorf("%q is not below %s", sub, at)
	}
	// docs/** is docs, with all there is in it, and so is docs.
	sub = path.Clean(sub)
	for sub == "**" || strings.HasSuffix(sub, "/**") {
		sub = strings.TrimSuffix(strings.TrimSuffix(sub, "**"), "/")
	}
	l.Sub = sub
	if !isGlob(sub) {
		return l, nil
	}
	if mode != Deny {
		return l, fmt.Errorf("a pattern can only deny: name the folder, or end it in /**, for %s", mode)
	}
	_, err := NewGlob(sub)
	return l, err
}

// firstGlob is where the / stands before the first name in p that is a pattern; -1: none is.
func firstGlob(p string) int {
	from := 0
	for name := range strings.SplitSeq(p, "/") {
		if isGlob(name) {
			return from - 1
		}
		from += len(name) + 1
	}
	return -1
}

// Split is what l is about: a path below At, with no pattern in it, and the pattern below that, nil if
// there is none.
func (l Line) Split() (sub string, g *Glob, err error) {
	if !isGlob(l.Sub) {
		return l.Sub, nil, nil
	}
	pattern := l.Sub
	if i := firstGlob(l.Sub); i >= 0 {
		sub, pattern = l.Sub[:i], l.Sub[i+1:]
	}
	g, err = NewGlob(pattern)
	return sub, g, err
}

// Check says what is wrong with p, if it was not read from a file but put together by a program.
func (p Profile) Check() error {
	var errs []error
	if p.Kind != "" && p.Kind != Managed && p.Kind != Disabled && p.Kind != External {
		errs = append(errs, fmt.Errorf("%q is no kind of profile", p.Kind))
	}
	for _, dir := range p.Roots {
		if !strings.HasPrefix(dir, "/") && dir != "~" && !strings.HasPrefix(dir, "~/") {
			errs = append(errs, fmt.Errorf("%q is no folder: it is absolute, or begins with ~/", dir))
		}
	}
	for _, l := range p.Files {
		if l.Mode.over() < 0 {
			errs = append(errs, fmt.Errorf("%s: %q is no access", l.Where(), l.Mode))
			continue
		}
		if _, err := readLine(l.At, cmp.Or(l.Sub, "."), l.Mode); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", l.Where(), err))
		}
	}
	return errors.Join(errs...)
}

// Opens are pairs of lines of which the second lets something be done in what the first denies. That
// is what the table is for, and it is also how a line that was added at the end of a long day opens
// what somebody else had shut: whoever shows a table shows them. inside says whether what a line is
// about is inside what another is; only the disk knows.
func Opens(table []Entry) (pairs [][2]Line) {
	for _, d := range table {
		if d.Mode != Deny || d.Glob != nil {
			continue
		}
		for _, l := range opens(table, d.Place) {
			pairs = append(pairs, [2]Line{d.Line, l})
		}
	}
	return pairs
}

// opens are the lines of table that let something be done inside at.
func opens(table []Entry, at Place) (lines []Line) {
	for _, e := range table {
		if e.Mode != Deny && e.Kept == "" && e.Place.In(at) && !at.In(e.Place) {
			lines = append(lines, e.Line)
		}
	}
	return lines
}

// ReadProfile reads one profile, which is what stands below permissions.<name> in a config file. Where it
// comes from, what it builds on, and who may choose it is not its business.
func ReadProfile(name string, table map[string]any) (p Profile, notes []string, err error) {
	p.Name = name
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(table)) {
		switch v, isTable := table[key].(map[string]any); {
		case key == "filesystem" && isTable:
			p.Files, notes, err = ReadFiles(v)
			errs = append(errs, err)
		case key == "network" && isTable:
			for k, v := range v {
				on, isBool := v.(bool)
				if k != "enabled" || !isBool {
					errs = append(errs, fmt.Errorf("network.%s: all that is known there is enabled, true or false", k))
				}
				p.Network, p.Offline = on, !on
			}
		case key == "description":
		default:
			errs = append(errs, fmt.Errorf("%s: that is nothing a profile has here: it has [filesystem] and [network]", key))
		}
	}
	if _, ok := table["filesystem"]; !ok {
		notes = append(notes, "there is no [filesystem]: nothing may be read or written")
	}
	return p, notes, errors.Join(errs...)
}
