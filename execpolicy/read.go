package execpolicy

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.starlark.net/resolve"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// A rules file is a program in Starlark: Python without files, without a network, without a
// clock. So a list of six commands can have a name, and a for can write six rules. It runs
// while kcodex starts, and nothing else starts before it is over. Starlark has no while and no
// recursion, so it always ends; but ten loops in one another end after hours, and
//
//	x = x + x
//
// forty times over is the memory of the machine, in forty steps. So the steps are counted
// (Starlark does that), and what they make is as well (limits.made): each + is done here
// (add). What else makes much out of little is not read at all: * and %, the methods of a
// string, any function but those below. Of the 272 files of rules that GitHub's search found on
// 2027-01-01, with 4300 rules in them, 3 had a + in them, 2 a for, and none any of those: it
// reads 268, and the other 4 are broken.

// limits are how much a file may be, and do.
type limits struct {
	bytes int    // of the file
	steps uint64 // of Starlark
	made  int    // the characters and the words it puts together
}

var usual = limits{bytes: 128 << 10, steps: 200_000, made: 1 << 20}

// Error is what is wrong with a file of rules.
type Error struct {
	File      string
	Line, Col int // 0: it is not about a line
	Msg       string
}

func (e *Error) Error() string {
	at := e.File
	if e.Line > 0 {
		at += fmt.Sprintf(":%d", e.Line)
	}
	if e.Col > 0 {
		at += fmt.Sprintf(":%d", e.Col)
	}
	return at + ": " + e.Msg
}

// Read reads the rules in text, which is the file name. If anything is wrong with it, there
// are none at all: what is wrong may be in the rule that forbids.
func Read(name, text string) (*Policy, error) { return read(name, text, usual) }

func read(name, text string, l limits) (*Policy, error) {
	if len(text) > l.bytes {
		return nil, &Error{File: name, Msg: fmt.Sprintf("it has %d bytes, and %d are the most that are read", len(text), l.bytes)}
	}
	f := &file{name: name, left: l.made, policy: &Policy{}}
	options := &syntax.FileOptions{TopLevelControl: true, GlobalReassign: true}
	tree, err := options.Parse(name, text, 0)
	if err != nil {
		return nil, f.wrong(err, text)
	}
	if err := f.stmts(tree.Stmts); err != nil {
		return nil, err
	}
	says := starlark.StringDict{
		"prefix_rule":     starlark.NewBuiltin("prefix_rule", f.prefixRule),
		"host_executable": starlark.NewBuiltin("host_executable", f.hostExecutable),
		"network_rule":    starlark.NewBuiltin("network_rule", f.networkRule),
		plus:              starlark.NewBuiltin(plus, f.add),
	}
	prog, err := starlark.FileProgram(tree, says.Has)
	if err != nil {
		return nil, f.wrong(err, text)
	}
	thread := &starlark.Thread{Name: name, Print: func(*starlark.Thread, string) {}}
	thread.SetMaxExecutionSteps(l.steps)
	if _, err := prog.Init(thread, says); err != nil {
		err = f.wrong(err, text)
		var e *Error
		if errors.As(err, &e) && thread.Steps >= l.steps {
			e.Msg = fmt.Sprintf("it goes on and on: kcodex stopped it after %d steps", l.steps)
		}
		return nil, err
	}
	for _, e := range f.examples { // now that all is known of where the programs are
		if err := e(); err != nil {
			return nil, err
		}
	}
	return f.policy, nil
}

// file is a file as it runs.
type file struct {
	name     string
	policy   *Policy
	left     int // of limits.made
	examples []func() error
}

func (f *file) at(pos syntax.Position, format string, args ...any) *Error {
	return &Error{File: f.name, Line: int(pos.Line), Col: int(pos.Col), Msg: fmt.Sprintf(format, args...)}
}

// fString is text in front of which there is an f.
var fString = regexp.MustCompile(`(?:^|[^\w"'])(?:[rR]?[fF][rR]?)["']`)

