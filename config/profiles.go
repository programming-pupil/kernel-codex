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

// Lesson 119: which profile holds, and who has a say in it.
//
// The layers of a config are one on top of the other, and what the higher one says is so. That is right for
// what one and the same person says in several places: what they said last is what they mean. It is wrong
// for what two say who do not want the same. A project's config comes with the project, from whoever wrote
// that; if what it says of config/secrets.yaml were put on top of what the user says, a project could have
// itself let in, and if it were put below, it could not say that it has something nobody should read.
//
// So there are two ways to put what is said together:
//
//   - what the user says, in their config.toml, in a -p file, on the command line, and an admin's defaults
//     below that, is one table. Of two lines about one place the one that was said last is in it;
//   - each of the others has a table of its own, which takes away and does not give: each config.toml of a
//     project that the user trusts, and what the requirements let nobody read. Only what all of them let is
//     let (package door).
//
// And if the admin does not let the user have the profile they asked for, the admin's holds, and the one
// that was asked for becomes such a table too. Else who asks for less than the admin's would get
// more, for asking (Codex issue 47464).

// Profiles are the permission profiles of a config. They do not change while kcodex runs.
type Profiles struct {
	s       *Stack
	from    layers   // the user's, with an admin's defaults, and the profiles of the requirements
	project []*Layer // the project's, its root's first
	deny    *access.Profile
	allowed map[string]bool // nil: any
	instead string          // the one that holds if what is asked for is not allowed
	asked   choice          // what the user's config says, or the command line
	managed choice          // what the admin's managed_config.toml says, which is on top of that
}

// choice is a default_permissions.
type choice struct {
	name string
	l    *Layer
	flag bool // it is on the command line
}

func (c choice) at() string { return c.l.at([]string{defaultPermissionsKey}) }

// Profiles reads what the config and the requirements say of profiles. An error says what is wrong with who may
// choose what; what is wrong with a profile is only said of one that is to hold.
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
			p.project = append(p.project, l)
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
	var err error
	if p.from.admin, p.deny, err = s.Requirements.requiredProfiles(); err != nil {
		return nil, err
	}
	for _, l := range p.from.admin {
		for _, name := range sortedKeys(lookupTable(l.says(), []string{permissionsKey})) {
			if has := highest(p.from.own, name); has != nil {
				path := []string{permissionsKey, name}
				return nil, fmt.Errorf("config: %s: %s: the requirements have a profile of that name (%s): call yours something else", has.at(path), KeyPath(path), l.at(path))
			}
		}
	}
	return p, p.checkRequired()
}

// checkRequired reads which profiles the requirements allow. An admin who got it wrong hears of it before
// anybody works by it; Codex stops at the same (validate_required_permission_profile_catalog).
func (p *Profiles) checkRequired() (err error) {
	if p.allowed, err = p.s.allowedProfiles(); err != nil {
		return err
	}
	eff := p.s.Requirements.Effective()
	fallback, isSet := eff[defaultPermissionsKey]
	p.instead, _ = fallback.(string)
	said := func(key string) string {
		return fmt.Sprintf("requirements: %s (%s)", key, p.s.Requirements.Source(key))
	}
	switch {
	case isSet && p.instead == "":
		return fmt.Errorf("%s is the name of a profile", said(defaultPermissionsKey))
	case p.allowed == nil && isSet:
		return fmt.Errorf("%s: it is what holds in the place of a profile that is not allowed, and %s does not say which are", said(defaultPermissionsKey), allowedProfilesKey)
	case p.allowed == nil:
		return nil
	}
	for _, name := range yes(p.allowed) {
		// Codex takes one that is described in any config it has loaded, the user's too, and its documentation says to
		// describe them in the requirements. Here they have to be there: a name is no hold on whoever says what is in it.
		if _, ok := access.BuiltIn(name); !ok && highest(p.from.admin, name) == nil {
			text := fmt.Sprintf("requirements: %s: they do not describe the profile %s", allowedProfilesKey, quote(name))
			if l := highest(p.from.own, name); l != nil {
				path := []string{permissionsKey, name}
				text += fmt.Sprintf(". %s does, and could say anything there: it has to be in the requirements", l.at(path))
			}
			return errors.New(text)
		}
	}
	if !isSet {
		if !p.allowed[access.Writes] || !p.allowed[access.ReadOnly] {
			return fmt.Errorf("requirements: %s does not have both %s and %s: then %s has to say what holds in the place of one that is not allowed", allowedProfilesKey, access.Writes, access.ReadOnly, defaultPermissionsKey)
		}
		p.instead = access.Writes
	}
	if !p.allowed[p.instead] {
		return fmt.Errorf("%s = %s is not one that %s allows", said(defaultPermissionsKey), quote(p.instead), allowedProfilesKey)
	}
	if name := p.managed.name; name != "" && !p.allowed[name] { // one admin, or two, who do not agree
		return fmt.Errorf("requirements: %s does not have %s, and %s says that it holds", allowedProfilesKey, name, p.managed.at())
	}
	return nil
}

