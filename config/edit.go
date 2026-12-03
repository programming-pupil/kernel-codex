package config

// Lesson 21: a setting changed in kcodex goes back into a config file. The
// file is the user's: it has comments, an order, blank lines, a style of
// its own. Reading it into a table and writing the table out again would
// lose all of that, and change lines the user never asked to change. So an
// edit changes the text of one key, and leaves every other byte as it was:
//
//   - the file is cut into statements: a table header, a key and its value,
//     a comment, a blank line, each with where it is in the text;
//   - a value already there is replaced in place: its key, the spaces
//     around =, the comment after it stay;
//   - a new key goes next to its siblings, at the end of its table, or in a
//     new table at the end of the file;
//   - a key inside an inline table rewrites that one inline table.
//
// Then the new text is read back, and must say what the old one said with
// the edit made, nothing more: else the file is left alone, with an error.
// Codex edits its config.toml the same way, with the toml_edit crate, which
// keeps each item's formatting (ConfigEditsBuilder, core/src/config/
// edit.rs).

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Edit is one change to a config file: Value at Path, or no value there if
// Value is nil. Value is a string, a bool, an int, an int64, a float64, a
// []any or a map[string]any.
type Edit struct {
	Path  []string
	Value any
}

func (e Edit) String() string {
	if e.Value == nil {
		return "unset " + KeyPath(e.Path)
	}
	return KeyPath(e.Path) + " = " + Format(e.Value)
}

// EditText makes edits to text, a TOML document, in order, and returns the
// new text, and whether anything changed. Each edit touches its key's
// statement only, or adds one; what it cannot so do is an error: a value
// set where a table is, a key below one that is not a table, a key in an
// array of tables.
func EditText(text string, edits ...Edit) (string, bool, error) {
	return editText("", text, edits)
}

// editText is EditText; name, if not "", is the file's, for errors.
func editText(name, text string, edits []Edit) (string, bool, error) {
	before, err := parseFile(name, []byte(text))
	if err != nil {
		return text, false, err
	}
	want := deepCopy(before)
	out := text
	for _, e := range edits {
		if len(e.Path) == 0 {
			return text, false, errors.New("config: an edit needs a key")
		}
		var v any
		if e.Value != nil {
			if v, err = canonical(e.Value); err != nil {
				return text, false, fmt.Errorf("%s: %w", KeyPath(e.Path), err)
			}
		}
		if out, err = edit(out, e.Path, v); err != nil {
			if name != "" {
				err = fmt.Errorf("%s: %w", name, err)
			}
			return text, false, err
		}
		if v == nil {
			unsetPath(want, e.Path)
		} else {
			setPath(want, e.Path, v)
		}
	}
	// What the file will say must be what was meant, nothing else.
	got, err := parseFile("", []byte(out))
	if err != nil || !reflect.DeepEqual(got, want) {
		if err == nil {
			err = errors.New("it would read back otherwise")
		}
		err = fmt.Errorf("cannot edit %s in place: %w; edit it by hand", editsString(edits), err)
		if name != "" {
			err = fmt.Errorf("%s: %w", name, err)
		}
		return text, false, err
	}
	return out, out != text, nil
}

func editsString(edits []Edit) string {
	parts := make([]string, len(edits))
	for i, e := range edits {
		parts[i] = KeyPath(e.Path)
	}
	return strings.Join(parts, ", ")
}

// canonical is v as TOML reads it back: an int is an int64, and so on.
// A value TOML cannot hold is an error.
func canonical(v any) (any, error) {
	if !tomlValue(v) {
		return nil, fmt.Errorf("not a TOML value: %v", v)
	}
	t, err := parseFile("", []byte("v = "+Format(v)))
	if err != nil {
		return nil, fmt.Errorf("not a TOML value: %v", v)
	}
	return t["v"], nil
}

