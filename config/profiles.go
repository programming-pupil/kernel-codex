package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// Lesson 119: which profile holds.
//
// The layers of a config are one on top of the other, and what the higher one says is so. That is right for
// what one and the same person says in several places: what they said last is what they mean. So what the user
// says, in their config.toml, in a -p file, on the command line, and an admin's defaults below that, is one table. Of
// two lines about one place the one that was said last is in it. What a project says is not among them.

// Profiles are the permission profiles of a config. They do not change while kcodex runs.
type Profiles struct {
	s       *Stack
	from    layers // the user's, with an admin's defaults
	asked   choice // what the user's config says, or the command line
	managed choice // what the admin's managed_config.toml says, which is on top of that
}

// choice is a default_permissions.
type choice struct {
	name string
	l    *Layer
	flag bool // it is on the command line
}

func (c choice) at() string { return c.l.at([]string{defaultPermissionsKey}) }

// Profiles reads what the config and the requirements say of profiles. What is wrong with a profile is only
// said of one that is to hold.
func (s *Stack) Profiles() (*Profiles, error) {
	p := &Profiles{s: s}
	for i := range s.Layers {
		l := &s.Layers[i]
		if l.Disabled != "" {
			continue
		}
		name, _ := l.says()[defaultPermissionsKey].(string)
		if _, ok := l.says()[defaultPermissionsKey]; ok && name == "" {
			return nil, fmt.Errorf("config: %s: %s is the name of a profile", l.at([]string{defaultPermissionsKey}), defaultPermissionsKey)
		}
		for name := range lookupTable(l.says(), []string{permissionsKey}) {
			if path := []string{permissionsKey, name}; strings.HasPrefix(name, ":") || name == "" {
				return nil, fmt.Errorf("config: %s: %s: a name that begins with a colon is kcodex's own: call it something else, and extends = %s", l.at(path), KeyPath(path), quote(name))
			}
		}
		if l.Kind == Project {
			continue
		}
		p.from.own = append(p.from.own, l)
		switch {
		case name == "":
		case l.Kind == Managed:
			p.managed = choice{name, l, false}
		default:
			p.asked = choice{name, l, l.Kind == Flags}
		}
	}
	return p, nil
}

// Pick is the profile that holds, for who has chosen none since kcodex started. saved is what a session went by
// that is gone on with, or ""; what is on the command line goes before it, what the config says after.
// The first of both that there is holds, or if there is none :workspace.
//
// Somebody who describes a profile, and does not say that it holds, is told so, and kcodex does not go on: they
// believe that it does.
func (p *Profiles) Pick(saved string) (_ *door.Permissions, notes []string, err error) {
	asked, at := p.asked.name, ""
	if p.asked.l != nil {
		at = p.asked.at()
	}
	if saved != "" && !p.asked.flag {
		asked, at = saved, "the session"
	}
	if asked == "" && p.managed.name == "" {
		for _, l := range p.from.own {
			if l.Kind != User && l.Kind != Profile && l.Kind != Flags {
				continue // an admin may leave some there for users to choose from
			}
			for _, name := range sortedKeys(lookupTable(l.says(), []string{permissionsKey})) {
				return nil, nil, fmt.Errorf("config: %s describes the permission profile %s, and nothing says that it holds. Write %s above the first [table] of the file, or %s = %s for what holds without it",
					l.at([]string{permissionsKey, name}), name, p.from.toHold(name), defaultPermissionsKey, quote(access.Writes))
			}
		}
	}
	given := asked
	switch {
	case p.managed.name != "":
		given = p.managed.name
	case asked == "":
		given = access.Writes
	}
	if p.managed.name != "" && !p.from.has(given) {
		return nil, nil, p.noProfile(given, p.managed.at())
	}
	if asked != "" && !p.from.has(asked) {
		return nil, nil, p.noProfile(asked, at)
	}
	if asked != "" && asked != given {
		notes = append(notes, fmt.Sprintf("permissions %s (%s) are not to be had: %s has %s in their place. What %s does not let is not let all the same", asked, at, p.managed.at(), given, asked))
	}
	perms, more, err := p.get(given, asked)
	return perms, append(notes, more...), err
}

// Get is the profile name.
func (p *Profiles) Get(name string) (*door.Permissions, []string, error) {
	if !p.from.has(name) {
		return nil, nil, p.noProfile(name, "")
	}
	return p.get(name, "")
}

