package codemode

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
)

// Type is a JSON schema as a TypeScript type, on one line:
//
//	{"type":"object","properties":{"id":{"type":"integer"}}}   { id?: number }
//
// It is how a script is told what a tool gives it: the model has read far
// more TypeScript than JSON schemas, and the type is a quarter as long.
// What it has no word for is unknown: a $ref to nowhere, a schema that is
// true. A property's description goes after it, in a comment.
//
// Lesson 71 adds allOf, which is &, and $ref: a definition used once is
// written where it is used; one used more often, or in itself, has a name,
// and is written once, at the end:
//
//	{ from: Address; to: Address } where Address = { city: string }
//
// Codex writes out every $ref where it stands, and has to stop somewhere:
// the third time around within itself, and the 33rd in all, it writes
// unknown.
func Type(schema json.RawMessage) string {
	t, _ := Fit(schema, 0)
	return t
}

// Fit is Type in at most limit bytes, 0 for any number; whole says that
// nothing was left out for it. The types of what the outer levels take are
// the last to go: first long comments are cut short, then the comments of
// what lies deep, then all of them, then the insides of what lies deep,
// written as { … }. Lesson 71.
//
// Codex has a limit too, 16,000 bytes, and past it the whole type is
// unknown (render_json_schema_to_typescript_with_budget,
// code-mode-protocol/src/json_schema_types.rs).
func Fit(schema json.RawMessage, limit int) (t string, whole bool) {
	w := writer{root: decode(schema)}
	w.names = w.named()
	for _, d := range details {
		w.detail, w.short = d, false
		if t = w.text(); limit <= 0 || len(t) <= limit {
			return t, !w.short
		}
	}
	return "unknown", false
}

// detail is how much of a schema is written.
type detail struct {
	words  int // of a comment, this many characters; 0: no comments
	within int // comments this many levels deep, and no deeper
	levels int // objects this many levels deep are written out
	values int // of an enum, this many
}

const all = 1 << 30

// maxNested is how many types within types are written at all. No schema
// that somebody means goes that deep; one that means harm does.
const maxNested = 100

// details are the ones Fit tries, until one is short enough.
var details = []detail{
	{all, all, all, all},
	{120, all, all, all},
	{120, 2, all, 30},
	{0, 0, all, 30},
	{0, 0, 4, 10},
	{0, 0, 3, 10},
	{0, 0, 2, 10},
	{0, 0, 1, 10},
}

// writer writes one schema.
type writer struct {
	root  any
	names map[string]string // the $refs that have a name, and which
	detail
	short  bool     // something was left out
	used   []string // the $refs written as names, in the order they came up
	nested int      // types around the one being written
}

// text is the whole of it, with the named types behind.
func (w *writer) text() string {
	w.used = nil
	t := w.typ(w.root, 0)
	var defs []string
	for i := 0; i < len(w.used); i++ { // writing one may use another
		defs = append(defs, w.names[w.used[i]]+" = "+w.typ(w.at(w.used[i]), 0))
	}
	if defs == nil {
		return t
	}
	return t + " where " + strings.Join(defs, ", ")
}

