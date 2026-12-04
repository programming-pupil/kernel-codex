package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/programming-pupil/kernel-codex/provider"
)

// resolvePaths makes the paths in v absolute, those of the fields tagged
// path: one a file sets is relative to the file's folder (a project's
// .kcodex folder, for a project's file), one the command line sets to the
// working directory; ~ is the user's home folder. A path means the same
// then, whichever folder kcodex runs in. Codex resolves the paths of its
// config the same way, layer by layer (AbsolutePathBuf,
// resolve_relative_paths_in_config_toml). Lesson 22.
//
// A path of a config server's fragment is left as it is: it has no folder.
func (s *Stack) resolvePaths(v *Values) error {
	rv := reflect.ValueOf(v).Elem()
	var origins map[string]*Layer
	for i := range rv.NumField() {
		f := rv.Type().Field(i)
		if f.Tag.Get("path") == "" || rv.Field(i).String() == "" {
			continue
		}
		p := rv.Field(i).String()
		key := tomlName(f)
		if p == "~" || strings.HasPrefix(p, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("%s = %q: %w", key, p, err)
			}
			rv.Field(i).SetString(filepath.Join(home, p[1:]))
			continue
		}
		if filepath.IsAbs(p) {
			continue
		}
		if origins == nil {
			origins = s.Origins()
		}
		if dir := s.folderOf(origins[key]); dir != "" {
			rv.Field(i).SetString(filepath.Join(dir, p))
		}
	}
	return nil
}

// resolveAuthDirs makes absolute the folder each provider's auth command
// runs in, as resolvePaths does a path: a cwd a file sets is from the
// file's folder, one the command line sets from the working directory; ~
// is the user's home folder. No cwd is the folder of the file that names
// the command: Codex's default cwd is ".", resolved the same way
// (ModelProviderAuthInfo). A command that runs from wherever kcodex was
// started would find its script one day, and not the next. Lesson 27.
func (s *Stack) resolveAuthDirs(providers map[string]provider.Info) error {
	var origins map[string]*Layer
	for id, p := range providers {
		if p.Auth == nil {
			continue
		}
		if origins == nil {
			origins = s.Origins()
		}
		cwd := p.Auth.Cwd
		from := origins[KeyPath([]string{"model_providers", id, "auth", "cwd"})]
		if cwd == "" {
			from = origins[KeyPath([]string{"model_providers", id, "auth", "command"})]
		}
		switch dir := s.folderOf(from); {
		case cwd == "~" || strings.HasPrefix(cwd, "~/"):
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("model_providers.%s.auth.cwd = %q: %w", id, cwd, err)
			}
			cwd = filepath.Join(home, cwd[1:])
		case cwd == "":
			cwd = dir
		case !filepath.IsAbs(cwd) && dir != "":
			cwd = filepath.Join(dir, cwd)
		}
		a := *p.Auth
		a.Cwd = cwd
		p.Auth = &a
		providers[id] = p
	}
	return nil
}

// folderOf is the folder a relative path l sets is relative to; "" if none.
func (s *Stack) folderOf(l *Layer) string {
	switch {
	case l == nil:
		return ""
	case l.Kind == Flags:
		return s.flagsDir
	case l.Kind == Project:
		return l.Path // the .kcodex folder
	case l.Kind == Defaults || l.Kind == Cloud || l.Path == "":
		return ""
	}
	return filepath.Dir(l.Path)
}
