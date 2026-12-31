package compact

import "github.com/programming-pupil/kernel-codex/promptcache"

// Lesson 105: the turn is over, and nobody says anything. In half an hour the server may have
// dropped the conversation from its cache, and the next word, whenever it comes, has it read all
// of it as new, at ten or twenty times the price. A summary written before that is written at the
// low price; whoever comes back goes on from it, and it is little to read. But it is paid for
// whether anybody comes back or not. So it is a bet, and this is what there is to know of it.

// Bet is what a summary costs that is written while nobody is there, and what it saves if somebody
// comes back once the server has dropped the conversation. All in tokens.
type Bet struct {
	// Kept is how much of the request for it the server has in its cache, and New how much it
	// has not.
	Kept, New int64
	// Without is what the first request has then, if no summary was written, and all of it is read
	// as new. That is not the conversation as it is: what tools returned long ago is made
	// shorter then, which costs nothing (Lesson 101), and is often enough. With is what it has
	// after a summary.
	Without, With int64
	// Rates are the model's.
	Rates promptcache.Rates
}

const (
	// Words is about how many tokens a summary takes to write, if none was written yet: gpt-6-luna's
	// of Lessons 102 to 105 took 750 to 2,700, with what it thought.
	Words = 1_500
	// perWord is what a token of the reply costs, in tokens of new input: five, for each of the
	// GPT-6 models (the pricing page, 2026-12-31).
	perWord = 5
	// Odds is how many times over it has to save what it costs for one to be written. With 3, it
	// pays if somebody comes back one time in three.
	//
	// Nobody knows how likely that is, and it is another for each user. In 900 made-up sessions
	// of three kinds of users, who are mostly there, often away, or ask and are gone, 1 saves 5, 35
	// and 1 in 100 of what they cost, and 3 saves 4, 29 and 1. But with 3 less than half as many
	// are written for nothing, and little more than half as many conversations lose their words.
	Odds = 3
)

// Costs is what the summary costs, in tokens of new input.
func (b Bet) Costs() float64 {
	return b.Rates.Read*float64(b.Kept) + b.Rates.Write*float64(b.New) + perWord*Words
}

// Saves is what it saves if somebody comes back too late for the cache, in the same. It is that of
// the first request alone: each one after that is shorter, too, but nobody knows how many there are.
func (b Bet) Saves() float64 { return b.Rates.Write * float64(max(b.Without-b.With, 0)) }

// Worth says whether one is to be written.
func (b Bet) Worth() bool { return b.Saves() >= Odds*b.Costs() }

// Chance is how likely it has to be that somebody comes back for it to pay: 0.33, one time in
// three. More than 1: it never does.
func (b Bet) Chance() float64 {
	if s := b.Saves(); s > 0 {
		return b.Costs() / s
	}
	return 2
}
