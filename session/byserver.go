package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 102: the server makes the conversation short, if the user wants it to
// (Config.CompactBy). It is asked with the request that would come next anyway, and one
// item more. What comes back, nobody can read (compact.ByServer).
//
// If it does not come to anything, the model writes a summary after all, and the user is
// told why. Codex has no such way back: where the provider makes conversations short, that
// is how it is done, and if it fails, the turn does (run_auto_compact in
// core/src/session/turn.rs; ways to do it, and no order among them).

// standIn is what takes the place of a conversation: the model's words, or, if it is not nil,
// what the server made.
type standIn struct {
	summary string
	sealed  *codexapi.Item
	anew    *anew // nobody sums it up. Lesson 107.
}

// Why the server was not asked, though the user wants it to do it.
var (
	errKeepWords = errors.New("what is to be kept above all, only the model can be told")
	errTooLong   = errors.New("the conversation does not fit the window, and the server cannot be told what was left out")
	// errNotAll: Lesson 103. It would be the same all over again the next time.
	errNotAll = errors.New("not every model that this session goes on with can open what it makes")
)

// serverMay says whether the server is to make the conversation short, by's model being the
// one it is asked with. false with an error: the user wants it to, and that is why not.
func (tc *turnContext) serverMay(by *turnContext, how *shortening, sq *squeeze) (bool, error) {
	if tc.cfg.CompactBy != compact.ByServer || tc.unsealed.has(by.cfg.Engine.ModelName) || tc.inWords.Load() {
		return false, nil // the second and the third were said when they were found out
	}
	if how.longer { // Lesson 103
		tc.inWords.Store(true)
		return false, errNotAll
	}
	from, to := by.cfg.Engine.ModelName, tc.cfg.Engine.ModelName
	made := rollout.SealedBy{Model: from, CompHash: by.cfg.model().CompHash, Provider: tc.cfg.provider()}
	switch {
	case from != to && tc.cfg.opens(tc.cfg.model(), made) != doesOpen:
		// What is made for one family no other reads. With a summary they all can go on.
		return false, fmt.Errorf("%s may not be able to read what the server makes with %s", to, from)
	case how.keep != "":
		return false, errKeepWords
	case sq.room > 0:
		return false, errTooLong
	}
	return true, nil
}

// serverMakes asks the server to make input short, in a request that is the conversation's
// next one, but for its last item. how counts it.
func (tc *turnContext) serverMakes(ctx context.Context, cfg engine.Config, how *shortening, input []codexapi.Item) (*codexapi.Item, error) {
	cfg.ToolChoice = nil // as in a turn: nobody has seen it call a tool then, and that would be no answer (compact.FromServer)
	reply, sent, err := engine.Ask(ctx, cfg, how.sent, append(input[:len(input):len(input)], codexapi.CompactionTrigger()))
	how.sent = sent
	if err != nil {
		return nil, err
	}
	made, err := compact.FromServer(reply)
	if err != nil {
		return nil, err
	}
	return &made, nil
}

// instead says whether the model is to write a summary now that the server, asked, failed
// with err; and whether the server is not to be asked again in this session, with this model,
// for it would do the same: it does not know what it is asked, or does something else. One
// that broke may do better the next time.
func instead(err error) (yes, never bool) {
	var none *compact.NotMade
	var un *model.Unsupported
	if errors.As(err, &none) || errors.As(err, &un) {
		return true, true
	}
	if _, shut := model.AsUnreadable(err); shut {
		return false, false // the model, asked in words, could not open it either (Lesson 103)
	}
	if !model.Otherwise(err) {
		return false, false
	}
	var ae *codexapi.APIError
	_, long := model.AsTooLong(err)
	return true, !long && errors.As(err, &ae) && ae.StatusCode >= 400 && ae.StatusCode < 500 && ae.StatusCode != http.StatusRequestTimeout
}
