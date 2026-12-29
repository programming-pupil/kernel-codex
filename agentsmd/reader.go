package agentsmd

import (
	"slices"
	"sync"
)

// Reader reads the rules for one session, again and again as it goes on:
// before each request the user's own, which is one file; the project's when
// the session starts, and once it works in another directory, or the user says
// something else of whether to trust the project.
//
// So an AGENTS.md of the project changed while the session runs, by the user,
// a git pull or the model itself, is told by the next session, or by this one
// resumed. That is Codex's (core/src/agents_md_manager.rs), which gives no
// reason. One may be that each change is told by saying all of it again; and
// a git checkout in the middle of a turn changes the files twice.
type Reader struct {
	c Config

	mu   sync.Mutex
	user *file
	// project are the files as they were read for dir.
	project   []file
	dir       string
	untrusted bool
	read      bool
	said      []string // the warnings, each once
	last      Rules
}

// NewReader is a Reader that has read nothing yet.
func NewReader(c Config) *Reader { return &Reader{c: c} }

// Read are the rules in force in dir. warnings are what the user should know
// and was not told yet: a file cut off, or one that cannot be read. While the
// user's own cannot be, those read before stay in force.
func (r *Reader) Read(dir string) (rules Rules, warnings []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	user, err := r.c.readUser()
	if err == nil {
		r.user = user
	} else {
		warnings = append(warnings, unread(err))
	}
	untrusted := r.c.Untrusted != nil && r.c.Untrusted(dir)
	if !r.read || dir != r.dir || untrusted != r.untrusted {
		r.read, r.dir, r.untrusted, r.project = true, dir, untrusted, nil
		if !r.c.NoProject && !untrusted {
			var more []string
			r.project, more = r.c.readProject(dir)
			warnings = append(warnings, more...)
		}
	}
	r.last = join(dir, r.user, r.c.session(), r.project)
	warnings = slices.DeleteFunc(warnings, func(w string) bool { return slices.Contains(r.said, w) })
	r.said = append(r.said, warnings...)
	return r.last, warnings
}

// Last are the rules Read found last.
func (r *Reader) Last() Rules {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}
