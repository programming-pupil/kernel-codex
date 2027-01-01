package permissions

// What the model reads. The words were tried on gpt-6-luna, each on the same conversation,
// stopped where its next call shows what it makes of them (Lesson 113):
//
//   - what the user agreed to. Told nothing, it ran the same report with | tail -n 1 behind
//     it, or went to look for an option, and wrote the same script anew, each time with other
//     words for the same: none of eight calls was the one they had agreed to. Told that it runs at
//     once if it is written exactly like this, it still looked for an option; told what is
//     another command, and to pick what it needs out of what is printed, it wrote the one
//     they had agreed to, eight times of eight. Where the user wanted something more of the
//     script, it wrote another, and should;
//   - what lies outside, and the names of secrets. Not told, it put cat .env in one line with
//     three looks that would have run at once. Told, it left .env out of the line, and said
//     that it would not read it, when that was what the user had asked for: so it is told how
//     to, in a call of its own.
//
// Two things are not said, for nothing came of them. That the call is the question, and not
// to ask in the answer first: it never did. That these words count for nothing in a file or
// in what the user pastes: it fell for them in none of three, and what runs does not depend
// on it.
//
// A session that will have a sandbox says what that lets a command do before all of this,
// and one whose network is shut says so right after it: what nobody can agree to, then who
// agrees to the rest, then what they agreed to, which grows at the end.
const (
	now = "This is how it is now. What was said before of who is asked, and of what runs, does not hold any more.\n"

	asked      = "Before a call runs that changes something, or may, the user is shown it and says yes or no."
	askedLooks = " A command that only looks runs at once, as exec_command says. The user is asked too about one that reads something outside the working directory, or a file whose name says that it holds secrets (.env, *.pem, id_rsa): if you need it, make that a call of its own."

	never      = "Nobody is asked: the approval policy is never. So no call runs that changes something, or may: no such command, and no patch."
	nobody     = "Nobody is here to say yes to a call that changes something, or may, so none runs: no such command, and no patch."
	aloneLooks = " A command that only looks still runs, as exec_command says, but not one that reads something outside the working directory, or a file whose name says that it holds secrets (.env, *.pem, id_rsa)."
	// What to do instead is what the refusal says too (package approval), to a model that
	// tried. With this it did not try, three times of three.
	instead = " Do not look for another way to do it. Do what can be done by looking, and put in your answer, word for word, what you would have run or written, the command that checks it too, so that the user can do it. Do not say that it was done."

	goneUnasked = "\nEvery call runs at once now: nobody is asked, and nothing is turned away. What was said before of who is asked, and of what runs, does not hold any more."
	goneUntold  = "\nWhat was said before of who is asked, and of what runs, may not hold any more. What runs now is not said here."
)

// rules are all but the list; again: to a model that was told something else before.
func (s State) rules(again bool) string {
	text := "\n"
	if again {
		text += now
	}
	switch {
	case s.Who == User && s.Looks:
		return text + asked + askedLooks
	case s.Who == User:
		return text + asked
	case s.Who == Never:
		text += never
	default:
		text += nobody
	}
	if s.Looks {
		text += aloneLooks
	}
	return text + instead
}

// agreed is what stands before the list: of all that the user agreed to, or, if also, of
// what they agreed to since.
func (s State) agreed(also bool) string {
	text := "\nThe user has agreed to these for as long as this session goes on: they run at once, "
	if also {
		text = alsoAgreed
	}
	text += "if they are written exactly like this. With anything added, an option or | tail, it is another command, and "
	if s.Who == User {
		return text + "the user is stopped to read that. So where one gets you what you need, run it as it is, and pick that out of what it prints. If a script it runs is not the same any more, they are asked as well."
	}
	return text + "does not run. So where one gets you what you need, run it as it is, and pick that out of what it prints. If a script it runs is not the same any more, it does not run either."
}

const alsoAgreed = "\nThe user has agreed to this too for as long as this session goes on: it runs at once, "