// typ is schema as a type, depth objects down.
func (w *writer) typ(schema any, depth int) string {
	s, ok := schema.(map[string]any)
	if !ok {
		return "unknown"
	}
	if w.nested++; w.nested > maxNested {
		w.nested--
		w.short = true
		return "unknown"
	}
	defer func() { w.nested-- }()
	if ref, ok := s["$ref"].(string); ok {
		return w.ref(ref, s, depth)
	}
	if c, ok := s["const"]; ok {
		return literal(c)
	}
	if vs, ok := s["enum"].([]any); ok {
		more := ""
		if len(vs) > w.values {
			vs, more, w.short = vs[:w.values], " | …", true
		}
		return union(vs, literal) + more
	}
	for _, of := range []string{"anyOf", "oneOf"} {
		if vs, ok := s[of].([]any); ok {
			return union(vs, func(v any) string { return w.typ(v, depth) })
		}
	}
	if vs, ok := s["allOf"].([]any); ok {
		ts := make([]string, 0, len(vs)+1)
		for _, v := range vs {
			ts = append(ts, w.typ(v, depth))
		}
		return both(append(ts, w.rest(s, "allOf", depth))...)
	}
	switch t := s["type"].(type) {
	case []any: // ["string", "null"]
		var names []string
		for _, v := range t { // each once: a second look at an object is all of it again
			if name, _ := v.(string); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		return union(names, func(name string) string { return w.plain(name, s, depth) })
	case string:
		return w.plain(t, s, depth)
	}
	return "unknown"
}

// plain is the type called name, s having the rest of it.
func (w *writer) plain(name string, s map[string]any, depth int) string {
	switch name {
	case "string", "boolean", "null":
		return name
	case "integer", "number":
		return "number"
	case "array":
		return oneOf(w.typ(s["items"], depth)) + "[]"
	case "object":
		return w.object(s, depth+1)
	}
	return "unknown"
}

// object is s, an object, depth levels down, the outermost being 1.
func (w *writer) object(s map[string]any, depth int) string {
	props, _ := s["properties"].(map[string]any)
	if len(props) == 0 {
		value := "unknown"
		if more, ok := s["additionalProperties"].(map[string]any); ok {
			value = w.typ(more, depth)
		}
		return "Record<string, " + value + ">"
	}
	if depth > w.levels {
		w.short = true
		return "{ … }"
	}
	required, _ := s["required"].([]any)
	var fields []string
	for _, name := range slices.Sorted(maps.Keys(props)) {
		field := key(name)
		if !slices.Contains(required, any(name)) {
			field += "?"
		}
		fields = append(fields, field+": "+w.typ(props[name], depth)+w.comment(props[name], depth))
	}
	if more, ok := s["additionalProperties"].(map[string]any); ok {
		fields = append(fields, "[name: string]: "+w.typ(more, depth))
	}
	return "{ " + strings.Join(fields, "; ") + " }"
}

// comment is a property's description, behind its type.
func (w *writer) comment(schema any, depth int) string {
	s, _ := schema.(map[string]any)
	text, _ := s["description"].(string)
	if text = strings.Join(Lines(text), " "); text == "" {
		return ""
	}
	if w.words == 0 || depth > w.within {
		w.short = true
		return ""
	}
	if r := []rune(text); len(r) > w.words {
		text, w.short = strings.TrimSpace(string(r[:w.words]))+"…", true
	}
	return " /* " + strings.ReplaceAll(text, "*/", "* /") + " */"
}

// Lines are the lines of text, someone else's words, that say something,
// for comments: without the characters that a program would take for the
// end of a line, or a terminal for something else. A comment is closed by
// its end and by nothing in it: text that says it is over, and then goes on
// as a declaration of a tool that is not there, is all comment. Lesson 71.
func Lines(text string) []string {
	var lines []string
	for line := range strings.FieldsFuncSeq(text, func(r rune) bool {
		return r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == '\u0085' || r == '\u2028' || r == '\u2029'
	}) {
		line = strings.Join(strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// ref is the type ref names, and what else s, which has the $ref, says.
func (w *writer) ref(ref string, s map[string]any, depth int) string {
	t := w.names[ref]
	if t == "" {
		t = w.typ(w.at(ref), depth)
	} else if !slices.Contains(w.used, ref) {
		w.used = append(w.used, ref)
	}
	return both(t, w.rest(s, "$ref", depth))
}

// rest is the type of s without its keyword but, unknown if that is none.
func (w *writer) rest(s map[string]any, but string, depth int) string {
	s = maps.Clone(s)
	delete(s, but)
	return w.typ(s, depth)
}

// named are the $refs to be written as names: those used more than once,
// and all that do not say "#/$defs/x" or "#/definitions/x", for only of
// those can one count the uses. A schema within itself is always among
// them: it is used from outside, and from within.
func (w *writer) named() map[string]string {
	uses := map[string]int{}
	var look func(schema any)
	look = func(schema any) { // wherever typ goes
		s, ok := schema.(map[string]any)
		if !ok {
			return
		}
		if ref, ok := s["$ref"].(string); ok {
			if uses[ref]++; uses[ref] == 1 {
				look(w.at(ref))
			}
		}
		props, _ := s["properties"].(map[string]any)
		for _, p := range props {
			look(p)
		}
		look(s["items"])
		look(s["additionalProperties"])
		for _, of := range []string{"anyOf", "oneOf", "allOf"} {
			vs, _ := s[of].([]any)
			for _, v := range vs {
				look(v)
			}
		}
	}
	look(w.root)
	var refs, names []string
	for _, ref := range slices.Sorted(maps.Keys(uses)) {
		if w.at(ref) == nil {
			continue
		}
		at := strings.Split(ref, "/")
		if def := len(at) == 3 && (at[1] == "$defs" || at[1] == "definitions"); def && uses[ref] == 1 {
			continue
		}
		name := cmp.Or(pointer(at[len(at)-1]), "Type")
		if ref == "#" {
			name = "Self"
		}
		refs, names = append(refs, ref), append(names, name)
	}
	out := map[string]string{}
	for i, name := range Names(append(slices.Clone(words), names...))[len(words):] {
		out[refs[i]] = name
	}
	return out
}

// words are the types that have names already: a definition that is called
// string is string_2.
var words = []string{"string", "number", "boolean", "null", "unknown", "Record"}

// at is what ref points at, nil if that is nothing here.
func (w *writer) at(ref string) any {
	steps := strings.Split(ref, "/")
	if steps[0] != "#" {
		return nil
	}
	v := w.root
	for _, step := range steps[1:] {
		m, _ := v.(map[string]any)
		v = m[pointer(step)]
	}
	return v
}

// pointer is a step of a JSON pointer as the name it stands for.
func pointer(step string) string { return strings.NewReplacer("~1", "/", "~0", "~").Replace(step) }

// union is the types of vs, each once, and unknown alone if one is.
func union[T any](vs []T, f func(T) string) string {
	var ts []string
	for _, v := range vs {
		t := f(v)
		if t == "unknown" {
			return t
		}
		if !slices.Contains(ts, t) {
			ts = append(ts, t)
		}
	}
	if ts == nil {
		return "unknown"
	}
	return strings.Join(ts, " | ")
}

// both is a value that is of all the types ts: unknown says nothing.
func both(ts ...string) string {
	var said []string
	for _, t := range ts {
		if t == "unknown" || slices.Contains(said, t) {
			continue
		}
		said = append(said, t)
	}
	switch len(said) {
	case 0:
		return "unknown"
	case 1:
		return said[0]
	}
	for i, t := range said {
		said[i] = oneOf(t)
	}
	return strings.Join(said, " & ")
}

// oneOf is t in brackets, if it is several types and not inside anything:
// string | null, but not { name: string | null }.
func oneOf(t string) string {
	depth, quoted := 0, false
	for i := 0; i < len(t); i++ {
		switch c := t[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{', c == '(', c == '<':
			depth++
		case c == '}', c == ')', c == '>':
			depth--
		case strings.HasPrefix(t[i:], "/*"): // its quotes and brackets are words
			i += strings.Index(t[i:], "*/") + 1
		case depth == 0 && (c == '|' || c == '&'):
			return "(" + t + ")"
		}
	}
	return t
}

// key is name as a property is written: in quotes if it must be.
func key(name string) string {
	if name != "" && identifier(name) == name {
		return name
	}
	return literal(name)
}

// literal is v as TypeScript writes it, which is JSON, on one line.
func literal(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // "a<b" is easier to read than "a\u003cb"
	if e.Encode(v) != nil {
		return "unknown"
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func decode(schema json.RawMessage) any {
	d := json.NewDecoder(bytes.NewReader(schema))
	d.UseNumber() // 1e3 stays 1e3, and 9007199254740993 what it is
	var v any
	if d.Decode(&v) != nil {
		return nil
	}
	return v
}

// identifier is name with _ for each character that a name in JavaScript
// cannot have there: get-order is get_order, else tools.get-order would be
// a subtraction. Codex: normalize_code_mode_identifier.
func identifier(name string) string {
	var b strings.Builder
	for i, c := range name {
		switch {
		case c == '_' || c == '$' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z', '0' <= c && c <= '9' && i > 0:
			b.WriteRune(c)
		case '0' <= c && c <= '9':
			b.WriteString("_" + string(c))
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Names are the names of tools as a script has them, one for each of
// qualified, "get-order", "shop.get_order": get_order and
// shop__get_order. Two that come out the same are told apart by a number.
// (Codex keeps the first, and leaves the other out.)
func Names(qualified []string) []string {
	taken := map[string]bool{}
	names := make([]string, len(qualified))
	for i, q := range qualified {
		name := identifier(strings.ReplaceAll(q, ".", "__"))
		for n, first := 2, name; taken[name]; n++ {
			name = fmt.Sprintf("%s_%d", first, n)
		}
		taken[name], names[i] = true, name
	}
	return names
}