func (p *Profiles) noProfile(name, at string) error {
	text := fmt.Sprintf("there is no permission profile %s: there are %s", quote(name), strings.Join(p.from.names(), ", "))
	if at != "" {
		text = at + ": " + text
	}
	return errors.New(text)
}

// get is the profile given; asked, if it is another and not "", takes away from it.
func (p *Profiles) get(given, asked string) (*door.Permissions, []string, error) {
	prof, notes, err := p.from.profile(given)
	if err != nil {
		return nil, nil, err
	}
	out := &door.Permissions{Profile: prof}
	limit := func(l *access.Profile, more []string, err error) error {
		if err != nil {
			return err
		}
		notes = append(notes, more...)
		if l != nil && !slices.ContainsFunc(out.Limits, func(o access.Profile) bool { return reflect.DeepEqual(o, *l) }) {
			out.Limits = append(out.Limits, *l)
		}
		return nil
	}
	if asked != "" && asked != given {
		out.Name = asked
		prof, more, err := p.from.profile(asked)
		if err := limit(&prof, more, err); err != nil {
			return nil, nil, err
		}
	}
	return out, notes, nil
}

// ProfileInfo is one of the profiles there are, for who is to choose.
type ProfileInfo struct {
	Name, Description string
	// Not is why it is not to be had; "": it is.
	Not string
}

// List are the profiles there are: kcodex's first, then by name.
func (p *Profiles) List() (all []ProfileInfo) {
	for _, name := range p.from.names() {
		i := ProfileInfo{Name: name, Description: p.from.description(name)}
		if _, _, err := p.get(name, ""); err != nil {
			i.Not = err.Error()
		}
		all = append(all, i)
	}
	return all
}

// layers are those that describe profiles for one table.
type layers struct{ own []*Layer }

// toHold is what to write for the profile name to hold, for who has described it and has not said so. If no line
// of it is about the whole disk, all that it does not name will be shut: that is seldom what was meant by
// two lines about the keys, and then it says what to build it on.
func (ls layers) toHold(name string) string {
	text := defaultPermissionsKey + " = " + quote(name)
	if p, _, err := ls.profile(name); err == nil && !p.Everywhere() {
		text += fmt.Sprintf(" and, in [%s], extends = %s (without it, what it does not name is shut)", KeyPath([]string{permissionsKey, name}), quote(access.Writes))
	}
	return text
}

// highest is the highest of ls that has a profile of that name.
func highest(ls []*Layer, name string) *Layer {
	for _, l := range slices.Backward(ls) {
		if tableOf(l, name) != nil {
			return l
		}
	}
	return nil
}

func tableOf(l *Layer, name string) map[string]any {
	return lookupTable(l.says(), []string{permissionsKey, name})
}

func (ls layers) has(name string) bool {
	_, ok := access.BuiltIn(name)
	return ok || highest(ls.own, name) != nil
}

// names are all there are.
func (ls layers) names() []string {
	all := map[string]bool{}
	for _, l := range ls.own {
		for name := range lookupTable(l.says(), []string{permissionsKey}) {
			all[name] = true
		}
	}
	return append([]string{access.ReadOnly, access.Writes, access.FullAccess}, sortedKeys(all)...)
}

func (ls layers) description(name string) string {
	for _, l := range slices.Backward(ls.own) {
		if text, _ := tableOf(l, name)["description"].(string); text != "" {
			return text
		}
	}
	return ""
}

// link is one profile of those that one is built on.
type link struct {
	name string
	from []*Layer // that describe it, the lowest first; nil: it is kcodex's
}

// chain is the profile name, what it extends, what that does, and so on.
func (ls layers) chain(name string) (links []link, err error) {
	var said string // where the one before says so
	for {
		if _, ok := access.BuiltIn(name); ok {
			if name == access.FullAccess && links != nil {
				return nil, fmt.Errorf("%s: a profile cannot be built on %s: that one has no lines, and what it lets is everything", said, name)
			}
			return append(links, link{name: name}), nil
		}
		k := link{name: name, from: ls.own}
		if highest(k.from, name) == nil {
			return nil, fmt.Errorf("%s: there is no permission profile %s", said, quote(name))
		}
		if i := slices.IndexFunc(links, func(o link) bool { return o.name == name }); i >= 0 {
			var round []string
			for _, o := range links[i:] {
				round = append(round, o.name)
			}
			return nil, fmt.Errorf("%s: %s is built on itself: %s", said, name, strings.Join(append(round, name), " -> "))
		}
		links = append(links, k)
		next := ""
		for _, l := range slices.Backward(k.from) {
			if text, ok := tableOf(l, name)["extends"].(string); ok {
				next, said = text, l.at([]string{permissionsKey, name, "extends"})
				break
			}
		}
		if next == "" {
			return links, nil
		}
		name = next
	}
}

