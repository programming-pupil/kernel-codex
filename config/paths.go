package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
