package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/userinput"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 64: a search the session asks for itself, for a call of web.run.
// The call says what to look up. The rest the model does not say, and
// cannot get wrong: whose references these are, what the user allows, how
// much may come back, what the conversation is about. What comes back is
// the call's result, and nothing here is special after that: it is in the
// history, in the file, in every request from now on.

// Searcher asks a server to search. *codexapi.Client is one.
type Searcher interface {
	Search(ctx context.Context, req codexapi.SearchRequest) (*codexapi.SearchReply, error)
}

const (
	// searchTimeout is how long one call may take, its retries and all.
	// The searches tried for the lesson took one or two seconds. No limit
	// of its own was found in Codex.
	searchTimeout = time.Minute
	// searchRetries is how many times a search is asked for again. Codex:
	// request_max_retries, 4 by default.
	searchRetries = 4
	// maxSearchError is the most bytes of an error the model reads: a
	// server in the way may answer with a page of HTML. Codex's
	// MAX_SEARCH_ERROR_BYTES.
	maxSearchError = 1024
	// tailTokens is how much text the server gets of what the model said
	// between the user's last two messages, all of it together, and how
	// much of each of those two. Codex's ASSISTANT_CONTEXT_TOKEN_LIMIT; it
	// sends what the user said whole, a pasted log and all.
	tailTokens = 1000
)

// turnSearch is the web search of one turn.
type turnSearch struct {
	server Searcher
	how    websearch.Config
	id     string // the session's
	model  string // the turn's
	policy models.TruncationPolicy
	header http.Header
	book   func(spend.Entry) // Lesson 89
	// today is the day where the user is: the one the model is told, if it is
	// told where it works (Lesson 80). nil: this computer's.
	today func() string
	// tail is what of the conversation a search sends. A call runs in a
	// goroutine of its own, while the turn may be writing the history: the
	// tail is taken as a request for the model goes out, before the reply
	// that calls, and only read by the calls.
	tail atomic.Pointer[[]codexapi.Item]
}

// newSearch is the turn's web search, nil if it has none.
func (tc *turnContext) newSearch(m models.Info, meta *model.Metadata) *turnSearch {
	if tc.cfg.Searcher == nil || !tc.cfg.WebSearch.On() {
		return nil
	}
	h := http.Header{} // who asks, as Codex sends it: the session's id is in the body
	h.Set(codexapi.TurnMetadataHeader, meta.TurnMetadata())
	return &turnSearch{server: tc.cfg.Searcher, how: tc.cfg.WebSearch, id: tc.sessionID, model: tc.cfg.Engine.ModelName,
		policy: m.TruncationPolicy, header: h, today: tc.cfg.today, book: tc.bookIn()}
}

// asked notes what the turn asks the model with.
func (s *turnSearch) asked(input []codexapi.Item) {
	tail := searchTail(input)
	s.tail.Store(&tail)
}

// search looks up what a call of web.run asks for, and returns what the
// model reads.
func (s *turnSearch) search(ctx context.Context, cmds codexapi.SearchCommands) (string, error) {
	if err := s.how.Allows(cmds); err != nil {
		return "", err
	}
	most := tokensOf(s.policy)
	req := codexapi.SearchRequest{ID: s.id, Model: s.model, Commands: cmds, Settings: s.how.Settings(), MaxOutputTokens: most, Header: s.header}
	if tail := s.tail.Load(); tail != nil {
		req.Input = *tail
	}
	limited, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	reply, err := s.ask(limited, req)
	if err != nil {
		if ctx.Err() == nil && limited.Err() != nil {
			err = fmt.Errorf("no answer within %v", searchTimeout)
		}
		return "", searchError(err)
	}
	today := s.today
	if today == nil {
		today = (&Config{}).today
	}
	return forModel(today(), reply.Output)
}

