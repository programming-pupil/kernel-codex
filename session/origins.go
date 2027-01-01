package session

import (
	"slices"
	"sync"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/provenance"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 114: whoever is asked whether a call may run is told which of its words they never
// said, and where those were to read before the model wrote them (package provenance).

// hadRead is what the model had read when it wrote the calls that are about to run. They run
// in goroutines of their own, and a History is not for that: this is what the request had
// that the calls are an answer to. What came after that the model has not read.
type hadRead struct {
	mu    sync.Mutex
	items []codexapi.Item
	// scripted are the calls of the turn's scripts, with what came back. The model does not
	// read those, but the script does, and may make the next call of them.
	scripted []codexapi.Item
}

func (h *hadRead) sent(input []codexapi.Item) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = input
}

// done notes a call of a script's.
func (h *hadRead) done(d engine.ToolDone) {
	if d.Parent == "" {
		return
	}
	out := d.Call
	out.Type, out.Output, out.OutputParts = d.Call.Type+"_output", d.Output, d.Parts
	h.mu.Lock()
	defer h.mu.Unlock()
	h.scripted = append(h.scripted, d.Call, out)
}

func (h *hadRead) all() []codexapi.Item {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Concat(h.items, h.scripted)
}

// origins are r's, for whoever is asked about it.
func (tc *turnContext) origins(r approval.Request) []approval.Origin {
	w := provenance.Where{Folders: tc.saving.folder.Folders()}
	if a := tc.cfg.AgentsMD; a != nil {
		w.Trusted = a.Trusted != nil && a.Trusted(tc.cfg.where())
	}
	if tc.rules != nil {
		w.Own = tc.rules.Last().Own
	}
	return provenance.Find(tc.read(), r, w)
}

// read is what the model read before it made the calls that run now, and what was made short
// since. A summary says in the model's words what was said before: who said it is lost to
// the model, and not to kcodex, whose file has all of it. Not that of a session that keeps
// none, nor what was said in the one that this one was opened from (Lesson 109).
func (tc *turnContext) read() []codexapi.Item {
	items := tc.hadRead.all()
	if slices.ContainsFunc(items, lacks) {
		if saved, err := tc.past(); err == nil {
			return slices.Concat(EverSaid(saved), items)
		}
	}
	return items
}

// lacks says whether it stands for more than it says: what came before it, or what a tool
// returned.
func lacks(it codexapi.Item) bool {
	k, _ := fragment.KindOf(it)
	return it.IsSealed() || k == fragment.ConversationSummary || k == fragment.NewWindow ||
		it.IsToolOutput() && shorten.Done(it.Result().String())
}

// madeUp is tools.Turn.MadeUp: the pages a call of web.run has the server fetch now, whose
// address the model put together. In it may be anything the model has read, and the site
// gets to see it: that is how a page that fooled the model hears of what else it knows. An
// address that the user gave, or that a search found, has nothing in it that was not there
// before. Only Live fetches an address that the server does not know; and if the user said
// which sites may be searched, those are theirs, and no other is opened (Config.Allows).
//
// It makes that harder, and not impossible: a page may have a hundred links, and which of
// them the model opens says something too.
func (tc *turnContext) madeUp(c codexapi.SearchCommands) []string {
	if how := tc.cfg.WebSearch; how.Mode != websearch.Live || len(how.AllowedDomains) > 0 {
		return nil
	}
	items := tc.read()
	return slices.DeleteFunc(websearch.Addresses(c), func(a string) bool { return provenance.Copied(items, a) })
}