// wrong is err as an Error, with the line it is about.
func (f *file) wrong(err error, text string) error {
	var own *Error
	var unread syntax.Error
	var unknown resolve.ErrorList
	var ran *starlark.EvalError
	switch {
	case errors.As(err, &own):
		return own
	case errors.As(err, &unread):
		e := f.at(unread.Pos, "%s", unread.Msg)
		if lines := strings.Split(text, "\n"); e.Line > 0 && e.Line <= len(lines) && fString.MatchString(lines[e.Line-1]) {
			e.Msg = `kcodex does not read f"…": put the text together with +, or write it out`
		}
		return e
	case errors.As(err, &unknown):
		return f.at(unknown[0].Pos, "%s", unknown[0].Msg)
	case errors.As(err, &ran):
		for _, c := range slices.Backward(ran.CallStack) {
			if c.Pos.Line > 0 {
				return f.at(c.Pos, "%s", ran.Msg)
			}
		}
	}
	return &Error{File: f.name, Msg: err.Error()}
}

// stmts says what is in the program that kcodex does not read, before any of it runs, and puts
// add in the place of each +.
func (f *file) stmts(all []syntax.Stmt) error {
	for _, s := range all {
		var err error
		switch s := s.(type) {
		case *syntax.ExprStmt:
			s.X, err = f.expr(s.X)
		case *syntax.AssignStmt:
			if s.Op != syntax.EQ {
				return f.at(s.OpPos, "kcodex does not read %s in a rules file", s.Op)
			}
			s.RHS, err = f.expr(s.RHS)
		case *syntax.ForStmt:
			if s.X, err = f.expr(s.X); err == nil {
				err = f.stmts(s.Body)
			}
		default:
			return f.not(s)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// plus is the name add has in the program. No program can write it.
const plus = "+"

func (f *file) expr(x syntax.Expr) (syntax.Expr, error) {
	var err error
	all := func(xs []syntax.Expr) error {
		for i := range xs {
			if xs[i], err = f.expr(xs[i]); err != nil {
				return err
			}
		}
		return nil
	}
	switch x := x.(type) {
	case *syntax.Literal, *syntax.Ident:
		return x, nil
	case *syntax.ParenExpr:
		x.X, err = f.expr(x.X)
		return x, err
	case *syntax.ListExpr:
		return x, all(x.List)
	case *syntax.TupleExpr:
		return x, all(x.List)
	case *syntax.Comprehension:
		if x.Curly {
			break
		}
		for _, c := range x.Clauses {
			c, ok := c.(*syntax.ForClause)
			if !ok {
				return nil, f.not(x.Clauses[1])
			}
			if c.X, err = f.expr(c.X); err != nil {
				return nil, err
			}
		}
		x.Body, err = f.expr(x.Body)
		return x, err
	case *syntax.CallExpr:
		name, ok := x.Fn.(*syntax.Ident)
		if !ok || !slices.Contains([]string{"prefix_rule", "host_executable", "network_rule"}, name.Name) {
			break
		}
		for i, a := range x.Args {
			if named, ok := a.(*syntax.BinaryExpr); ok && named.Op == syntax.EQ {
				named.Y, err = f.expr(named.Y)
			} else {
				x.Args[i], err = f.expr(a)
			}
			if err != nil {
				return nil, err
			}
		}
		return x, nil
	case *syntax.BinaryExpr:
		if x.Op != syntax.PLUS {
			return nil, f.at(x.OpPos, "kcodex does not read %s in a rules file", x.Op)
		}
		both := []syntax.Expr{x.X, x.Y}
		if err := all(both); err != nil {
			return nil, err
		}
		return &syntax.CallExpr{Fn: &syntax.Ident{NamePos: x.OpPos, Name: plus}, Lparen: x.OpPos, Args: both, Rparen: x.OpPos}, nil
	}
	return nil, f.not(x)
}

// not says that n is no part of a rules file.
func (f *file) not(n syntax.Node) error {
	pos, _ := n.Span()
	what := "this"
	switch n := n.(type) {
	case *syntax.LoadStmt:
		return f.at(pos, "a rules file stands alone: there is no load. kcodex reads all that are in the folder")
	case *syntax.DefStmt, *syntax.LambdaExpr:
		what = "functions"
	case *syntax.IfStmt, *syntax.CondExpr, *syntax.IfClause:
		what = "if"
	case *syntax.CallExpr:
		switch fn := n.Fn.(type) {
		case *syntax.Ident:
			return f.at(pos, "there is no %s in a rules file: there are prefix_rule, host_executable and network_rule", fn.Name)
		case *syntax.DotExpr:
			what = "." + fn.Name.Name
		}
	case *syntax.DotExpr:
		what = "." + n.Name.Name
	case *syntax.DictExpr:
		what = "{}"
	case *syntax.IndexExpr, *syntax.SliceExpr:
		what = "[] behind a value"
	case *syntax.UnaryExpr:
		what = n.Op.String()
	}
	return f.at(pos, "kcodex does not read %s in a rules file", what)
}

// add is +, of two texts or two lists.
func (f *file) add(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	for _, a := range args {
		n, ok := a.(starlark.Sequence)
		if s, text := starlark.AsString(a); text {
			f.left -= len(s)
		} else if ok {
			f.left -= n.Len()
		}
	}
	if err := f.spent(); err != nil {
		return nil, err
	}
	return starlark.Binary(syntax.PLUS, args[0], args[1])
}

func (f *file) spent() error {
	if f.left < 0 {
		return errors.New("it makes too much out of little: kcodex stopped it")
	}
	return nil
}

// prefixRule is prefix_rule.
func (f *file) prefixRule(thread *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var pattern, yes, not, why starlark.Value
	decision := string(Allow)
	r := &Rule{File: f.name, Line: line(thread)}
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "pattern", &pattern, "decision?", &decision, "match?", &yes, "not_match?", &not,
		"justification?", &why, "canonical_matching?", &r.AnyCase); err != nil {
		return nil, err
	}
	switch r.Decision = Decision(decision); {
	case decision == "prompt-user": // Codex: and not another model in their place
		r.Decision = Prompt
	case r.Decision.strict() < 0:
		return nil, fmt.Errorf("%s: decision is %q, and can be allow, prompt or forbidden", fn.Name(), decision)
	}
	if why != nil && why != starlark.None {
		text, ok := starlark.AsString(why)
		if r.Why = text; !ok || strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("%s: the justification is a text, and not an empty one: leave it out, or say why", fn.Name())
		}
	}
	var err error
	if r.Pattern, err = f.words(pattern); err != nil {
		return nil, fmt.Errorf("%s: pattern: %w", fn.Name(), err)
	}
	for _, e := range []struct {
		name string
		list starlark.Value
		want bool
	}{{"not_match", not, false}, {"match", yes, true}} {
		lines, err := f.exampleLines(e.list)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", fn.Name(), e.name, err)
		}
		for _, words := range lines {
			f.examples = append(f.examples, func() error { return f.holds(r, words, e.want) })
		}
	}
	f.policy.Rules = append(f.policy.Rules, r)
	return starlark.None, f.spent()
}

