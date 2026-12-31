package session

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 101: what tools returned long ago gives way to a few lines, and the path of a file
// that has all of it. When, and what stays, package shorten says. This is what a session
// knows and that does not: which results have to stay as they are, where the file is, how
// long ago the server had the conversation.

// older finds what is old in a conversation, for the model of cfg to go on with it.
type older struct {
	cfg    *Config
	saving saving
	id     string // the session's
	items  []codexapi.Item
	calls  map[string]codexapi.Item
}

// older is that of items, the conversation. false: nothing of it is to be made short, for
// that is off, or the model could not read a file.
func (s *Session) older(cfg *Config, v saving, items []codexapi.Item) (older, bool) {
	if !cfg.ShortenOutputs || v.how == "" || len(items) == 0 {
		return older{}, false
	}
	o := older{cfg: cfg, saving: v, id: s.id, items: items, calls: map[string]codexapi.Item{}}
	for _, it := range items {
		if it.IsToolCall() {
			o.calls[it.CallID] = it
		}
	}
	return o, true
}

// look is what there is to shorten.
func (o older) look() shorten.Plan {
	return shorten.Look(o.items, promptcache.RatesOf(o.cfg.Engine.ModelName, o.cfg.Engine.CacheTTL), func(i int) (codexapi.Item, int64, bool) {
		return o.short(o.items[i], func(body string) (string, bool) {
			k, room := o.saving.folder.Like(body)
			return k.Note(spill.Part{}, o.saving.how), room
		})
	})
}

// cold says that the server has nothing of the conversation that this model could go on
// from: another one had it last, or another provider's, or it was too long ago, or it had other
// tools, now being those of the next request; it reads them first. To go back to a model within
// the half hour would find some of what that one had; nobody keeps count of that. If nobody
// knows when it had it last, it is not said to be cold.
func (c *Config) cold(last answerer, kept promptcache.Kept, beside []codexapi.Tool, now *requestTools) bool {
	if last.model != c.Engine.ModelName || last.provider != c.elsewhere() || !kept.Read.IsZero() && c.left(kept) == 0 {
		return true
	}
	return beside != nil && !slices.EqualFunc(beside, now.beside(), sameTool)
}

// left is for how long the server is sure to have kept in its cache yet. Lesson 105.
func (c *Config) left(kept promptcache.Kept) time.Duration {
	return kept.Left(c.Engine.CacheTTL, c.since)
}

// since is how long ago at was. Both of the computer's clocks count (clock.Between): the one
// that only goes forward stands still while the machine sleeps, and a night would be no time at
// all; the one on the wall may be set back, and then nothing would ever be over. Lesson 105.
func (c *Config) since(at time.Time) time.Duration {
	if c.ago != nil {
		return c.ago(at)
	}
	return clock.Between(at, time.Now())
}

// short is what is to stay of it, the result of a tool, and how many bytes of pictures go.
// save puts what it says into a file, and returns the words for where that is. false: it
// stays as it is.
//
// These do: what the user answered, for those are the user's words; what a script said
// after its call was over, which is told by its place (Lesson 73); a picture that is in no
// file; what was too long as it came in, and for its file too; and what is short already.
// The tools a search found, which the server knows from there and from nowhere else (Lesson
// 65), are no text: with a note for it, they would only be longer.
func (o older) short(it codexapi.Item, save func(body string) (note string, ok bool)) (_ codexapi.Item, bytes int64, _ bool) {
	if _, _, notice := it.Notice(); notice {
		return it, 0, false
	}
	call := o.calls[it.CallID]
	switch call.QualifiedName() {
	case "request_user_input", ask.AsyncTool:
		return it, 0, false
	}
	text := it.Result().String()
	if shorten.Done(text) {
		return it, 0, false
	}
	if it.Result().HasImage() {
		return o.picture(call, it)
	}
	if it.OutputParts != nil {
		text = excerpt.Text(it.OutputParts)
	}
	note, part := o.saved(text)
	switch {
	case !part && note != "": // that file is gone: what is here is all there is
		text = strings.Replace(text, note, "", 1)
	case part && spill.Notes(note)[0].Start:
		// The end of it is here, and not in the file.
		return it, 0, false
	}
	if !part {
		var ok bool
		if note, ok = save(shorten.Body(text)); !ok {
			return it, 0, false
		}
	}
	return withText(it, shorten.Text(text, note, part)), 0, true
}

