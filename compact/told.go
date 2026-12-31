package compact

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 105. A summary that is written while a turn runs is for the model that goes on with the
// work. One that is written while nobody is there is for a user who comes back, and they go on
// from what they were told: "the second one you named". A model that sums up leaves that out.
// Of three tables with nine wrong numbers in all, each of which gpt-6-luna had found and named,
// four summaries had none, none, none and three; asked in so many words for every item, three
// had none, none and three. So it is not asked: this is put below what it wrote.

// ToldTokens is how much of it there is, at most: about.
const ToldTokens = 2_000

const toldHead = "\n\n## What the user was told, word for word\n"

// Told is what the user was told in items, word for word: the answer each of their turns ended
// with, and how what they had said starts, the latest of them, oldest first. "": nothing. What an
// earlier summary had of it is in there, too: who is away often has it made short again and again.
func Told(items []codexapi.Item) string {
	var all []string
	asked, answer := "", ""
	end := func() {
		if answer != "" {
			all = append(all, "### "+asked+"\n"+answer+"\n")
		}
		asked, answer = "", ""
	}
	for _, it := range items {
		k, _ := fragment.KindOf(it)
		switch {
		case k == fragment.ConversationSummary:
			end()
			all = earlier(it)
		case userinput.ByUser(it):
			end()
			words, _ := userinput.SaidIn(it)
			asked = start(strings.TrimSpace(strings.Join(words, " ")))
		case it.IsFinalAnswer():
			answer = strings.TrimSpace((&codexapi.Response{Output: []codexapi.Item{it}}).FinalAnswer())
		}
	}
	end()
	room, from := int64(ToldTokens), len(all)
	for i, s := range slices.Backward(all) {
		n := tokencount.Text(s)
		if n > room {
			if room >= leastCut {
				all[i], from = strings.TrimSpace(excerpt.Middle(s, excerpt.InTokens(room)))+"\n", i
			}
			break
		}
		room, from = room-n, i
	}
	if from == len(all) {
		return ""
	}
	return toldHead + strings.TrimSpace(strings.Join(all[from:], ""))
}

// earlier is what Told had put below summary, one by one.
func earlier(summary codexapi.Item) (all []string) {
	body, _ := fragment.Body(fragment.ConversationSummary, excerpt.Text(summary.Content))
	_, told, _ := strings.Cut(body, toldHead)
	for i, s := range strings.Split("\n"+strings.TrimSpace(told), "\n### ") {
		if i > 0 {
			all = append(all, "### "+s+"\n")
		}
	}
	return all
}
