package fragment

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// AboutTools says whether it tells the model which tools it has: it gives them
// (additional_tools), or says that they changed (package declared, Lesson 85). It is here,
// and not there, for package dialect too, which writes a conversation for a server that reads
// none of that (Lesson 108).
func AboutTools(it codexapi.Item) bool {
	return it.Type == "additional_tools" || slices.ContainsFunc(aboutTools, func(k Kind) bool {
		for range Said([]codexapi.Item{it}, k) {
			return true
		}
		return false
	})
}

var aboutTools = []Kind{RemovedTools, RemovedNamespaces, NamespaceSays,
	ExecTools, RemovedExecTools} // Lesson 86
