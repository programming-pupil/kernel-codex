package session

import (
	"fmt"
	"sync"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 97: how much a model takes, as its server lets on. kcodex goes by the catalog,
// and by model_context_window. A model the catalog does not have it takes for one of
// 272,000 tokens (models.Fallback). On a machine of one's own that may be 32,000, for the
// server was started so; then the line at 90% is never reached, and every request from
// some point on is refused.

// windows are what a session learned, by model: no more than so many tokens. It is for
// this session only, and not in its file: one word of a server that had a bad moment
// would else hold for good. To learn it anew costs one request that is refused.
type windows struct {
	mu   sync.Mutex
	most map[string]int64
	told map[string]int64 // what the user was told of
}

// refused notes that the server of a model found a request of size tokens too long, as
// kcodex counts, and what it said of it; and took a shorter one. If it takes none, then
// what is wrong is not the length, or not only: with a window of 500 tokens on record the
// session would be stuck once the server is well again.
func (w *windows) refused(name string, size int64, long model.TooLong) {
	most := atMost(size, long)
	if w == nil || most <= 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if now, ok := w.most[name]; ok && now <= most {
		return
	}
	if w.most == nil {
		w.most, w.told = map[string]int64{}, map[string]int64{}
	}
	w.most[name] = most
}

// atMost is how many tokens a model takes at most, as kcodex counts, if its server found a
// request of size tokens too long, and what it said of it; 0: that says nothing of tokens.
func atMost(size int64, long model.TooLong) int64 {
	switch {
	case long.Bytes || size <= 0:
		return 0
	case long.Had > 0:
		size = size * long.Limit / long.Had
	case long.Limit > 0:
		size = min(size, long.Limit)
	}
	return max(size, 1)
}

// on is m, the entry of a model, with a window that is no larger than the server lets on.
func (w *windows) on(name string, m models.Info) models.Info {
	if w == nil {
		return m
	}
	w.mu.Lock()
	most, ok := w.most[name]
	w.mu.Unlock()
	if now := m.ResolvedContextWindow(); !ok || now > 0 && now <= most {
		return m
	}
	m.ContextWindow = most
	if m.EffectiveContextWindowPercent == 0 {
		m.EffectiveContextWindowPercent = 95
	}
	return m
}

// news is what there is to tell the user of a model whose window is taken for so many
// tokens: that it is a good deal less, and how much; 0: nothing, or they know.
func (w *windows) news(name string, window int64) int64 {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	most, ok := w.most[name]
	if !ok || w.told[name] == most || window > 0 && most > window*9/10 { // that much a guess may be off
		return 0
	}
	w.told[name] = most
	return most
}

// tellWindow tells the user that the model takes less than kcodex took it for, if that was
// learned, and what to do so that the next session knows.
func (tc *turnContext) tellWindow() {
	name := tc.cfg.Engine.ModelName
	var m models.Info
	if tc.cfg.Lookup != nil {
		m = tc.cfg.Lookup(name)
	}
	most := tc.cfg.windows.news(name, m.ResolvedContextWindow())
	if most == 0 {
		return
	}
	took := "nobody said how much it takes"
	if n := m.ResolvedContextWindow(); n > 0 {
		took = fmt.Sprintf("kcodex took it for %d", n)
	}
	tc.emit(TurnEvent{engine.Warning{Message: fmt.Sprintf("the server says that a request was too long for %s: it takes no more than about %d tokens, and %s. This session goes by the smaller number from here on. "+
		"To start with it, put model_context_window = %d into config.toml", name, most, took, most)}})
}