// tomlValue says whether v is of a type Format writes as TOML.
func tomlValue(v any) bool {
	switch v := v.(type) {
	case string, bool, int, int64, float64:
		return true
	case []any:
		for _, e := range v {
			if !tomlValue(e) {
				return false
			}
		}
		return true
	case map[string]any:
		for _, e := range v {
			if !tomlValue(e) {
				return false
			}
		}
		return true
	}
	return false
}

// stmtKind is what a statement of a TOML document is.
type stmtKind int

const (
	blankStmt   stmtKind = iota // a blank line
	commentStmt                 // a line with a comment only
	headerStmt                  // [table]
	arrayStmt                   // [[array.of.tables]]
	keyvalStmt                  // key = value
)

// stmt is a statement of a TOML document, where it is in the text.
type stmt struct {
	kind       stmtKind
	start, end int      // its bytes, the newline after it included
	key        []string // a header's table, or a keyval's key in its table
	table      []string // a keyval's table: its header's, or none (the root)
	inArray    bool     // a keyval under a [[header]]
	indent     string   // the spaces before it
	val        [2]int   // a keyval's value, without spaces and comment
}

// full is the path of a keyval's value, from the root.
func (s *stmt) full() []string {
	return append(slices.Clip(s.table), s.key...)
}

// scan cuts text, a TOML document that parses, into its statements.
func scan(text string) ([]stmt, error) {
	var out []stmt
	var table []string
	inArray := false
	for pos := 0; pos < len(text); {
		s := stmt{start: pos}
		p := pos
		for p < len(text) && (text[p] == ' ' || text[p] == '\t') {
			p++
		}
		s.indent = text[pos:p]
		var err error
		switch {
		case p == len(text) || text[p] == '\n' || text[p] == '\r':
			s.kind = blankStmt
		case text[p] == '#':
			s.kind = commentStmt
			if i := strings.IndexByte(text[p:], '\n'); i >= 0 {
				p += i
			} else { // no newline: the last line
				p = len(text)
			}
		case text[p] == '[':
			s.kind = headerStmt
			p++
			if p < len(text) && text[p] == '[' {
				s.kind = arrayStmt
				p++
			}
			if s.key, p, err = scanKey(text, p); err != nil {
				return nil, err
			}
			p = skipSpace(text, p) + 1
			if s.kind == arrayStmt {
				p++
			}
			table, inArray = s.key, s.kind == arrayStmt
		default:
			s.kind = keyvalStmt
			s.table, s.inArray = table, inArray
			if s.key, p, err = scanKey(text, p); err != nil {
				return nil, err
			}
			p = skipSpace(text, skipSpace(text, p)+1) // past =
			s.val[0] = p
			if p, err = scanValue(text, p); err != nil {
				return nil, err
			}
			s.val[1] = p
		}
		// The rest of the line: spaces, a comment, the newline.
		if s.kind != commentStmt {
			p = skipSpace(text, p)
			if p < len(text) && text[p] == '#' {
				for p < len(text) && text[p] != '\n' {
					p++
				}
			}
		}
		if p < len(text) && text[p] == '\r' {
			p++
		}
		if p < len(text) && text[p] == '\n' {
			p++
		}
		s.end = p
		out = append(out, s)
		pos = p
	}
	return out, nil
}

// skipSpace is the first byte at or after p that is not a space or a tab.
func skipSpace(text string, p int) int {
	for p < len(text) && (text[p] == ' ' || text[p] == '\t') {
		p++
	}
	return p
}

// ParseKey reads key as TOML writes a key: dotted, each part bare or
// quoted, as in projects."/src/v1.2".trust_level. -c cuts a key at every
// dot (ParseOverride); a command that writes the config takes any key.
// Lesson 21.
func ParseKey(key string) ([]string, error) {
	bad := fmt.Errorf("%q is not a TOML key, such as model or projects.\"/src/app\".trust_level", key)
	if strings.ContainsAny(key, "\n=") {
		return nil, bad
	}
	if _, err := parseFile("", []byte(key+" = 0")); err != nil {
		return nil, bad
	}
	path, end, err := scanKey(key, 0)
	if err != nil || skipSpace(key, end) != len(key) {
		return nil, bad
	}
	return path, nil
}