// withText is it with text for all that it says.
func withText(it codexapi.Item, text string) codexapi.Item {
	it.Output, it.OutputParts, it.Cut = text, nil, codexapi.Cut{}
	return it
}

// picture is short for a picture that call brought. A file of it there has to be, and a
// tool that shows it: it is not kept a second time, as text is. What is in the file may be
// another by now, and the model is told so.
func (o older) picture(call, it codexapi.Item) (_ codexapi.Item, bytes int64, _ bool) {
	there := tools.Turn{Cwd: o.cfg.Cwd, Pictures: o.cfg.ImageGen.SessionDir(o.id)}
	path := fromTool("", call, it.OutputParts).Path
	if path == "" || !o.cfg.looks() || !tools.IsPicture(there, path) {
		return it, 0, false
	}
	var said []string
	for _, p := range it.OutputParts {
		switch {
		case p.Type == "input_image" && bytes > 0:
			return it, 0, false // two pictures, and one path
		case p.Type == "input_image":
			bytes = int64(len(p.ImageURL))
		case p.Text != "":
			said = append(said, p.Text)
		}
	}
	return withText(it, strings.Join(append(said, shorten.Picture(path)), "\n")), bytes, true
}

// saved is what text, a result, says at its end of the file that has all of it: it was too
// long as it came in (Lesson 92). "": it says nothing. there says whether the file is.
func (o older) saved(text string) (note string, there bool) {
	for text = strings.TrimRight(text, "\n"); text != ""; {
		i := strings.LastIndexByte(text, '\n')
		line := text[i+1:]
		text = text[:max(i, 0)]
		if said := spill.Notes(line); len(said) == 1 {
			f, err := o.saving.folder.File(said[0].Path)
			if err == nil {
				_ = f.Close()
			}
			return line, err == nil
		}
		if !strings.HasPrefix(line, "[kcodex: ") { // what a tool adds below that
			break
		}
	}
	return "", false
}

// made are the results of p made short, those of which all is in a file by now, and what
// there is to say of it.
func (o older) made(p shorten.Plan) (short []codexapi.Item, tokens int64, ev engine.Shortened) {
	for _, old := range p.Old {
		it, bytes, ok := o.short(o.items[old.At], func(body string) (string, bool) {
			k, whole := o.saving.folder.SaveWhole(body)
			if whole {
				ev.Dir = filepath.Dir(k.Path)
			}
			return k.Note(spill.Part{}, o.saving.how), whole
		})
		if !ok {
			continue // no room for it in the folder any more: then it stays, for it would be gone
		}
		if short, tokens = append(short, it), tokens+old.Spares; bytes > 0 {
			ev.Pictures++
		}
	}
	ev.Outputs = len(short)
	return short, max(tokens, 0), ev
}

// asCounted is tokens, a guess, of which the server counts fewer as a rule: by as much as
// it did of all that it has counted. More than that is not taken off, for a request that is
// said to be too big does less harm than one too small (Lesson 88).
func (o older) asCounted(tokens int64, last lastTurn, tools int64) int64 {
	guess := tools + estimate(o.items[:min(last.items, len(o.items))], 0)
	if last.tokens <= 0 || guess <= last.tokens {
		return tokens
	}
	return tokens * last.tokens / guess
}

// tooMuch is by how much the request of l, a look at it, is to get shorter for it to be
// worth it to go on without a summary; 0: it is not too long. It is to come to three
// quarters of the line. Right under the line it would be there again after a request or
// two, and each time all of it is read anew.
func (l look) tooMuch() int64 {
	if l.at == 0 {
		return 0
	}
	return max(l.counted-l.at*3/4, 1)
}

// old is what there is to shorten before the turn's next request, which l is a look at, and
// why, if it is time for that.
func (tc *turnContext) old(l look) (o older, p shorten.Plan, why shorten.Why, due bool) {
	if tc.short.noFile {
		return older{}, shorten.Plan{}, "", false
	}
	o, ok := tc.older(tc.whole.ForPrompt())
	if !ok {
		return older{}, shorten.Plan{}, "", false
	}
	last, tools := tc.last.get()
	p = o.look()
	over := l.tooMuch()
	if spares := o.asCounted(p.Spares, last, tools); over > 0 && spares > 0 {
		over = over * p.Spares / spares // as guessed
	}
	if r := tc.short.refused; r != nil && r.long.Bytes && p.Bytes >= shorten.MostPictures/8 {
		return o, p, shorten.Heavy, true // the server has said how much is too much
	}
	if len(p.Old) == 0 {
		return o, p, "", false
	}
	kept, beside := tc.last.sent()
	why, due = p.Now(o.cfg.cold(last.by, kept, beside, tc.req), over)
	if why == shorten.Cold && newlyShort(tc.window, last) {
		return o, p, "", false
	}
	return o, p, why, due
}

