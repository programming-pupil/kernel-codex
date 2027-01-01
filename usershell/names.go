package usershell

import (
	"context"
	"regexp"
	"strings"

	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Lesson 111: what a word of a command means is not only for the command to say. ls
// is what an alias or a function of that name does, if the user's startup files made
// one; and what they export decides which file is called ls.

// Names are what a shell looks a word up in before it looks for a program, and the
// variables the startup files changed.
type Names struct {
	// Aliases are what stands for a command's name. Of one that is written in a way
	// kcodex does not read, it is "", which is no command.
	Aliases map[string]string
	// Anywhere are the words that stand for others wherever they are (zsh: alias -g).
	Anywhere  []string
	Functions map[string]bool
	// Exports are the variables they changed; "" is one they unset, or as good as.
	Exports map[string]string
}

var (
	aliasLine    = regexp.MustCompile(`^alias (-g )?(?:-- )?'?([^='\s]+)'?=`)
	functionLine = regexp.MustCompile(`(?m)^'?([^\s'()]+)'? \(\)`)
)

// names reads what a shell said it has. A line inside an alias or a function that looks
// like the beginning of another is taken for one: then there is a name too many, and
// the user is asked once more than they need be.
func (st state) names(given []string, policy shellenv.Policy) *Names {
	n := &Names{Aliases: map[string]string{}, Functions: map[string]bool{}, Exports: map[string]string{}}
	changed, unset := st.changes(given, policy)
	for _, v := range changed {
		n.Exports[v.Name] = v.Value
	}
	for _, name := range unset {
		n.Exports[name] = ""
	}
	for line := range strings.Lines(st.aliases) {
		m := aliasLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if m[1] != "" {
			n.Anywhere = append(n.Anywhere, m[2])
			continue
		}
		put := ""
		if l := shellsplit.Split("is " + line[len(m[0]):]); l.Rest == nil && len(l.Commands) == 1 && len(l.Commands[0].Args) == 2 {
			put = l.Commands[0].Args[1]
		}
		n.Aliases[m[2]] = put
	}
	for _, m := range functionLine.FindAllStringSubmatch(st.functions, -1) {
		n.Functions[m[1]] = true
	}
	return n
}

// Names is what is known of the user's shell in dir: from the snapshot for it, or from
// that of another directory, for what the startup files set up is the same in most. If
// the first is being taken, Names waits for it: a session's first command comes seconds
// after its start. nil: there is none, or ctx ended.
func (s *Snapshots) Names(ctx context.Context, dir string) *Names {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	asked := len(s.byDir) > 0
	s.mu.Unlock()
	if !asked {
		return nil
	}
	select {
	case <-s.first:
	case <-ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch n := s.byDir[clean(dir)]; {
	case n != nil:
		return n.names
	case s.last != nil:
		return s.last.names
	}
	return nil
}

// ReadsFiles says whether s, started as Args says, reads startup files of the user's:
// they may do anything with a command before it runs. zsh reads ~/.zshenv however it is
// started.
func (s Shell) ReadsFiles(login bool) bool { return login || s.Kind == Zsh }
