package rulereview

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
)

// When something is worth a rule: the user said yes to it so often, in so many sessions, and not
// only long ago. In one session a yes for all of it does as well.
const (
	oftenTimes    = 3
	oftenSessions = 2
	latelyDays    = quietDays // else it would be Quiet soon
)

// Yes is what the user said yes to, time and again.
type Yes struct {
	Times, Sessions int
	Days            int // on so many
	Last            time.Time

	sessions map[string]bool
	days     map[string]bool
	at       []time.Time
}

func (y *Yes) add(l Line) {
	if y.sessions == nil {
		y.sessions, y.days = map[string]bool{}, map[string]bool{}
	}
	y.sessions[l.Session], y.days[l.At.Local().Format(time.DateOnly)] = true, true
	y.at = append(y.at, l.At)
	y.Times, y.Sessions, y.Days, y.Last = y.Times+1, len(y.sessions), len(y.days), later(y.Last, l.At)
}

func (y *Yes) often(now time.Time) bool {
	return y.Times >= oftenTimes && y.Sessions >= oftenSessions && now.Sub(y.Last) <= latelyDays*24*time.Hour
}

// Add is a rule worth having: what the user would have kept if they had said yes from now on, and not
// for once.
type Add struct {
	remember.Offer
	Yes
	// Fewer is how many more questions there would have been in those sessions without it, with all the
	// others of the sheet there; and Alone how many fewer with it and none of the others. git add && git commit wants
	// both: of git add alone nothing comes.
	Fewer, Alone int
	// Besides are commands that it lets run, too, and that came up when nobody was there to ask, or nobody
	// answered: the user never said yes to them, nor no.
	Besides []Line
}

// Not is what the user said yes to as often, and there is no rule for it all the same.
type Not struct {
	What string // the words, or, of what has none, what it is
	Yes
	Why string
	No  *Line // what the rule would let run, and the user said no to; nil: that is not why
	// Since is how often they said yes to some of What after that no. They may have changed their mind, or the one
	// command is not like the others: who of the two it is only they know, so it is said, and decides nothing.
	Since int
}

// adds are the rules worth having, and what would be worth one, and cannot have it.
//
// A rule that lets run what the user once said no to is not among the first, whatever else speaks for it. What
// is not said no to is not said yes to either: that is Besides. All of adds are looked at together, and the more
// rules there are the more runs, so that holds for some of them as well: for whichever the user takes.
func (v *Review) adds() (adds []*Add, nots []*Not) {
	d := v.door(v.Rules)
	offers, others := map[string]*Add{}, map[string]*Not{}
	says := map[*kind]approval.Request{}
	for _, l := range v.here {
		if !l.Yes() {
			continue
		}
		now, ok := says[l.kind]
		if !ok {
			now = d.again(l.kind)
			says[l.kind] = now
		}
		what, why := "", now.NoKeep
		switch {
		case l.other && now.Need != approval.Forbidden: // it would be asked about with a rule, too
			what, why = unkept(l.Request.NoKeep)
		case now.Need == approval.Free:
			continue // there is a rule by now
		case now.Need == approval.Forbidden:
			what, why = now.Rules[0].Rule, "a rule forbids it by now: "+now.Rules[0].At
		case len(now.Rules) > 0:
			what, why = now.Rules[0].Rule, "a rule has you asked about it each time: "+now.Rules[0].At
		case len(now.Own) > 0:
			what, why = "what changes the files kcodex itself goes by", "each change is asked about"
		case len(l.Request.Origins) > 0:
			what, why = "what has words in it that you never said", "once you say them yourself, they are yours"
		case len(now.Keep) > 0:
			for _, o := range now.Keep {
				words := execpolicy.Words(o.Words)
				if offers[words] == nil {
					offers[words] = &Add{Offer: o}
				}
				offers[words].add(l.Line)
			}
			continue
		default:
			what, why = unkept(why)
		}
		pile := what + "\n" + why
		if others[pile] == nil {
			others[pile] = &Not{What: what, Why: why}
		}
		others[pile].add(l.Line)
	}

	var all []*Add
	for _, a := range offers {
		if a.often(v.Now) {
			all = append(all, a)
		}
	}
	slices.SortFunc(all, func(a, b *Add) int {
		return cmp.Or(b.Times-a.Times, strings.Compare(execpolicy.Words(a.Words), execpolicy.Words(b.Words)))
	})
	rules, was := v.Rules, d
	for _, a := range all {
		not := &Not{What: execpolicy.Words(a.Words), Yes: a.Yes}
		one := &Rule{Rule: remember.Rule(a.Words), Scope: Saved}
		with := append(slices.Clip(rules), one)
		is := v.door(with)
		file, _ := v.gone(one)
		switch back := v.tookBack(a.Words); {
		case file != "":
			not.Why = "there is no " + file + " now"
		case !back.IsZero():
			not.Why = "you said yes from now on to it on " + back.Local().Format(time.DateOnly) + ", and took that back since"
		default:
			if not.No = v.weigh(a, was, is); not.No != nil {
				not.Why = "it would let run what you said no to"
				for _, at := range a.at {
					if at.After(not.No.At) {
						not.Since++
					}
				}
			}
		}
		if not.Why != "" {
			nots = append(nots, not)
			continue
		}
		rules, was = with, is
		adds = append(adds, a)
	}
	v.count(adds, rules)
	for _, n := range others {
		if n.often(v.Now) {
			nots = append(nots, n)
		}
	}
	slices.SortFunc(nots, func(a, b *Not) int {
		return cmp.Or(b.Times-a.Times, strings.Compare(a.What, b.What), strings.Compare(a.Why, b.Why))
	})
	return adds, nots
}