// line is where the program is that calls.
func line(thread *starlark.Thread) int { return int(thread.CallFrame(1).Pos.Line) }

// words is a pattern: a list of words, or of lists of words.
func (f *file) words(v starlark.Value) (all [][]string, err error) {
	for _, x := range list(v) {
		words := []string{}
		if s, ok := starlark.AsString(x); ok {
			words = append(words, s)
		} else if words, err = f.texts(x); err != nil {
			return nil, err
		} else if len(words) == 0 {
			return nil, errors.New("there is an empty list in it")
		}
		f.left--
		if slices.Contains(words, "") {
			return nil, errors.New("there is an empty word in it")
		}
		all = append(all, words)
	}
	if len(all) == 0 {
		return nil, errors.New("it has to be a list of words, and there has to be one in it")
	}
	return all, f.spent()
}

// list are the elements of v, if it is a list.
func list(v starlark.Value) (all []starlark.Value) {
	if xs, ok := v.(starlark.Indexable); ok && v.Type() != "string" {
		for i := range xs.Len() {
			all = append(all, xs.Index(i))
		}
	}
	return all
}

// texts is a list of texts.
func (f *file) texts(v starlark.Value) ([]string, error) {
	xs := list(v)
	if f.left -= len(xs); f.left < 0 {
		return nil, f.spent()
	}
	all := make([]string, len(xs))
	for i, x := range xs {
		s, ok := starlark.AsString(x)
		if !ok {
			return nil, fmt.Errorf("there is %s in it, where a word belongs", x.Type())
		}
		all[i] = s
	}
	if xs == nil && v.Type() != "list" && v.Type() != "tuple" {
		return nil, fmt.Errorf("there is %s in it, where a word belongs", v.Type())
	}
	return all, nil
}

