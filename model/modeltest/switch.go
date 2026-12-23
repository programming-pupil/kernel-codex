package modeltest

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// Lesson 35: reasoning that says which model wrote it, and the server's
// rule for which models may read it again.

// Reasoning is a reasoning item that model wrote. A real one's
// encrypted_content is opaque: only the server knows which model wrote
// it. The fake's says so in plain text, "fake:<model>:<id>", for Dropped
// to apply the server's rule to.
func Reasoning(model string) codexapi.Item {
	id := nextID("rs")
	return codexapi.Item{Type: "reasoning", ID: id, EncryptedContent: "fake:" + model + ":" + id}
}

// tiers are the tiers of a family of models, least capable first.
var tiers = []string{"luna", "terra", "sol", "astra"}

// Readable reports whether model to may read the reasoning model from
// wrote, by the rule of OpenAI's reasoning guide ("Reasoning item removal
// across requests"): only in the same family, and not on a less capable
// model of it. A model's family is its name up to the last "-", gpt-6 for
// gpt-6-luna, and its tier what follows. A model named some other way
// reads its own reasoning only.
func Readable(from, to string) bool {
	if from == to {
		return true
	}
	ff, ft, ok1 := strings.Cut(reverse(from), "-")
	tf, tt, ok2 := strings.Cut(reverse(to), "-")
	if !ok1 || !ok2 || ft != tt {
		return false
	}
	a, b := slices.Index(tiers, reverse(ff)), slices.Index(tiers, reverse(tf))
	return a >= 0 && b >= a
}

// reverse is s backwards, rune by rune: strings.Cut on it cuts at the
// last "-".
func reverse(s string) string {
	r := []rune(s)
	slices.Reverse(r)
	return string(r)
}

// Dropped is what the server leaves out of p's input before model p.Model
// sees it: the reasoning items, written by Reasoning, that p.Model may
// not read (Readable), each as InputTransformations says it, removed for
// model_mismatch. Every other item it leaves, as it does a real reasoning
// item it cannot tell the writer of.
func Dropped(p model.Prompt) []codexapi.InputTransformation {
	var out []codexapi.InputTransformation
	for _, it := range p.Input {
		if it.Type != "reasoning" {
			continue
		}
		rest, ok := strings.CutPrefix(it.EncryptedContent, "fake:")
		if !ok {
			continue
		}
		writer, _, _ := strings.Cut(rest, ":")
		if !Readable(writer, p.Model) {
			out = append(out, codexapi.InputTransformation{Type: "reasoning", ID: it.ID, Action: "removed", Reason: "model_mismatch"})
		}
	}
	return out
}

// Completing returns r with its Completed changed by f: what the server
// left out of the input, say, or how many tokens the request used. The
// last event of r must be a Completed, as it is for Items and Answer.
func (r Reply) Completing(f func(*codexapi.Completed)) Reply {
	n := len(r.Events) - 1
	done, ok := r.Events[n].(codexapi.Completed)
	if !ok {
		panic("modeltest: Completing a reply that does not end with Completed")
	}
	f(&done)
	r.Events = append(slices.Clone(r.Events[:n]), done)
	return r
}