// scanKey reads a dotted key at p: bare, "basic" or 'literal' parts, with
// spaces around the dots. It returns the parts and where the key ends.
func scanKey(text string, p int) ([]string, int, error) {
	var parts []string
	for {
		p = skipSpace(text, p)
		if p == len(text) {
			return nil, p, errors.New("config: a key ends the file")
		}
		var part string
		switch text[p] {
		case '"':
			end := p + 1
			for end < len(text) && text[end] != '"' {
				if text[end] == '\\' {
					end++
				}
				end++
			}
			var err error
			if part, err = strconv.Unquote(text[p : end+1]); err != nil {
				return nil, p, fmt.Errorf("config: key %s: %w", text[p:end+1], err)
			}
			p = end + 1
		case '\'':
			end := strings.IndexByte(text[p+1:], '\'') + p + 1
			part = text[p+1 : end]
			p = end + 1
		default:
			start := p
			for p < len(text) && (bareKey.MatchString(text[p : p+1])) {
				p++
			}
			part = text[start:p]
		}
		parts = append(parts, part)
		q := skipSpace(text, p)
		if q == len(text) || text[q] != '.' {
			return parts, p, nil
		}
		p = q + 1
	}
}

// scanValue finds where the value at p ends: a string of any of the four
// kinds, an array or an inline table, which may span lines, or a scalar,
// which ends where the line's comment starts.
func scanValue(text string, p int) (int, error) {
	switch {
	case strings.HasPrefix(text[p:], `"""`), strings.HasPrefix(text[p:], `'''`):
		q := text[p : p+3]
		i := p + 3
		for {
			j := strings.Index(text[i:], q)
			if j < 0 {
				return p, errors.New("config: a string is not closed")
			}
			j += i
			if q == `"""` && escaped(text, j) {
				i = j + 1
				continue
			}
			// Up to two quotes may end the string before its closing three.
			end := j + 3
			for k := 0; k < 2 && end < len(text) && text[end] == q[0]; k++ {
				end++
			}
			return end, nil
		}
	case text[p] == '"' || text[p] == '\'':
		return skipString(text, p), nil
	case text[p] == '[' || text[p] == '{':
		depth := 0
		for i := p; i < len(text); {
			switch c := text[i]; c {
			case '"', '\'':
				if strings.HasPrefix(text[i:], `"""`) || strings.HasPrefix(text[i:], `'''`) {
					end, err := scanValue(text, i)
					if err != nil {
						return p, err
					}
					i = end
					continue
				}
				i = skipString(text, i)
				continue
			case '#':
				for i < len(text) && text[i] != '\n' {
					i++
				}
				continue
			case '[', '{':
				depth++
			case ']', '}':
				depth--
				if depth == 0 {
					return i + 1, nil
				}
			}
			i++
		}
		return p, errors.New("config: an array or a table is not closed")
	}
	end := p
	for end < len(text) && text[end] != '#' && text[end] != '\n' && text[end] != '\r' {
		end++
	}
	for end > p && (text[end-1] == ' ' || text[end-1] == '\t') {
		end--
	}
	return end, nil
}

// skipString is the end of the one-line string at p.
func skipString(text string, p int) int {
	q := text[p]
	i := p + 1
	for i < len(text) && text[i] != q {
		if q == '"' && text[i] == '\\' {
			i++
		}
		i++
	}
	return i + 1
}