// count fills in Fewer and Alone. all are the rules with those of adds, which come last, in their order.
func (v *Review) count(adds []*Add, all []*Rule) {
	none, every := v.door(v.Rules), v.door(all)
	var open []here // what is asked about now, and would not be
	for _, l := range v.here {
		if (l.Asked() || l.Ruled()) && !none.runs(l.kind) && every.runs(l.kind) {
			open = append(open, l)
		}
	}
	for i, a := range adds {
		at := len(v.Rules) + i
		but, only := v.door(slices.Delete(slices.Clone(all), at, at+1)), v.door(append(slices.Clip(v.Rules), all[at]))
		for _, l := range open {
			if !l.keeps[execpolicy.Words(a.Words)] {
				continue
			}
			if !but.runs(l.kind) {
				a.Fewer++
			}
			if only.runs(l.kind) {
				a.Alone++
			}
		}
	}
}

// weigh looks at what changes if the door is one day then, with the rule of a, and not now: what nobody
// said anything to goes to a. no is the last command of those that the user said no to, and that would run.
func (v *Review) weigh(a *Add, now, then *door) (no *Line) {
	for _, l := range v.here {
		if !l.keeps[execpolicy.Words(a.Words)] {
			continue
		}
		if l.No() {
			if !now.lets(l.kind) && then.lets(l.kind) { // in whatever shell: of a no nothing is explained away
				no = &l.Line
			}
			continue
		}
		if now.runs(l.kind) || !then.runs(l.kind) {
			continue
		}
		said := l.Yes() || l.Ruled() || l.By == approval.BySession
		if !said && !slices.ContainsFunc(a.Besides, func(b Line) bool { return b.Request.Text == l.Request.Text }) {
			a.Besides = append(a.Besides, l.Line)
		}
	}
	return no
}

// tookBack is when the user said yes from now on to words, if that is not kept any more; zero: they did
// not. The rule was there, and they took it out: nobody has to tell them that they could have it.
func (v *Review) tookBack(words []string) (at time.Time) {
	for _, l := range v.here {
		if l.Decision == approval.ApprovedFromNowOn && slices.ContainsFunc(l.Request.Keep, func(o remember.Offer) bool { return slices.Equal(o.Words, words) }) {
			at = later(at, l.At)
		}
	}
	return at
}

// unkept is what a yes to some command is counted under if there is none from now on to be had, and why not. Some
// reasons have what the command is in them, and some how it looks: of the last there would be as
// many as there are commands.
func unkept(why string) (what, because string) {
	if what, ok := remember.Unlisted(why); ok {
		return what, "nobody put it on the list of what one can say yes to for good"
	}
	_, same, some := strings.Cut(why, " would be asked about all the same: ")
	because, _, _ = strings.Cut(why, ":")
	switch {
	case some:
		return "lines with a command in them that is asked about all the same", same
	case strings.Contains(why, "outside of where you work"):
		return "what is about files outside of the project", "a yes from now on is for the project"
	case strings.Contains(why, "git goes by"):
		return "what is about the files in .git", "git runs what is in them"
	case because == "not all of it is understood":
		return "lines of which not all is understood", "so nobody can say where they end"
	case because == "there may be a key in it":
		return "commands with what looks like a key in them", "a rule would be one more file that has it"
	case strings.HasSuffix(why, "rules at once"):
		return "lines with many commands in them", "it would be too many rules at once for one yes"
	case strings.HasSuffix(why, "not for your shell"):
		return "commands for another shell", because
	}
	return "other commands", cmp.Or(because, "there is no yes from now on to be had")
}
