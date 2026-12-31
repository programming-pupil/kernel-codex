package fragment

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 106: the model is told that little more goes into the conversation.

// What it is told, {n_remaining} being about how many tokens that is. What happens then is in it,
// for of the two one is no reason to stop, and the other is.
//
// They are statements. "Do not stop tasks early", which Anthropic's guide has for such a case, is
// for models that do. gpt-6-luna went on whatever it was told, and with "write down first what
// you have found", it did not (2026-12-31): so no order is in them that nothing comes of.
const (
	LowSummedUp = "About {n_remaining} tokens are left in this context window. When it is full, the conversation so far is summed up for you, and you go on with the task from there: there is no need to hurry, or to stop early."
	LowEnds     = "About {n_remaining} tokens are left in this context window, and nothing makes room by itself: when it is full, the turn ends where it is. Finish what you are at while there is room, and say what is left to do."
	roomAgain   = "There is room in this context window again: about {n_remaining} tokens are left. What was said of it before does not hold any more."
)

// maxReminder is how many bytes an entry's words for it may have: Codex's number
// (TOKEN_BUDGET_REMINDER_MESSAGE_TEMPLATE_MAX_BYTES).
const maxReminder = 2_000

// aTool is how words name a tool, to have the model call it: `notes`, `functions.new_context`.
var aTool = regexp.MustCompile("`(?:functions\\.)?([a-z][a-z0-9_]*)`")

// LowWords are what the model m is told with little left, before the conversation is summed up
// for it: its entry's words, if it has any that can be used, else LowSummedUp; the error says why
// the entry's are not used.
//
// has says whether the model has the tool name. Words that send it to one it does not have are
// not used. Codex's do that to whoever has the reminder and not the tool notes: the model then
// wrote its notes to some file, and nobody after it knew of that (openai/codex#63198).
func LowWords(m models.Info, has func(name string) bool) (models.Words, error) {
	key, entry := Of(ContextReminder).Key, m.ModelMessages.TokenBudget.ReminderMessageTemplate
	w, err := models.Rule{Max: maxReminder}.Choose(key, entry, LowSummedUp)
	if err != nil || !w.Catalog {
		return w, err
	}
	for _, name := range aTool.FindAllStringSubmatch(w.Text, -1) {
		if !has(name[1]) {
			return models.Words{Text: LowSummedUp}, fmt.Errorf("%s names %s, a tool the model does not have", key, name[1])
		}
	}
	if body, ok := Body(ContextReminder, strings.TrimSpace(w.Text)); ok { // Codex's have the marks in them
		w.Text = strings.TrimSpace(body)
	}
	return w, nil
}

// Low is the message that says words, with left tokens left.
func Low(words string, left int64) codexapi.Item { return New(ContextReminder, about(words, left)) }

// RoomAgain is the message that there is room again: left tokens.
func RoomAgain(left int64) codexapi.Item { return New(ContextRoom, about(roomAgain, left)) }

// about is words with left in them, down to hundreds: some of it is guessed at, and a number to
// the token says that it is not.
func about(words string, left int64) string {
	n := strconv.FormatInt(left/100*100, 10)
	for i := len(n) - 3; i > 0; i -= 3 {
		n = n[:i] + "," + n[i:]
	}
	return "\n" + strings.ReplaceAll(words, "{n_remaining}", n) + "\n"
}