// newlyShort says that the conversation was made short, and that the model has not answered
// since. The server has nothing of it, and what stands after the summary could be made shorter
// for nothing; but that is there because the summary was written before it came, and does not
// speak of it (Lesson 104). The model is to read it once as it is, with the summary, and then it
// is as old as anything else.
func newlyShort(window int64, last lastTurn) bool { return window > 0 && last.items == 0 }

// shortenOld makes short what tools returned long ago, if it is time for that before the
// turn's next request, which l is a look at. false: nothing is another than it was.
//
// The files are written first. Whatever happens then, the conversation says nothing that
// is not so. A turn that is over by now writes none.
func (tc *turnContext) shortenOld(ctx context.Context, m models.Info, l look) bool {
	o, p, why, due := tc.old(l)
	if !due || ctx.Err() != nil {
		return false
	}
	short, tokens, ev := o.made(p)
	if len(short) == 0 {
		tc.short.noFile = true // nor will there be the next time
		return false
	}
	last, tools := tc.last.get()
	ev.Why, ev.Before = why, tc.size(m, nil)
	if !tc.replaceOld(short, o.asCounted(tokens, last, tools), ev) {
		return false
	}
	if r := tc.short.refused; r != nil { // it is another request now: the server is asked again
		tc.short.refused, tc.short.unproven = nil, r
	}
	return true
}

// shortenIdle is shortenOld between two turns, before a warmup sends the conversation
// ahead. If that is too long, it stays as it is: what is to be done about it is for the turn
// to find out.
func (s *Session) shortenIdle(cfg *Config, m models.Info) {
	o, ok := s.older(cfg, s.saving(cfg), s.history.ForPrompt())
	if !ok {
		return
	}
	p, req := o.look(), cfg.requestTools(m, o.items)
	why, due := p.Now(cfg.cold(s.last.by, s.kept, s.lastBeside, req), 0)
	if !due || why == shorten.Cold && newlyShort(s.window, s.last) {
		return
	}
	size := s.last.size(s.lastTools, o.items, req, m.UsableContextWindow())
	if s.tooMuchFor(cfg, m, size.Total()) {
		return
	}
	short, tokens, ev := o.made(p)
	if len(short) == 0 {
		return
	}
	ev.Why, ev.Before = why, size
	s.shortenOutputs("", short, o.asCounted(tokens, s.last, s.lastTools), ev)
}

// shortenOutputs puts short, results of tools, in the place of those they are short for: in
// memory, in the file, and for the client, in that order. tokens is about how many the
// conversation has less for it, and after how big a request is then.
func (s *Session) shortenOutputs(id string, short []codexapi.Item, tokens int64, ev engine.Shortened) {
	s.history.Shorten(short...)
	s.last.spare(tokens)
	s.lastRead = lastRead{} // the server has read another one. Lesson 104
	s.persist(rollout.ShortenedTo(short, tokens))
	ev.After = ev.Before
	if n := &ev.After.Counted; *n > 0 {
		*n = max(*n-tokens, 0)
	} else { // the server does not count: all of it is a guess
		ev.After.Estimated = max(ev.After.Estimated-tokens, 0)
	}
	s.deliver(Event{ID: id, Msg: TurnEvent{ev}})
}

// spare takes tokens off what the last reply counted: what they were is not there any more.
func (l *lastTurn) spare(tokens int64) {
	if l.tokens > 0 {
		l.tokens = max(l.tokens-tokens, 1) // 0: nothing was counted
	}
}

// shorten is Restore's, for a line that says what was made short.
func (r *Restored) shorten(items []codexapi.Item, s rollout.Shortened) {
	for _, it := range s.Items() {
		if i := history.Answers(items, it.CallID); i >= 0 {
			items[i] = it
		}
	}
	r.last.spare(s.Tokens)
}
