package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/door"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Lesson 119: which permissions hold while kcodex exec runs, by the config, the requirements, the session
// that is gone on with, and the command line; and the same for the commands that say what it would do.

// permissionsFlag is -permission-profile NAME: one more -c, among the others in the order given.
type permissionsFlag struct{ to *config.Overrides }

func (f permissionsFlag) String() string { return "" }

func (f permissionsFlag) Set(name string) error {
	if name == "" {
		return errors.New("it is the name of a profile: kcodex debug access -list shows them")
	}
	*f.to = append(*f.to, config.Override{Path: []string{"default_permissions"}, Value: name})
	return nil
}

// permissions are the profiles there are for whoever runs kcodex, here.
type permissions struct {
	all  *config.Profiles
	cfg  config.Values
	yolo bool

	mu   sync.Mutex
	made map[string]*door.Permissions // for of: the same each time
}

func permissionsIn(stack *config.Stack, cfg config.Values, yolo bool) (*permissions, error) {
	all, err := stack.Profiles()
	if err != nil {
		return nil, err
	}
	return &permissions{all: all, cfg: cfg, yolo: yolo, made: map[string]*door.Permissions{}}, nil
}

// pick are those that hold; ran is the session that is gone on with, if there is one. What the user is to know
// goes to w.
//
// A session that went by :danger-full-access does not go on by it because it did: that is said for what is to be
// done now, and kcodex exec resume -last may be typed a week later. Codex takes none of them over.
func (p *permissions) pick(ran *rollout.Saved, w io.Writer) (*door.Permissions, error) {
	was := ""
	if ran != nil {
		was = kc.SavedPermissions(ran)
	}
	if p.yolo {
		if err := p.all.Yolo(); err != nil {
			return nil, err
		}
		was = ""
	}
	free := was == access.FullAccess
	if free {
		was = ""
	}
	got, notes, err := p.all.Pick(was)
	if p.yolo {
		got, notes, err = p.all.Get(access.FullAccess)
	}
	if err != nil {
		return nil, err
	}
	if free && got.Profile.Holds() {
		notes = append(notes, fmt.Sprintf("the session went by %s, and goes on by %s: who wants that again says so again (-permission-profile %s)", access.FullAccess, got.Called(), access.FullAccess))
	}
	for _, n := range notes {
		fmt.Fprintln(w, "kcodex: warning:", n)
	}
	return p.here(got), nil
}

// of is the profile name, for a session that is to go by it from its next turn on (kc.Config.PermissionsFor).
func (p *permissions) of(name string) (*door.Permissions, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if made := p.made[name]; made != nil {
		return made, nil
	}
	if p.yolo && name != access.FullAccess {
		return nil, fmt.Errorf("permissions %s: with -yolo nobody is asked about a command, and nothing keeps one to them", name)
	}
	if err := p.all.Allowed(name); err != nil {
		return nil, err
	}
	got, notes, err := p.all.Get(name)
	if err != nil {
		return nil, err
	}
	got.Warnings = notes
	p.made[name] = p.here(got)
	return p.made[name], nil
}

// here is got for whoever runs kcodex, here.
func (p *permissions) here(got *door.Permissions) *door.Permissions {
	home, _ := os.UserHomeDir() // without one, a line about ~ is an error
	got.RootMarkers, got.Home, got.Tmp = p.cfg.ProjectRootMarkers, home, os.Getenv("TMPDIR")
	return got
}

// holdBack gives ac the permissions that hold, and those it may come to go by.
func holdBack(ac *kc.Config, stack *config.Stack, cfg config.Values, ran *rollout.Saved, yolo bool, w io.Writer) error {
	p, err := permissionsIn(stack, cfg, yolo)
	if err != nil {
		return err
	}
	if ac.Permissions, err = p.pick(ran, w); err != nil {
		return err
	}
	ac.PermissionsFor = p.of
	return nil
}

// permissionsHeader is what the header says of them: nothing of those that hold where nobody has said anything. With
// -yolo nobody is asked, as if they had agreed to everything: then who shuts nothing takes nothing away.
func permissionsHeader(p *door.Permissions, dir string, yolo bool) string {
	if p == nil || p.Called() == access.Writes && p.Limits == nil && p.Name == "" {
		return ""
	}
	text := inLine(p.Profile.Name)
	if p.Name != "" {
		text += ", in the place of " + inLine(p.Name)
	}
	var less []string
	for _, l := range p.Limits {
		if l.By != "" && (!yolo || l.Shuts()) {
			less = append(less, shortFile(l.By, dir))
		}
	}
	if less != nil {
		text += ", less what " + strings.Join(less, " and ") + " does not let"
	}
	return text
}

// stands says where the line l of somebody's permissions is, for whoever wants it changed. Of one that is
// kcodex's own, or that came from a file by itself, there is nothing to say.
func stands(l access.Line, dir string) string {
	if l.From == "" || strings.HasPrefix(l.From, ":") {
		return ""
	}
	return " (" + shortFile(l.From, dir) + ")"
}

var fileLine = regexp.MustCompile(`^(.*?)(:\d+)?$`)

// shortFile is at, a file with maybe a line of it behind, as it is called from dir, or from ~.
func shortFile(at, dir string) string {
	m := fileLine.FindStringSubmatch(at)
	if m == nil || !filepath.IsAbs(m[1]) {
		return inLine(at)
	}
	return shortPath(whereis.Real(m[1]), whereis.Real(cmp.Or(dir, "."))) + m[2]
}
