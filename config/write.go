package config

// Lesson 21: a setting the user changes in a program, not in an editor, is
// written back to the user's file: the top of the layers that are the
// user's, the profile's file if one is picked (UserLayer). Write checks
// it first, the way Codex's app-server does a config/batchWrite
// (config_manager_service.rs, apply_edits):
//
//   - a writer that read the file at one version, and finds it at another,
//     is refused: someone changed the file in between (Version);
//   - a key the admin's requirements set cannot be written, nor a feature
//     they pin, to the other value: every load would refuse it. A list of
//     what is allowed (allowed_models) does not stop a write, as in Codex:
//     the load falls back, and says so;
//   - what would not load is not written: a value of the wrong type.
//
// And it says what the user should know: a value written that is not the
// one in force, for a layer above the user's (a project's, the command
// line's, the admin's) or a requirement puts another in force; a key
// kcodex does not read.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"

	"github.com/programming-pupil/kernel-codex/internal/editfile"
)

// Version is l's version: a hash of what its file says, not of how it is
// written. A comment, a blank line, the order of the keys change no
// version; a value does. Codex's version_for_toml (config/src/
// fingerprint.rs) hashes the same: the parsed values, keys sorted, through
// sha256.
func (l *Layer) Version() string {
	h := sha256.New()
	fingerprint(h, l.Values)
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}

// fingerprint writes v to w: a table with its keys sorted, each value with
// its type, for 1 and 1.0 are two values.
func fingerprint(w io.Writer, v any) {
	switch v := v.(type) {
	case map[string]any:
		fmt.Fprint(w, "{")
		for _, k := range sortedKeys(v) {
			fmt.Fprintf(w, "%q:", k)
			fingerprint(w, v[k])
			fmt.Fprint(w, ",")
		}
		fmt.Fprint(w, "}")
	case []any:
		fmt.Fprint(w, "[")
		for _, e := range v {
			fingerprint(w, e)
			fmt.Fprint(w, ",")
		}
		fmt.Fprint(w, "]")
	default:
		fmt.Fprintf(w, "%T(%v)", v, v)
	}
}

// UserLayer is the layer the user's settings are written to: the profile's,
// if one is picked, else the user's config.toml. nil if s has neither.
// Codex's get_active_user_layer: its profile's layer is a user layer too.
func (s *Stack) UserLayer() *Layer {
	if i := s.userLayer(); i >= 0 {
		return &s.Layers[i]
	}
	return nil
}

// userLayer is the index of UserLayer in s.Layers; -1 if none.
func (s *Stack) userLayer() int {
	for i := len(s.Layers) - 1; i >= 0; i-- {
		if k := s.Layers[i].Kind; k == User || k == Profile {
			return i
		}
	}
	return -1
}

// ErrVersionConflict is the error of a Write whose expected version is not
// the file's: someone changed the file since the writer read it. Codex's
// ConfigVersionConflict.
var ErrVersionConflict = errors.New("the file was changed since it was read: read it again")

// ErrRequired is the error of a Write of a key the admin's requirements
// set: Codex's ConfigRequirementReadonly.
var ErrRequired = errors.New("set by requirements")

// Written is what Write did.
type Written struct {
	// File is the file written to: UserLayer's.
	File string
	// Version is the file's version now.
	Version string
	// Changed is false if the file said so already: it was not written.
	Changed bool
	// Warnings are what the user should know: a value written that is not
	// the one in force, and why; a key kcodex does not read.
	Warnings []string
}