// Allowed is an error if the requirements do not let anybody have the profile name.
func (p *Profiles) Allowed(name string) error {
	switch {
	case p.managed.name != "" && name != p.managed.name:
		return fmt.Errorf("permissions %s: %s says that %s holds", name, p.managed.at(), p.managed.name)
	case p.allowed != nil && !p.allowed[name]:
		return fmt.Errorf("permissions %s: the requirements allow %s", name, strings.Join(yes(p.allowed), ", "))
	}
	return nil
}

// Yolo is an error if nobody may have everything, with nobody asked (-yolo). What the requirements let
// nobody read is one reason: of what runs unasked, nobody looks at what it reads. Another profile on the same
// command line is the other: whoever writes both believes that it holds.
func (p *Profiles) Yolo() error {
	if p.asked.flag && p.asked.name != access.FullAccess {
		return fmt.Errorf("the command line has %s = %s too: nobody is asked about a command then, and nothing keeps one to that", defaultPermissionsKey, quote(p.asked.name))
	}
	if err := p.Allowed(access.FullAccess); err != nil {
		return err
	}
	if p.deny != nil {
		return fmt.Errorf("the requirements have files that are not to be read (%s)", p.deny.By)
	}
	return nil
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
	case asked == "" && p.allowed != nil:
		given = p.instead
	case asked == "":
		given = access.Writes
	}
	if p.allowed != nil && !p.allowed[given] {
		given = p.instead
	}
	if p.managed.name != "" && !p.from.has(given) {
		return nil, nil, p.noProfile(given, p.managed.at())
	}
	if asked != "" && !p.from.has(asked) {
		return nil, nil, p.noProfile(asked, at)
	}
	if asked != "" && asked != given {
		by := "the requirements have"
		if given == p.managed.name {
			by = p.managed.at() + " has"
		}
		notes = append(notes, fmt.Sprintf("permissions %s (%s) are not to be had: %s %s in their place. What %s does not let is not let all the same", asked, at, by, given, asked))
	}
	perms, more, err := p.get(given, asked)
	return perms, append(notes, more...), err
}

// Get is the profile name, with the tables of who else has a say. Whether name is allowed, Allowed says.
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
	if l := highest(p.project, name); l != nil {
		text += fmt.Sprintf(". %s has one, but a project can only take something away from yours. It does so if it says itself %s", l.at([]string{permissionsKey, name}), p.from.and(p.project...).toHold(name))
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
	names := []string{given}
	if asked != "" && asked != given {
		out.Name = asked
		names = append(names, asked)
		prof, more, err := p.from.profile(asked)
		if err := limit(&prof, more, err); err != nil {
			return nil, nil, err
		}
	}
	for i, l := range p.project {
		// What a folder further up wants to hold does, for the one below too: it may have a line more for it.
		for _, name := range append(slices.Clip(names), wanted(p.project[:i])...) {
			if err := limit(p.takes(p.project[:i], l, name)); err != nil {
				return nil, nil, err
			}
			// And what l takes away from the user's by itself it does still, whatever is further up.
			if alone, _, err := p.takes(nil, l, name); i > 0 && err == nil {
				_ = limit(alone, nil, nil)
			}
		}
		if n := p.unused(i, append(slices.Clip(names), wanted(p.project)...)); n != "" && !slices.Contains(notes, n) {
			notes = append(notes, n)
		}
	}
	return out, notes, limit(p.deny, nil, nil)
}

// wants is the profile that l says is to hold, "" if it does not say.
func (l *Layer) wants() string {
	name, _ := l.says()[defaultPermissionsKey].(string)
	return name
}