// exampleLines are the commands in a match or a not_match: each a text, or a list of words.
func (f *file) exampleLines(v starlark.Value) (all [][]string, err error) {
	if v == nil || v == starlark.None {
		return nil, nil
	}
	if v.Type() != "list" && v.Type() != "tuple" {
		return nil, fmt.Errorf("it has to be a list, and is %s", v.Type())
	}
	for _, x := range list(v) {
		var words []string
		if s, ok := starlark.AsString(x); ok {
			f.left -= len(s)
			if words, err = split(s); err != nil {
				return nil, fmt.Errorf("%q: %w", s, err)
			}
		} else if words, err = f.texts(x); err != nil {
			return nil, err
		}
		if len(words) == 0 {
			return nil, errors.New("there is an example in it without a word")
		}
		all = append(all, words)
	}
	return all, f.spent()
}

// holds says what is wrong if the command words is one that r is about, and should not be,
// or the other way round. An example is taken as Codex takes it, so that its files are read:
// the words as they are written, and a path for the program of that name, unless
// host_executable says otherwise.
func (f *file) holds(r *Rule, words []string, want bool) error {
	byName := path.IsAbs(words[0])
	if paths, ok := f.policy.Paths[path.Base(words[0])]; ok && !slices.Contains(paths, words[0]) {
		byName = false
	}
	if r.begins(words, byName) == want {
		return nil
	}
	text := make([]string, len(words))
	for i, w := range words {
		text[i] = quoted(w)
	}
	e := &Error{File: r.File, Line: r.Line, Msg: fmt.Sprintf("the rule %q should be about %q (match), and is not", r, strings.Join(text, " "))}
	if !want {
		e.Msg = fmt.Sprintf("the rule %q should not be about %q (not_match), and is", r, strings.Join(text, " "))
	}
	return e
}

// split is text as the words of one command, as Python's shlex has it: quotes and \ do what
// they do in a shell, and nothing else means anything.
func split(text string) (all []string, err error) {
	var b strings.Builder
	in := false
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case ' ', '\t', '\n', '\r':
			if in {
				all = append(all, b.String())
				b.Reset()
			}
			in = false
		case '\'':
			s, _, ok := strings.Cut(text[i+1:], "'")
			if !ok {
				return nil, errors.New("a ' is never closed")
			}
			b.WriteString(s)
			i, in = i+len(s)+1, true
		case '"':
			for i++; i < len(text) && text[i] != '"'; i++ {
				if text[i] == '\\' && i+1 < len(text) && strings.IndexByte(`"\$`+"`\n", text[i+1]) >= 0 {
					i++
				}
				b.WriteByte(text[i])
			}
			if i >= len(text) {
				return nil, errors.New(`a " is never closed`)
			}
			in = true
		case '\\':
			if i++; i == len(text) {
				return nil, errors.New("there is nothing behind the \\")
			}
			b.WriteByte(text[i])
			in = true
		default:
			b.WriteByte(c)
			in = true
		}
	}
	if in {
		all = append(all, b.String())
	}
	return all, nil
}

// hostExecutable is host_executable: which files are the program of a name.
func (f *file) hostExecutable(_ *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	var at starlark.Value
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "name", &name, "paths", &at); err != nil {
		return nil, err
	}
	paths, err := f.texts(at)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s: paths: %w", fn.Name(), err)
	case name == "" || strings.Contains(name, "/"):
		return nil, fmt.Errorf("%s: name is %q, and has to be a program's name alone", fn.Name(), name)
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) || path.Base(p) != name {
			return nil, fmt.Errorf("%s: %q is no absolute path of %s", fn.Name(), p, name)
		}
	}
	if f.policy.Paths == nil {
		f.policy.Paths = map[string][]string{}
	}
	f.policy.Paths[name] = paths
	return starlark.None, nil
}

// networkRule is network_rule: read, so that a file with one in it is, and not gone by. What a
// command may reach is for the proxy in front of it to say (Lesson 122).
func (f *file) networkRule(thread *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var host, protocol, decision, why string
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "host", &host, "protocol", &protocol, "decision", &decision, "justification?", &why); err != nil {
		return nil, err
	}
	f.policy.Ignored = append(f.policy.Ignored, fmt.Sprintf("%s:%d: network_rule is read, and nothing goes by it yet: %s to %s is as if it were not there", f.name, line(thread), quoted(decision), quoted(host)))
	return starlark.None, nil
}
