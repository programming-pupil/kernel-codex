package toolsearch

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// How many tools a search gives: DefaultLimit unless the model says, never
// more than MaxLimit. Eight is Codex's (TOOL_SEARCH_DEFAULT_LIMIT), and
// has the right tool among them 39 times in 40 on testdata/queries.txt,
// where three have it 35 times; each more is 50 or 60 tokens that stay in
// the history. Codex has no most: a model that asks for 500 gets them.
const (
	DefaultLimit = 8
	MaxLimit     = 20
)

// Split takes tools apart: now are those every request has, later those
// the model has to look for (DeferLoading). A namespace with both is in
// both, each with its own. Neither shares memory it would change with
// tools, and none in now or later is marked: codexapi marks what is found.
func Split(tools []codexapi.Tool) (now, later []codexapi.Tool) {
	for _, t := range tools {
		if t.Type != "namespace" {
			if t.DeferLoading {
				t.DeferLoading = false
				later = append(later, t)
			} else {
				now = append(now, t)
			}
			continue
		}
		var stay, wait []codexapi.Tool
		for _, fn := range t.Tools {
			if fn.DeferLoading {
				fn.DeferLoading = false
				wait = append(wait, fn)
			} else {
				stay = append(stay, fn)
			}
		}
		if len(stay) > 0 || len(wait) == 0 {
			now = append(now, codexapi.NamespaceTool(t.Name, t.Description, stay...))
		}
		if len(wait) > 0 {
			later = append(later, codexapi.NamespaceTool(t.Name, t.Description, wait...))
		}
	}
	return now, later
}

// All is tools with none of them to look for: every request has them all.
// tools is left as it was.
func All(tools []codexapi.Tool) []codexapi.Tool {
	all := slices.Clone(tools)
	for i := range all {
		all[i].DeferLoading = false
		all[i].Tools = slices.Clone(all[i].Tools)
		for j := range all[i].Tools {
			all[i].Tools[j].DeferLoading = false
		}
	}
	return all
}

// Size is how many bytes tools take in a request.
func Size(tools []codexapi.Tool) int {
	b, err := json.Marshal(tools)
	if err != nil {
		return 0 // a schema that is no JSON, which a Registry does not take
	}
	return len(b)
}

// parameters is Codex's schema; what it says of the query is kcodex's.
// The search compares words, and the model does well to know it. Asked for
// a refund in Chinese, gpt-6-luna wrote every query in English, the
// tools' language, and put two needs in one: then they compete for the
// same few places, and the tool for one of them may be left out.
var parameters = json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{`+
	`"query":{"type":"string","description":"What the tool should do, in a few words, in the language of the sources. It is words that are matched, not meanings. One thing at a time: for two things, search twice."},`+
	`"limit":{"type":"number","description":"At most this many tools. Default %d, at most %d."}},`+
	`"required":["query"],"additionalProperties":false}`, DefaultLimit, MaxLimit))

// Tool is tool_search as a request has it, for a model that has to look
// for later. Its description says where the tools come from, a line for
// each namespace (sources): it is all the model knows of them, and what
// tells it that there is something to look for. The same tools make the
// same description, byte for byte: it is at the head of every request.
//
// If the sources change, or how many tools there are, so does it, and the
// next request is read anew. That is why it is Finder that kcodex gives the
// model, since Lesson 84, unless the feature deferred_tool_world_state is off.
func Tool(later []codexapi.Tool) codexapi.Tool {
	n := New(later).Len()
	more := fmt.Sprintf("There are %d more tools", n)
	if n == 1 {
		more = "There is 1 more tool"
	}
	return codexapi.ToolSearch("Finds tools that are not in your list. "+more+", from the sources below. "+
		howToLook+"\n\nSources:\n"+sources(later), parameters)
}

const howToLook = "Search before you say that something cannot be done. The tools found are yours to call from then on. " +
	"If none fits, try other words; if none does then, there is no such tool."

// Finder is tool_search for a model that is told in the conversation where the
// tools come from (Sources): whatever they are, it is the same. Lesson 84.
func Finder() codexapi.Tool {
	return codexapi.ToolSearch("Finds tools that are not in your list. The last "+fragment.Of(fragment.Tools).Open+
		" message of the conversation says where they come from. "+howToLook, parameters)
}

// The sources take no more than these: maxAbout characters for what one
// says of itself, maxSources bytes for them all. Codex's numbers for its
// <tools> message.
const (
	maxAbout   = 250
	maxSources = 4 << 10
)

// sources lists where tools come from: "- billing: Invoices, payments and
// refunds." The descriptions are someone else's words, an MCP server's say:
// of each, the first line, without control characters. A tool in no
// namespace is listed by its name. What does not fit is counted.
func sources(tools []codexapi.Tool) string {
	var lines []string
	var alone []string // no namespace says what they are for
	for _, t := range tools {
		if t.Type != "namespace" {
			alone = append(alone, t.Name)
			continue
		}
		line := "- " + t.Name
		if about := firstLine(t.Description); about != "" {
			line += ": " + about
		}
		lines = append(lines, line)
	}
	if alone != nil {
		lines = append(lines, "- single tools: "+strings.Join(alone, ", "))
	}
	size := 0
	for i, l := range lines {
		if size += len(l) + 1; size > maxSources {
			lines = append(slices.Clip(lines[:i]), fmt.Sprintf("- and %d more", len(lines)-i))
			break
		}
	}
	return strings.Join(lines, "\n")
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxAbout {
		return string(r[:maxAbout]) + "…"
	}
	return s
}
