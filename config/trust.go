package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// SaveTrust records in the user's config file that the user trusts the
// project whose key is key (ProjectInfo.Trust.Key): it adds
//
//	[projects."<key>"]
//	trust_level = "trusted"
//
// at the end of the file, which keeps every byte that was there, comments
// too. A file that cannot take it that way, because it says something of
// this project already, or holds the projects in an inline table, is left
// as it was, with an error: editing a file in place is a later lesson's.
// Codex records trust the same way, from its trust prompt and from
// codex exec --trust, with an editor that keeps the file's formatting
// (set_project_trust_level, core/src/config/mod.rs).
func SaveTrust(file, key string) error {
	old, err := os.ReadFile(file)
	mode := fs.FileMode(0o600)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if fi, err := os.Stat(file); err == nil {
			mode = fi.Mode().Perm()
		}
	}
	text := string(old)
	if text != "" && text[len(text)-1] != '\n' {
		text += "\n"
	}
	if text != "" {
		text += "\n"
	}
	text += "[projects." + quote(key) + "]\ntrust_level = \"trusted\"\n"

	// What the file will say must read back as meant.
	v, err := parseFile(file, []byte(text))
	if err != nil {
		return fmt.Errorf("cannot add %s to %s: %w; add it by hand", key, file, err)
	}
	s := &Stack{Layers: []Layer{{Kind: User, Path: file, Values: v}}}
	vals, err := s.Values()
	if err != nil {
		return err
	}
	if got := vals.Projects[key].TrustLevel; got != "trusted" {
		return fmt.Errorf("cannot add %s to %s: it reads back as %q", key, file, got)
	}

	// Write it whole, then put it in place: a crash halfway leaves the
	// old file, not half of the new one.
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing left there once renamed
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