// ask sends req, and sends it again if the server had trouble or could
// not be reached, as Codex does (request_max_retries): not an error of
// the request's own, and not a reply that is none.
func (s *turnSearch) ask(ctx context.Context, req codexapi.SearchRequest) (*codexapi.SearchReply, error) {
	for n := 1; ; n++ {
		reply, err := s.server.Search(ctx, req)
		s.searched(ctx, err) // Lesson 89
		if err == nil || n > searchRetries {
			return reply, err
		}
		var status *codexapi.APIError
		var sending *url.Error
		if !errors.As(err, &status) && !errors.As(err, &sending) {
			return nil, err
		}
		v := model.Classify(err)
		if v.Retry == model.Fatal {
			return nil, err
		}
		wait := engine.Backoff(n)
		if !v.At.IsZero() {
			wait = time.Until(v.At) // the server's word
		}
		if by, ok := ctx.Deadline(); ok && time.Until(by) < wait {
			return nil, err // there is no time for another
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// searchError is err as the model reads it. Of an error that is about the
// server or the key, and not about what was asked, it says that asking
// again is no use: nothing else keeps a model from trying.
func searchError(err error) error {
	msg := shortError(err)
	var ae *codexapi.APIError
	if errors.As(err, &ae) && slices.Contains([]int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound}, ae.StatusCode) {
		msg += "\nEvery search will fail this way: do not try again, and tell the user that the web could not be searched."
	}
	return fmt.Errorf("the web search failed: %s", msg)
}

// shortError is what err says, cut to maxSearchError.
func shortError(err error) string {
	const cut = "… [truncated]"
	msg := err.Error()
	if len(msg) > maxSearchError {
		end := maxSearchError - len(cut)
		for !utf8.RuneStart(msg[end]) {
			end--
		}
		msg = msg[:end] + cut
	}
	return msg
}

// forModel is what was found, as the model reads it.
//
// It starts with day, the day. What was found is full of "Crawled: today" and
// "Published: last month", and the history keeps it for as long as the
// session lasts. Asked for the latest version of a program, with the right
// one first in what was found, gpt-6-luna gave the one before; with this
// line, the right one (once each). That was with no other word of the day.
// Told it with the environment, as kcodex exec tells it (Lesson 80), and
// asked six days later when a version "out today" came out, it was right
// without the line too, three times of three. The line stays, 23 tokens of a
// page of thousands: a program may tell the model no day, and a user turn
// that off. Codex has the environment alone.
//
// What the server could not do it says in the same words, with a 200 OK:
// "Internal Error ()", where a page would be. If there is nothing else,
// the call failed, and says so.
//
// It is not cut here: the server was told how much the model keeps, but
// counts four characters as a token, and a page in Chinese that it sends whole
// has three times the bytes. What is too much of it goes where any tool's does,
// as it goes into the history (throughGate); up to Lesson 90 it was cut here,
// and would now be cut there again. A script that asks for the page has all of
// it.
func forModel(day, found string) (string, error) {
	if strings.TrimSpace(found) == "" {
		return "Nothing was found.", nil
	}
	done := slices.ContainsFunc(strings.Split(found, "\n"+strings.Repeat("-", 80)+"\n"), func(part string) bool {
		return !strings.HasPrefix(part, "Internal Error ()\n")
	})
	if strings.Contains(found, "due to invalid ref_id argument") {
		// A session forked off is a new one to the server.
		found += "\n(A reference such as turn0search0 is known only in the session that found it. Open the page by its address instead.)\n"
	}
	if !done {
		return "", searchError(errors.New(strings.TrimSpace(found)))
	}
	return "Fetched on " + day + `; "today" and "ago" below count from that day.` + "\n\n" + found, nil
}

// tokensOf is how much of a tool's output policy keeps, in tokens.
func tokensOf(policy models.TruncationPolicy) int64 {
	switch {
	case policy.Limit <= 0:
		return unifiedexec.DefaultMaxOutputTokens
	case policy.Mode == models.Bytes:
		return max(policy.Limit/4, 1)
	}
	return policy.Limit
}

// searchTail is what the server gets to know of the conversation, to
// search by: what the user said last and the time before, and what the
// model said in between. Not what tools returned, not the instructions,
// not the pictures, nor what kcodex wrote in the user's place. Codex's
// recent_input (ext/web-search/src/history.rs).
//
// It goes to the server that has the whole conversation already.
func searchTail(input []codexapi.Item) []codexapi.Item {
	var tail []codexapi.Item // newest first
	users := 0
	for _, it := range slices.Backward(input) {
		if it.Type != "message" || it.Role == "user" && !userinput.ByUser(it) {
			continue
		}
		words, _ := userinput.SaidIn(it)
		text := strings.TrimSpace(strings.Join(words, "\n"))
		switch {
		case text == "":
		case it.Role == "user":
			users++
			tail = append(tail, codexapi.UserMessage(toTokens(text, tailTokens)))
		case it.Role == "assistant" && users > 0:
			tail = append(tail, codexapi.Item{Type: "message", Role: "assistant",
				Content: []codexapi.ContentPart{{Type: "output_text", Text: text}}})
		}
		if users == 2 {
			break
		}
	}
	if users < 2 {
		// The session's first message: what comes before it is nobody's
		// question.
		for len(tail) > 0 && tail[len(tail)-1].Role != "user" {
			tail = tail[:len(tail)-1]
		}
	}
	slices.Reverse(tail)
	left := tailTokens
	return slices.DeleteFunc(tail, func(it codexapi.Item) bool {
		if it.Role != "assistant" {
			return false
		}
		if left == 0 {
			return true
		}
		text := toTokens(it.Content[0].Text, left)
		it.Content[0].Text = text // tail's own
		left = max(left-(len(text)+3)/4, 0)
		return false
	})
}

// toTokens is text cut in its middle to about n tokens.
func toTokens(text string, n int) string {
	return excerpt.Middle(text, excerpt.InTokens(int64(n)))
}
