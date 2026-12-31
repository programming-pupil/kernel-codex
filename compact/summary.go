package compact

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// NoSummary is why a reply that came whole is not the summary that was asked
// for. The model may do better if it is asked again.
type NoSummary struct {
	Why string // of the reply: "it called exec_command"
}

func (e *NoSummary) Error() string { return "the model wrote no summary: " + e.Why }

// Summary is the summary in reply, the answer to r; a *NoSummary if there is
// none. Only this reply is looked at, and only what it says as its answer.
//
// This is where a conversation is lost, if it is. Codex looks for the last thing
// the model said, in all of the history, and takes nothing for nothing: after a
// reply with no text in it the summary is the model's words from many turns ago
// (openai/codex#54584), or the bare line that introduces it, with nothing after
// (#60293), and all that was said is gone for that. A reply that goes on with the
// task instead has text as well, "let me look at the file first": so one with a
// call in it is none, whatever it says; and one that has to have headings, and
// has not, is none either. That last one catches a model that writes its calls
// out as text (#55508). With a prompt of the user's own nobody knows what it
// should look like: there, any text will do.
func (r Request) Summary(reply *codexapi.Response) (string, *NoSummary) {
	if calls := reply.ToolCalls(); len(calls) > 0 {
		var names []string
		for _, c := range calls {
			names = append(names, c.QualifiedName())
		}
		slices.Sort(names)
		return "", &NoSummary{"it called " + strings.Join(slices.Compact(names), ", ")}
	}
	if reply.EndTurn != nil && !*reply.EndTurn {
		return "", &NoSummary{"it said it was not done"}
	}
	text := reply.FinalAnswer()
	if text == "" {
		text = reply.OutputText()
	}
	text = strings.TrimSpace(text)
	switch {
	case text != "":
	case refused(reply):
		return "", &NoSummary{"it refused"}
	default:
		return "", &NoSummary{"it wrote nothing"}
	}
	if r.Notes != nil { // Lesson 109
		if lacks := r.Notes.Lacks(text); lacks != "" {
			return "", &NoSummary{lacks}
		}
		return text, nil
	}
	if r.Prompt == "" && !headed(text) {
		return "", &NoSummary{fmt.Sprintf("none of the headings is in what it wrote (%q)", start(text))}
	}
	return text, nil
}

func refused(reply *codexapi.Response) bool {
	return slices.ContainsFunc(reply.Output, func(it codexapi.Item) bool {
		return slices.ContainsFunc(it.Content, func(p codexapi.ContentPart) bool { return p.Type == "refusal" })
	})
}

// headed says whether a line of text is a heading of DefaultPrompt's, in
// whatever language, and has something after it.
func headed(text string) bool {
	_, after, ok := strings.Cut("\n"+text, "\n## ")
	_, under, _ := strings.Cut(after, "\n")
	return ok && strings.TrimSpace(under) != ""
}

// start is the first few words of text, for people.
func start(text string) string {
	const most = 60
	line, _, _ := strings.Cut(text, "\n")
	if r := []rune(line); len(r) > most {
		return string(r[:most]) + "…"
	}
	return line
}