// profile puts name together: what it is built on first, and of each the lowest layer first. What comes later
// replaces the line about the same place, and no other.
func (ls layers) profile(name string) (access.Profile, []string, error) {
	links, err := ls.chain(name)
	if err != nil {
		return access.Profile{}, nil, err
	}
	r := reading{p: access.Profile{Name: name}}
	for _, k := range slices.Backward(links) {
		if b, ok := access.BuiltIn(k.name); ok {
			r.p.Kind, r.p.Network = b.Kind, b.Network
			for _, l := range b.Files {
				if len(links) > 1 {
					l.From = k.name
				}
				r.put(l)
			}
			continue
		}
		for _, l := range k.from {
			if tableOf(l, k.name) != nil {
				r.add(l, k.name)
			}
		}
	}
	p, notes, err := r.done()
	switch {
	case err != nil || !p.Holds():
	case len(p.Files) == 0:
		notes = append(notes, fmt.Sprintf("permissions %s has no line: nothing may be read or written", name))
	case !p.Everywhere():
		l := highest(ls.own, name)
		notes = append(notes, fmt.Sprintf("%s: permissions %s has no line about :root, and what it does not name is shut. With extends = %s it has one", l.at([]string{permissionsKey, name}), name, quote(access.Writes)))
	}
	return p, notes, err
}

// reading is a profile while it is put together.
type reading struct {
	p     access.Profile
	nth   int // how often somebody has said something (access.Line.Nth)
	roots map[string]bool
	notes []string
	errs  []error
}

// put is l in the place of what is there about the same.
func (r *reading) put(l access.Line) {
	if i := slices.IndexFunc(r.p.Files, func(o access.Line) bool { return o.At == l.At && o.Sub == l.Sub }); i >= 0 {
		r.p.Files[i] = l
		return
	}
	r.p.Files = append(r.p.Files, l)
}

// add is what the layer l has in the profile name.
func (r *reading) add(l *Layer, name string) {
	path := []string{permissionsKey, name}
	wrong := func(key string, err error) {
		path := append(slices.Clip(path), strings.Split(key, ".")...)
		r.errs = append(r.errs, fmt.Errorf("%s: %s: %w", l.at(path), KeyPath(path), err))
	}
	table := tableOf(l, name)
	r.nth++
	for _, key := range sortedKeys(table) {
		sub, isTable := table[key].(map[string]any)
		switch {
		case key == "description", key == "extends":
		case key == "filesystem" && isTable:
			lines, notes, err := access.ReadLines(sub, func(at, sub string) (string, string) {
				path := append(slices.Clip(path), key, at)
				if sub != "" {
					path = append(path, sub)
				}
				return l.at(path), ""
			})
			r.notes = append(r.notes, notes...)
			if err != nil {
				r.errs = append(r.errs, err)
			}
			for _, line := range lines {
				line.Nth = r.nth
				r.put(line)
			}
		case key == "network" && isTable:
			for _, k := range sortedKeys(sub) {
				on, isBool := sub[k].(bool)
				if k != "enabled" || !isBool {
					wrong("network."+k, errors.New("all that is known there is enabled, true or false"))
					continue
				}
				r.p.Network = on
			}
		case key == "workspace_roots" && isTable:
			for _, dir := range sortedKeys(sub) {
				on, isBool := sub[dir].(bool)
				if !isBool || !filepath.IsAbs(dir) && dir != "~" && !strings.HasPrefix(dir, "~/") {
					wrong(key, fmt.Errorf("%s: each is a folder, absolute or beginning with ~/, and true or false", quote(dir)))
					continue
				}
				if r.roots == nil {
					r.roots = map[string]bool{}
				}
				r.roots[filepath.Clean(dir)] = on
			}
		default:
			wrong(key, errors.New("that is nothing a profile has: it has description, extends, workspace_roots, [filesystem] and [network]"))
		}
	}
}

func (r *reading) done() (access.Profile, []string, error) {
	if len(r.errs) > 0 {
		return access.Profile{}, nil, errors.Join(r.errs...)
	}
	r.p.Roots = yes(r.roots)
	return r.p, r.notes, nil
}
