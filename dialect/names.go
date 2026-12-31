package dialect

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// maxName is the longest name of a function in Chat Completions: "Must be a-z, A-Z, 0-9, or
// contain underscores and dashes, with a maximum length of 64." (OpenAI's API reference,
// 2027-01-01). maxID is the longest call_id, in either API.
const (
	maxName = 64
	maxID   = 64
)

// tool is one by its own name, as the session knows it.
type tool struct{ space, name string }

// Names are the names a request has its tools under, and what each is to the session: so a
// call in the reply goes into the history as the session's own, and back to a server that
// knows namespaces as if it had never been elsewhere.
type Names struct {
	flat map[tool]string
	back map[string]codexapi.Item // by the name in the request: what a call of it is
}

// nameAll finds a name for each tool of r, and for each that a call in r is to: one that was
// taken away since is in the history still.
//
// A name depends on nothing but the tool, and on whether another would be called the same:
// orders__refund may be refund in orders, and a tool of that name as well. Then the one in a
// namespace gets a few letters more. Which are its own, and do not depend on which came
// first.
func nameAll(r Request, not Set) Names {
	n := Names{flat: map[tool]string{}, back: map[string]codexapi.Item{}}
	if !not.Has(Namespaces) && !not.Has(CustomTools) && !not.Has(ToolSearches) {
		return n
	}
	var all []tool
	is := map[tool]codexapi.Item{}
	taken := map[string]int{}
	add := func(t tool, call codexapi.Item) {
		if _, ok := is[t]; ok || t.name == "" {
			return
		}
		name := t.name
		if not.Has(Namespaces) {
			name = flat(t)
		}
		call.Namespace, call.Name = t.space, t.name
		all, is[t], n.flat[t] = append(all, t), call, name
		taken[name]++
	}
	each(r.Tools, not, add)
	for _, it := range r.Input {
		switch it.Type {
		case "function_call", "custom_tool_call":
			add(tool{it.Namespace, it.Name}, codexapi.Item{Type: it.Type})
		case "tool_search_output":
			each(it.LoadedTools(), not, add)
		}
	}
	for _, t := range all {
		if name := n.flat[t]; taken[name] > 1 && t.space != "" {
			n.flat[t] = marked(name, t)
		}
		n.back[n.flat[t]] = is[t]
	}
	return n
}

// each calls f for each tool in ts that the program runs, with what a call of it is to the
// session.
func each(ts []codexapi.Tool, not Set, f func(tool, codexapi.Item)) {
	for _, t := range ts {
		switch {
		case t.Type == "namespace":
			for _, fn := range t.Tools {
				f(tool{t.Name, fn.Name}, codexapi.Item{Type: "function_call"})
			}
		case t.Type == "custom":
			f(tool{"", t.Name}, codexapi.Item{Type: "custom_tool_call"})
		case t.Type == codexapi.ToolSearchTool && not.Has(ToolSearches):
			f(tool{"", t.Name}, codexapi.Item{Type: "tool_search_call"})
		case t.Type == "function":
			f(tool{"", t.Name}, codexapi.Item{Type: "function_call"})
		}
	}
}

// flat is t's name in one word: refund in orders is orders__refund. What may not be in one is
// a _, and one that is too long is cut; both get a few letters that are t's alone.
func flat(t tool) string {
	full := t.name
	if t.space != "" && t.space != codexapi.FunctionsNamespace {
		full = t.space + "__" + t.name
	}
	clean := strings.Map(plain, full)
	if clean == full && len(full) <= maxName {
		return full
	}
	return marked(clean, t)
}

func marked(name string, t tool) string {
	sum := sha256.Sum256([]byte(codexapi.QualifiedName(t.space, t.name)))
	mark := "_" + hex.EncodeToString(sum[:4])
	return name[:min(len(name), maxName-len(mark))] + mark
}

func plain(c rune) rune {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '_', c == '-':
		return c
	}
	return '_'
}

// of is what the tool that call it is to is called in the request.
func (n Names) of(space, name string) string {
	if f := n.flat[tool{space, name}]; f != "" {
		return f
	}
	return name
}

// Back is it, an item of the reply, as the session is to have it. One that the names say
// nothing of stays as it is: the session says what it says of any tool there is not.
func (n Names) Back(it codexapi.Item) codexapi.Item {
	if it.Type != "function_call" || it.Namespace != "" {
		return it
	}
	is, ok := n.back[it.Name]
	if !ok {
		return it
	}
	it.Namespace, it.Name = is.Namespace, is.Name
	switch is.Type {
	case "custom_tool_call":
		// Its id is a function_call's, which another kind of item is not to have.
		it.Type, it.ID, it.Input, it.Arguments = is.Type, "", textOf(it.Arguments), ""
	case "tool_search_call":
		it.Type, it.ID, it.Name, it.Execution = is.Type, "", "", "client"
	}
	return it
}

// Rewrites says whether Back makes another kind of item of it.
func (n Names) Rewrites(it codexapi.Item) bool { return n.Back(it).Type != it.Type }

// textArgs are the arguments of a function that stands for a custom tool: as the function
// takes them that apply_patch is for a model without custom tools. Lesson 56.
type textArgs struct {
	Input string `json:"input"`
}

// textOf is the text in arguments. A model may forget what goes around it: then all of it is
// the text.
func textOf(arguments string) string {
	var a struct {
		Input *string `json:"input"`
	}
	if json.Unmarshal([]byte(arguments), &a) != nil || a.Input == nil {
		return arguments
	}
	return *a.Input
}

// callID is id as the server takes it. A call and its output have the same one, and get the
// same.
func (s Set) callID(id string) string {
	switch {
	case s.Has(CallIDsOver9):
		if len(id) == 9 && strings.IndexFunc(id, func(c rune) bool { return c == '_' || c == '-' || plain(c) != c }) < 0 {
			return id
		}
		sum := sha256.Sum256([]byte(id))
		return fmt.Sprintf("%09s", new(big.Int).SetBytes(sum[:]).Text(62))[:9]
	case s.Has(LongCallIDs) && len(id) > maxID:
		sum := sha256.Sum256([]byte(id))
		return "call_" + hex.EncodeToString(sum[:12])
	}
	return id
}

// idKind is the one kind that callID goes by: nine letters are never too long.
func (s Set) idKind() Set {
	if s.Has(CallIDsOver9) {
		return CallIDsOver9
	}
	return LongCallIDs
}
