// Lesson 56: custom tools, which Codex calls freeform.

package tools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Freeform makes a Tool out of a custom tool's description
// (codexapi.CustomTool) and a function that gets what the model wrote, as
// it wrote it: no JSON around it, nothing escaped. For what is text
// already, a patch, a program, a query; arguments that are several values
// belong in a function (New).
//
// A grammar in the description keeps the model to the form of the text.
// run still has to read it: a grammar cannot say that a name exists or a
// line is in a file, and a server that does not know grammars may send
// anything.
func Freeform(spec codexapi.Tool, run func(ctx context.Context, input string) (string, error)) Tool {
	return freeformTool{spec, run}
}

type freeformTool struct {
	spec codexapi.Tool
	run  func(ctx context.Context, input string) (string, error)
}

func (t freeformTool) Spec() codexapi.Tool { return t.spec }

func (t freeformTool) Handle(ctx context.Context, call Call) (string, error) {
	return t.run(ctx, call.Input)
}

// checkFormat says what is wrong with a custom tool's format, or nil. The
// API was seen to answer a grammar that uses a rule it does not define
// with a 500, "An error occurred while processing your request", and not a
// word on why: a client takes that for a fault of the server's that
// passes, and sends the same request again and again. So names are checked
// here, where the program starts. A regex, and the rest of a grammar, only
// the server can judge (it runs LLGuidance: Lark's syntax with parts left
// out, Rust's regexes).
func checkFormat(f *codexapi.ToolFormat) error {
	switch {
	case f == nil: // any text
		return nil
	case f.Type != "grammar" || f.Syntax != "lark" && f.Syntax != "regex":
		return fmt.Errorf("format %s, syntax %q: want a grammar in lark or regex", f.Type, f.Syntax)
	case strings.TrimSpace(f.Definition) == "":
		return errors.New("an empty grammar")
	case f.Syntax == "lark":
		return checkLark(f.Definition)
	}
	return nil
}

var (
	// What a name may be in without being a rule's: strings, comments,
	// regexes.
	larkText  = regexp.MustCompile(`"(?:\\.|[^"\\\n])*"i?|//[^\n]*|/(?:\\.|[^/\\\n])+/[imslux]*`)
	larkAlias = regexp.MustCompile(`->\s*\w+`)
	larkRule  = regexp.MustCompile(`^[?!]*([A-Za-z_]\w*)(?:\.-?\d+)?\s*:`)
	larkName  = regexp.MustCompile(`[A-Za-z_]\w*`)
)

// checkLark says which names a Lark grammar uses and does not define, and
// whether it has start, the rule the text begins at. It reads names, not
// the grammar; at anything of LLGuidance's own (%json, attributes) it
// gives up and says nothing.
func checkLark(grammar string) error {
	defined := map[string]bool{}
	var used []string
	for line := range strings.Lines(larkText.ReplaceAllString(grammar, " ")) {
		line = strings.TrimSpace(line)
		if names, ok := strings.CutPrefix(line, "%import"); ok { // common.LF, common.LF -> NL, common (A, B)
			for _, n := range larkName.FindAllString(names, -1) {
				defined[n] = true
			}
			continue
		}
		line = larkAlias.ReplaceAllString(strings.TrimPrefix(line, "%ignore"), "")
		if strings.ContainsAny(line, "%=<{") {
			return nil
		}
		if m := larkRule.FindStringSubmatch(line); m != nil {
			defined[m[1]] = true
			line = line[len(m[0]):]
		}
		used = append(used, larkName.FindAllString(line, -1)...)
	}
	if !defined["start"] {
		return errors.New("the grammar has no rule named start")
	}
	var missing []string
	for _, n := range used {
		if !defined[n] && !slices.Contains(missing, n) {
			missing = append(missing, n)
		}
	}
	if missing != nil {
		return fmt.Errorf("the grammar uses and does not define: %s", strings.Join(missing, ", "))
	}
	return nil
}