// escaped says whether the byte at i follows an odd number of backslashes.
func escaped(text string, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && text[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

// edit makes one edit to text: value v at path, or none if v is nil.
func edit(text string, path []string, v any) (string, error) {
	stmts, err := scan(text)
	if err != nil {
		return text, err
	}
	key := KeyPath(path)
	for i := range stmts {
		s := &stmts[i]
		switch s.kind {
		case arrayStmt:
			if hasPrefix(path, s.key) || hasPrefix(s.key, path) {
				return text, fmt.Errorf("%s is in an array of tables: edit it by hand", key)
			}
		case headerStmt:
			if hasPrefix(s.key, path) {
				return text, fmt.Errorf("%s is a table", key)
			}
		case keyvalStmt:
			if s.inArray {
				continue
			}
			full := s.full()
			switch {
			case slices.Equal(full, path):
				if v == nil { // the statement goes, its comment too
					return text[:s.start] + text[s.end:], nil
				}
				return text[:s.val[0]] + Format(v) + text[s.val[1]:], nil
			case hasPrefix(path, full):
				return editInline(text, s, path[len(full):], v, key)
			case hasPrefix(full, path):
				return text, fmt.Errorf("%s is a table", key)
			}
		}
	}
	if v == nil {
		return text, nil // nothing there: nothing to remove
	}
	return insert(text, stmts, path, v), nil
}

// editInline sets rest, below the keyval s, whose value must be an inline
// table: that table is written out again, in one line. Codex turns it into
// a [table] instead.
func editInline(text string, s *stmt, rest []string, v any, key string) (string, error) {
	raw := text[s.val[0]:s.val[1]]
	t, err := parseFile("", []byte("v = "+raw))
	if err != nil {
		return text, err
	}
	table, ok := t["v"].(map[string]any)
	if !ok {
		return text, fmt.Errorf("%s: %s is not a table", key, KeyPath(s.full()))
	}
	if v == nil {
		if !unsetPath(table, rest) {
			return text, nil
		}
	} else if !setPath(table, rest, v) {
		return text, fmt.Errorf("%s: a key on the way is not a table", key)
	}
	return text[:s.val[0]] + Format(table) + text[s.val[1]:], nil
}

// insert adds path = v where it belongs: after the last key of the deepest
// table that holds its parent, or, if none does, in a new [parent] table
// at the end of the file. A key of the root goes after the last key of the
// root, ahead of the first table.
func insert(text string, stmts []stmt, path []string, v any) string {
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	parent := path[:len(path)-1]
	// best is the statement to add the key after, and its table's depth.
	best, depth := -1, 0
	var table []string
	for i := range stmts {
		s := &stmts[i]
		var t []string
		switch {
		case s.kind == headerStmt && hasPrefix(parent, s.key):
			t = s.key
		case s.kind == keyvalStmt && !s.inArray && hasPrefix(parent, s.full()[:len(s.full())-1]):
			t = s.table
			if d := len(s.full()) - 1; d >= depth {
				best, depth, table = i, d, t
			}
			continue
		default:
			continue
		}
		if len(t) > depth || (len(t) == depth && best < 0) {
			best, depth, table = i, len(t), t
		}
	}
	if best >= 0 && stmts[best].kind == headerStmt {
		// After the last key of that table, not its trailing comments.
		for i := best + 1; i < len(stmts) && stmts[i].kind != headerStmt && stmts[i].kind != arrayStmt; i++ {
			if stmts[i].kind == keyvalStmt {
				best = i
			}
		}
	}
	line := func(indent string, rel []string) string {
		return indent + KeyPath(rel) + " = " + Format(v) + nl
	}
	switch {
	case len(parent) > 0 && depth < len(parent):
		// A table of its own, at the end.
		out := text
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += nl
		}
		if out != "" {
			out += nl
		}
		return out + "[" + KeyPath(parent) + "]" + nl + line("", path[len(parent):])
	case best >= 0:
		s := stmts[best]
		at, pre := s.end, ""
		if at == len(text) && !strings.HasSuffix(text, "\n") {
			pre = nl
		}
		indent := ""
		if s.kind == keyvalStmt {
			indent = s.indent
		}
		return text[:at] + pre + line(indent, path[len(table):]) + text[at:]
	}
	// A key of the root, and the root has no key yet: ahead of the first
	// table and the comments right above it.
	first := slices.IndexFunc(stmts, func(s stmt) bool { return s.kind == headerStmt || s.kind == arrayStmt })
	if first < 0 {
		out := text
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += nl
		}
		return out + line("", path)
	}
	for first > 0 && stmts[first-1].kind == commentStmt {
		first--
	}
	at := stmts[first].start
	return text[:at] + line("", path) + nl + text[at:]
}