// wanted are those of all of ls.
func wanted(ls []*Layer) (names []string) {
	for _, l := range ls {
		if name := l.wants(); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// takes is what the project's layer l takes away from the profile name; nil: nothing. above are the
// project's layers of the folders further up: what they describe is there for l to choose, to build on, or to
// add a line to.
//
// If it says with default_permissions which profile is to hold, it is that one, all of it: what that one does
// not name is shut. It may be one of the user's, one that l describes, or one of the user's with more
// lines in l. Else it is the lines l has for name, or for what name is built on; and of all that it does
// not name it says nothing.
func (p *Profiles) takes(above []*Layer, l *Layer, name string) (*access.Profile, []string, error) {
	below := p.from.and(above...)
	with := below.and(l)
	whole := func(name string) (*access.Profile, []string, error) {
		links, err := with.chain(name)
		for _, k := range links {
			if highest(p.from.admin, k.name) != nil && tableOf(l, k.name) != nil {
				path := []string{permissionsKey, k.name}
				return nil, nil, fmt.Errorf("config: %s: %s: the requirements have a profile of that name: call this one something else", l.at(path), KeyPath(path))
			}
		}
		if err != nil {
			return nil, nil, err
		}
		prof, notes, err := with.profile(name)
		prof.By = l.file()
		return &prof, notes, err
	}
	if own := l.wants(); own != "" {
		if !with.has(own) {
			return nil, nil, fmt.Errorf("%s: there is no permission profile %s: there are %s", l.at([]string{defaultPermissionsKey}), quote(own), strings.Join(with.names(), ", "))
		}
		return whole(own)
	}
	links, err := below.chain(name)
	if err != nil {
		return nil, nil, err
	}
	part := reading{p: access.Profile{Name: name, By: l.file(), Partial: true, Network: true}}
	said := false
	for _, k := range slices.Backward(links) {
		table := tableOf(l, k.name)
		if table == nil {
			continue
		}
		if _, ok := table["extends"]; ok { // it is built on something else, for the project
			return whole(name)
		}
		said = true
		part.add(l, k.name)
	}
	if !said {
		return nil, nil, nil
	}
	prof, notes, err := part.done()
	if len(prof.Files) == 0 && prof.Network {
		return nil, notes, err
	}
	return &prof, notes, err
}

// unused says which profiles l describes that take nothing away, for they are not what holds, nor what that is built
// on.
func (p *Profiles) unused(i int, holds []string) string {
	l, all := p.project[i], p.from.and(p.project...)
	if l.wants() != "" {
		return ""
	}
	var names []string
	for _, name := range sortedKeys(lookupTable(l.says(), []string{permissionsKey})) {
		if !slices.ContainsFunc(holds, func(h string) bool {
			links, _ := all.chain(h)
			return slices.ContainsFunc(links, func(k link) bool { return k.name == name })
		}) {
			names = append(names, name)
		}
	}
	if names == nil {
		return ""
	}
	return fmt.Sprintf("%s describes the permission profile %s, and nothing there says that it holds: it takes nothing away. It does with %s", l.at([]string{permissionsKey, names[0]}), strings.Join(names, ", "), p.from.and(p.project[:i+1]...).toHold(names[0]))
}

// ProfileInfo is one of the profiles there are, for who is to choose.
type ProfileInfo struct {
	Name, Description string
	// Not is why it is not to be had; "": it is.
	Not string
}

// List are the profiles that may be chosen, and those that may not: kcodex's first, then by name.
func (p *Profiles) List() (all []ProfileInfo) {
	for _, name := range p.from.names() {
		i := ProfileInfo{Name: name, Description: p.from.description(name)}
		if err := p.Allowed(name); err != nil {
			i.Not = err.Error()
		} else if _, _, err := p.get(name, ""); err != nil {
			i.Not = err.Error()
		}
		all = append(all, i)
	}
	return all
}

// layers are those that describe profiles for one table. An admin's are apart: what is theirs is built on theirs
// alone, and on kcodex's, or whoever else writes down a profile of that name has a say in it.
type layers struct{ own, admin []*Layer }

// and is ls with more on top.
func (ls layers) and(more ...*Layer) layers {
	return layers{own: append(slices.Clip(ls.own), more...), admin: ls.admin}
}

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
	return ok || highest(ls.own, name) != nil || highest(ls.admin, name) != nil
}

// names are all there are.
func (ls layers) names() []string {
	all := map[string]bool{}
	for _, l := range slices.Concat(ls.own, ls.admin) {
		for name := range lookupTable(l.says(), []string{permissionsKey}) {
			all[name] = true
		}
	}
	return append([]string{access.ReadOnly, access.Writes, access.FullAccess}, sortedKeys(all)...)
}

func (ls layers) description(name string) string {
	for _, l := range slices.Backward(slices.Concat(ls.own, ls.admin)) {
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
	for admin := false; ; {
		if _, ok := access.BuiltIn(name); ok {
			if name == access.FullAccess && links != nil {
				return nil, fmt.Errorf("%s: a profile cannot be built on %s: that one has no lines, and what it lets is everything", said, name)
			}
			return append(links, link{name: name}), nil
		}
		k := link{name: name}
		if admin = admin || highest(ls.admin, name) != nil; admin {
			k.from = ls.admin
		} else {
			k.from = ls.own
		}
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
	case !p.Everywhere() && highest(ls.admin, name) == nil: // what the admin wrote, the user cannot change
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
				in := ""
				if l.Kind == Project {
					in = filepath.Dir(l.Path)
				}
				return l.at(path), in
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
				r.p.Network, r.p.Offline = on, !on
			}
		case key == "workspace_roots" && isTable:
			if l.Kind == Project {
				r.notes = append(r.notes, fmt.Sprintf("%s: workspace_roots is left out: a project says what may be done in its own folder", l.at(append(slices.Clip(path), key))))
				continue
			}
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
