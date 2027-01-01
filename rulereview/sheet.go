package rulereview

import (
	"time"

	"github.com/programming-pupil/kernel-codex/execpolicy"
)

// Sheet is what there is to say of the rules, for the user to go through.
type Sheet struct {
	Take []*Take
	Add  []*Add
	Not  []*Not

	Rules    int // that let commands run here
	Sessions int // of this project, that are left
	Silent   int // of these, those that say nothing of who let what run
	First    time.Time
}

// Sheet goes through the rules.
func (v *Review) Sheet() *Sheet {
	v.prepare()
	s := &Sheet{Take: v.takes(), Sessions: len(v.sessions)}
	s.Add, s.Not = v.adds()
	for _, r := range v.Rules {
		if r.Decision == execpolicy.Allow {
			s.Rules++
		}
	}
	for _, one := range v.sessions {
		s.First = earlier(s.First, one.From)
		if one.Silent {
			s.Silent++
		}
	}
	return s
}