// Write makes edits to the user's file (UserLayer), in place (EditFile),
// as one: all of them or none. If expected is not "", it is the version the
// writer read the file at: if the file is at another now, Write refuses,
// with ErrVersionConflict. "" writes whatever the file says now, as
// Codex's TUI does.
//
// The file is read again, not taken from s: s may have been loaded long
// ago. Once it is written, s holds what it says: UserLayer().Version() is
// the new version.
func (s *Stack) Write(expected string, edits ...Edit) (Written, error) {
	i := s.userLayer()
	if i < 0 {
		return Written{}, errors.New("config: no user layer to write to")
	}
	user := &s.Layers[i]
	w := Written{File: user.Path}
	f, err := editfile.Read(user.Path)
	if err != nil {
		return w, err
	}
	now, err := parseFile(user.Path, []byte(f.Text))
	if err != nil {
		return w, err
	}
	at := Layer{Kind: user.Kind, Path: user.Path, Values: now}
	if expected != "" && expected != at.Version() {
		return w, fmt.Errorf("%s is at version %s, not %s: %w", user.Path, at.Version(), expected, ErrVersionConflict)
	}
	rules, err := s.Requirements.Rules()
	if err != nil {
		return w, err
	}
	for _, e := range edits {
		if rules.OpenAIBaseURL != "" && overlaps(e.Path, []string{"openai_base_url"}) {
			return w, fmt.Errorf("openai_base_url is %w (%s): it cannot be changed", ErrRequired, s.Requirements.Source("openai_base_url"))
		}
		if rules.ModelProvider != "" && overlaps(e.Path, []string{"model_provider"}) {
			return w, fmt.Errorf("model_provider is %w (%s): it cannot be changed", ErrRequired, s.Requirements.Source("model_provider"))
		}
		for _, id := range sortedKeys(rules.ModelProviders) {
			if p := []string{"model_providers", id}; overlaps(e.Path, p) {
				return w, fmt.Errorf("%s is %w (%s): it cannot be changed", KeyPath(p), ErrRequired, s.Requirements.Source(KeyPath(p)))
			}
		}
	}
	text, changed, err := editText(user.Path, f.Text, edits)
	if err != nil {
		return w, err
	}
	after := at
	if after.Values, err = parseFile(user.Path, []byte(text)); err != nil {
		return w, err
	}
	for _, k := range sortedKeys(rules.Features) {
		p := []string{"features", k}
		v, ok := lookup(after.Values, p)
		if ok && v != any(rules.Features[k]) && slices.ContainsFunc(edits, func(e Edit) bool { return overlaps(e.Path, p) }) {
			return w, fmt.Errorf("%s = %s: the feature is pinned to %t, %w (%s)", KeyPath(p), Format(v), rules.Features[k], ErrRequired, s.Requirements.Source(KeyPath(p)))
		}
	}
	next := *s
	next.Layers = slices.Clone(s.Layers)
	next.Layers[i] = after
	if _, err := next.Values(); err != nil {
		return w, fmt.Errorf("cannot write %s: %w", editsString(edits), err)
	}
	if changed {
		if err := f.Write(text); err != nil {
			return w, err
		}
	}
	s.Layers[i] = after
	w.Changed, w.Version = changed, after.Version()
	w.Warnings = s.writeWarnings(i, edits)
	return w, nil
}

// overlaps reports whether a and b are one path, or one is in the other.
func overlaps(a, b []string) bool {
	return hasPrefix(a, b) || hasPrefix(b, a)
}

// writeWarnings says, of the edits just written to the layer user, each
// that is not what is in force, and why; and each key kcodex does not
// read. Codex says the first of the former (OkOverridden, with the layer
// in force: compute_override_metadata).
func (s *Stack) writeWarnings(user int, edits []Edit) []string {
	var out []string
	file := s.Layers[user].Path
	eff := s.Effective()
	replaced, _ := s.Replaced() // Write checked that the stack loads
	for _, e := range edits {
		key := KeyPath(e.Path)
		written := fmt.Sprintf("%s = %s is written to %s", key, Format(e.Value), file)
		if e.Value == nil {
			written = fmt.Sprintf("%s is removed from %s", key, file)
		}
		mine, set := lookup(s.Layers[user].Values, e.Path)
		if r, ok := replaced[key]; ok && set && !reflect.DeepEqual(r, mine) {
			out = append(out, fmt.Sprintf("%s, but the requirements put %s in force.", written, Format(r)))
			continue
		}
		v, ok := lookup(eff, e.Path)
		if !ok && set {
			if l := s.displacedBy(user, e.Path); l != nil {
				out = append(out, fmt.Sprintf("%s, but %s has shell environment filters that replace it: those are in force.", written, l.Name()))
			}
		}
		if !ok || set && reflect.DeepEqual(v, mine) {
			continue
		}
		for j := len(s.Layers) - 1; j > user; j-- {
			l := &s.Layers[j]
			if v, ok := lookup(l.Values, e.Path); ok && l.Disabled == "" {
				out = append(out, fmt.Sprintf("%s, but %s sets %s = %s: that is in force.", written, l.Name(), key, Format(v)))
				break
			}
		}
	}
	for _, e := range edits {
		if e.Value == nil {
			continue
		}
		t := map[string]any{}
		setPath(t, e.Path, e.Value)
		for _, p := range unknownKeys(t, valuesType, nil) {
			out = append(out, fmt.Sprintf("kcodex does not read %s: it is written all the same. Check for a typo.", KeyPath(p)))
		}
	}
	return out
}