// hasPrefix says whether path starts with prefix.
func hasPrefix(path, prefix []string) bool {
	return len(prefix) <= len(path) && slices.Equal(path[:len(prefix)], prefix)
}

// setPath sets v at path in t, making the tables on the way; false if a
// value on the way is not a table.
func setPath(t map[string]any, path []string, v any) bool {
	for _, k := range path[:len(path)-1] {
		sub, ok := t[k].(map[string]any)
		if !ok {
			if _, there := t[k]; there {
				return false
			}
			sub = map[string]any{}
			t[k] = sub
		}
		t = sub
	}
	t[path[len(path)-1]] = v
	return true
}

// unsetPath removes the value at path in t, and says whether there was one.
func unsetPath(t map[string]any, path []string) bool {
	for _, k := range path[:len(path)-1] {
		sub, ok := t[k].(map[string]any)
		if !ok {
			return false
		}
		t = sub
	}
	_, ok := t[path[len(path)-1]]
	delete(t, path[len(path)-1])
	return ok
}

// deepCopy copies t and the tables in it.
func deepCopy(t map[string]any) map[string]any {
	out := make(map[string]any, len(t))
	for k, v := range t {
		if sub, ok := v.(map[string]any); ok {
			v = deepCopy(sub)
		}
		out[k] = v
	}
	return out
}

// EditFile makes edits to a config file, and says whether it changed. A
// file that is not there is empty: it is made, mode 0600, its folders too.
// The new text is written whole, then put in place of the old: a crash
// halfway leaves the old file, not half of the new one; the file keeps its
// mode. If the file is a link, the file it links to is written, through a
// chain of links too: the user's config.toml is often a link into a
// folder of dotfiles, which must stay a link. Codex follows links the same
// way (resolve_symlink_write_paths, utils/path-utils); a chain that loops
// is replaced, as there.
func EditFile(file string, edits ...Edit) (bool, error) {
	f, err := readToEdit(file)
	if err != nil {
		return false, err
	}
	text, changed, err := editText(file, f.text, edits)
	if err != nil || !changed {
		return false, err
	}
	return true, writeFile(f.target, text, f.mode)
}

// toEdit is a file as EditFile reads it: the file to write, at the end of
// its links, what it says, and its mode.
type toEdit struct {
	target, text string
	mode         fs.FileMode
}

// readToEdit reads file to edit it. A file that is not there says
// nothing, and is to be made 0600, as one that says what only the user
// should read.
func readToEdit(file string) (toEdit, error) {
	target, ok := linkTarget(file)
	f := toEdit{target: target, mode: 0o600}
	if !ok {
		return f, nil
	}
	b, err := os.ReadFile(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f, nil
	case err != nil:
		return f, err
	}
	f.text = string(b)
	if fi, err := os.Stat(target); err == nil {
		f.mode = fi.Mode().Perm()
	}
	return f, nil
}

// linkTarget follows file's links to the file at the end of them, there or
// not, and says it may be read. If they loop, or one cannot be read, it is
// file itself, which is not to be read: what it says is lost, and the
// file replaces the link.
func linkTarget(file string) (string, bool) {
	seen := map[string]bool{}
	cur := file
	for {
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return cur, true
		}
		if err != nil {
			return file, false
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return cur, true
		}
		if seen[cur] {
			return file, false
		}
		seen[cur] = true
		next, err := os.Readlink(cur)
		if err != nil {
			return file, false
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(filepath.Dir(cur), next)
		}
		cur = next
	}
}

// writeFile writes text to a new file next to file, then renames it to
// file.
func writeFile(file, text string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing left there once renamed
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
