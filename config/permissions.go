package config

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/access"
)

// Lesson 119: what the model may read and write (Lesson 118) is said in the config, under a name:
//
//	default_permissions = "shop"          # the one that holds
//
//	[permissions.shop]
//	description = "the back room"
//	extends = ":workspace"                # begin with that one's lines
//	[permissions.shop.filesystem]
//	"~/notes" = "deny"
//	[permissions.shop.filesystem.":workspace_roots"]
//	"config" = "deny"
//	"config/app.yaml" = "read"
//
// The keys are Codex's. This file has their types, what an admin says of them in the requirements, and
// what Codex had before them; profiles.go puts them together, and says which one holds.

// PermissionProfile is a [permissions.<name>] table. Profiles reads it line by line, for where a line stands
// says what it is good for; here are its keys.
type PermissionProfile struct {
	// Description is for who chooses. It is not handed on by Extends.
	Description string `toml:"description"`
	// Extends is the profile whose lines this one begins with. :danger-full-access has none.
	Extends string `toml:"extends"`
	// WorkspaceRoots are more folders that ":workspace_roots" stands for, each true, or false to take back
	// what a lower layer says. kcodex reads no rules there and no config: that is for Lesson 126.
	WorkspaceRoots map[string]bool `toml:"workspace_roots"`
	// Filesystem is the table: access.ReadFiles.
	Filesystem map[string]any `toml:"filesystem" keys:"filesystem"`
	Network    struct {
		// Enabled: commands may use the network. Nothing keeps to it before there is a cage (Lesson 120).
		Enabled *bool `toml:"enabled"`
	} `toml:"network"`
}

const (
	permissionsKey        = "permissions"
	defaultPermissionsKey = "default_permissions"
	allowedProfilesKey    = "allowed_permission_profiles"
)

// What of requirements.toml's [permissions] is no profile: it is there for every one.
var notProfiles = []string{"filesystem", "network", "credentials"}

// requiredProfiles are the profiles the requirements describe, a layer of them for each of theirs, and
// what they let nobody read, nil if nothing: permissions.filesystem.deny_read, which each layer adds to. All
// other requirements a higher layer may loosen; this one it cannot, as in Codex (requirements_layers/
// permissions.rs).
func (r *Requirements) requiredProfiles() (layers []*Layer, deny *access.Profile, err error) {
	for i := range r.Layers {
		l := &r.Layers[i]
		table, _ := l.Values[permissionsKey].(map[string]any)
		profiles := map[string]any{}
		for _, name := range sortedKeys(table) {
			path := []string{permissionsKey, name}
			switch {
			case name == "filesystem":
				lines, err := l.denyRead(table[name])
				if err != nil {
					return nil, nil, fmt.Errorf("requirements: %w", err)
				}
				if len(lines) == 0 {
					continue
				}
				if deny == nil {
					deny = &access.Profile{Name: "deny_read", Partial: true, Network: true}
				}
				if deny.By != "" {
					deny.By = "the requirements" // more than one file of them: each line knows its own
				} else {
					deny.By = l.source()
				}
				deny.Files = append(deny.Files, lines...)
			case slices.Contains(notProfiles, name): // what it says is not kept to, and an admin is to know
				return nil, nil, fmt.Errorf("requirements: %s: %s: this kcodex cannot keep to that", l.at(path), KeyPath(path))
			case strings.HasPrefix(name, ":"):
				return nil, nil, fmt.Errorf("requirements: %s: %s: a name that begins with a colon is kcodex's own", l.at(path), KeyPath(path))
			default:
				profiles[name] = table[name]
			}
		}
		if len(profiles) > 0 {
			own := *l
			own.Values = map[string]any{permissionsKey: profiles}
			layers = append(layers, &own)
		}
	}
	return layers, deny, nil
}

// denyRead are the lines of l's permissions.filesystem, v.
func (l *Layer) denyRead(v any) (lines []access.Line, err error) {
	path := []string{permissionsKey, "filesystem"}
	table, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: %s is no table", l.at(path), KeyPath(path))
	}
	for _, key := range sortedKeys(table) {
		path := append(slices.Clip(path), key)
		all, isList := table[key].([]any)
		if key != "deny_read" || !isList {
			return nil, fmt.Errorf("%s: %s: all that is known there is deny_read, a list of paths", l.at(path), KeyPath(path))
		}
		for _, at := range all {
			text, _ := at.(string)
			if text == "" || strings.HasPrefix(text, ":") || text == "glob_scan_max_depth" {
				return nil, fmt.Errorf("%s: deny_read: %s is no path: one is absolute, or begins with ~/", l.at(path), Format(at))
			}
			line, _, err := access.ReadLines(map[string]any{text: string(access.Deny)}, func(string, string) (string, string) { return l.at(path), "" })
			if err != nil {
				return nil, err
			}
			lines = append(lines, line...)
		}
	}
	return lines, nil
}

// ownPermissions takes what the project's layer l says of permissions out of its Values.
func (l *Layer) ownPermissions() error {
	l.permissions = map[string]any{}
	for _, key := range []string{defaultPermissionsKey, permissionsKey} {
		if v, ok := l.Values[key]; ok {
			l.permissions[key] = v
			delete(l.Values, key)
		}
	}
	b, err := toml.Marshal(l.permissions)
	if err == nil {
		var v Values
		err = toml.Unmarshal(b, &v)
	}
	if err != nil {
		return fmt.Errorf("config: %s: %w", l.file(), err)
	}
	return nil
}

// says is where l says something of permissions.
func (l *Layer) says() map[string]any {
	if l.Kind == Project {
		return l.permissions
	}
	return l.Values
}

// at is where path is written in l, for whoever is to change it: the file and the line, or what there is
// in the place of a file.
func (l *Layer) at(path []string) string {
	if l.Kind == Flags {
		return "-c"
	}
	if l.raw == nil {
		return l.source()
	}
	row, _ := locate(l.raw, path)
	return fmt.Sprintf("%s:%d", l.file(), row)
}

// source is the file l was read from, or what it is called if it was none.
func (l *Layer) source() string {
	if l.raw == nil {
		return l.Name()
	}
	return l.file()
}

// file is the file l was read from.
func (l *Layer) file() string {
	if l.Kind == Project {
		return l.Path + "/" + FileName
	}
	return l.Path
}

// checkSandboxMode is an error if a layer says with the keys Codex had before there were profiles what may
// be touched: sandbox_mode, [sandbox_workspace_write], and allowed_sandbox_modes in the requirements. Of a key it does
// not know kcodex says that it is ignored, and goes on; here somebody has written down that nothing is to be
// written, and it would be.
//
// Codex reads both, and which one counts, if both are there, is not what its documentation says (issue
// 36448), nor what an admin expects (issue 47464). kcodex has nobody who wrote the old ones for it: it knows
// one way to say it, and shows how what is there is said so.
func (s *Stack) checkSandboxMode() error {
	const mode, writes = "sandbox_mode", "sandbox_workspace_write"
	for i := range s.Layers {
		l := &s.Layers[i]
		_, hasMode := l.Values[mode]
		_, hasWrites := l.Values[writes]
		if l.Disabled != "" || !hasMode && !hasWrites {
			continue
		}
		key := mode
		if !hasMode {
			key = writes
		}
		text := fmt.Sprintf("%s: %s is how Codex said it once. kcodex does not read it, and would go on as if it were not there", l.at([]string{key}), key)
		if now := inProfiles(l.Values[mode], l.Values[writes]); now != "" {
			text += ". In its place, write:\n\n" + now
		}
		return fmt.Errorf("config: %s", text)
	}
	for i := range s.Requirements.Layers {
		l := &s.Requirements.Layers[i]
		const key = "allowed_sandbox_modes"
		v, ok := l.Values[key]
		if !ok {
			continue
		}
		text := fmt.Sprintf("%s: %s is how Codex said it once, and kcodex does not keep to it", l.at([]string{key}), key)
		all, _ := v.([]any)
		allowed, least := "", ""
		for _, mode := range []string{"read-only", "workspace-write", "danger-full-access"} {
			if slices.Contains(all, any(mode)) {
				least = cmp.Or(least, profileOf(mode)) // who is not to have what they ask for gets the least there is
				allowed += fmt.Sprintf("%s = true\n", quote(profileOf(mode)))
			}
		}
		if allowed != "" {
			text += ". In its place, write:\n\n" + defaultPermissionsKey + " = " + quote(least) + "\n\n[" + allowedProfilesKey + "]\n" + allowed
		}
		return fmt.Errorf("requirements: %s", text)
	}
	return nil
}

// profileOf is the profile that is what sandbox_mode = mode was; "" if that was nothing.
func profileOf(mode any) string {
	switch mode {
	case "read-only":
		return access.ReadOnly
	case "workspace-write":
		return access.Writes
	case "danger-full-access":
		return access.FullAccess
	}
	return ""
}

// inProfiles is a config with a profile that lets what sandbox_mode = mode did, and [sandbox_workspace_write]; ""
// if nobody can tell what that was.
func inProfiles(mode, writes any) string {
	name := access.ReadOnly // what Codex took with no sandbox_mode
	if mode != nil {
		name = profileOf(mode)
	}
	table, _ := writes.(map[string]any)
	if name != access.Writes || len(table) == 0 {
		if name == "" {
			return ""
		}
		return defaultPermissionsKey + " = " + quote(name) + "\n"
	}
	files, network := "", ""
	for _, key := range sortedKeys(table) {
		switch v := table[key].(type) {
		case []any:
			if key == "writable_roots" {
				for _, at := range v {
					files += Format(at) + " = \"write\"\n"
				}
			}
		case bool:
			switch {
			case !v:
			case key == "network_access":
				network = "\n[permissions.mine.network]\nenabled = true\n"
			case key == "exclude_tmpdir_env_var":
				files += quote(access.TmpDir) + " = \"read\"\n"
			case key == "exclude_slash_tmp":
				files += quote(access.SlashTmp) + " = \"read\"\n"
			}
		}
	}
	if files != "" {
		files = "\n[permissions.mine.filesystem]\n" + files
	}
	return defaultPermissionsKey + " = \"mine\"\n\n[permissions.mine]\nextends = " + quote(access.Writes) + "\n" + files + network
}

// allowed are the profiles that may be had by the requirements, by name; nil: any. A name that is not in it is not
// to be had, the ones a later kcodex brings included.
func (s *Stack) allowedProfiles() (map[string]bool, error) {
	var allowed map[string]bool
	for _, l := range s.Requirements.Layers {
		v, ok := l.Values[allowedProfilesKey]
		if !ok {
			continue
		}
		table, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("requirements: %s: %s is a table: a name = true for each", l.at([]string{allowedProfilesKey}), allowedProfilesKey)
		}
		if allowed == nil {
			allowed = map[string]bool{}
		}
		for name, v := range table {
			on, ok := v.(bool)
			if !ok {
				path := []string{allowedProfilesKey, name}
				return nil, fmt.Errorf("requirements: %s: %s = %s: it is true or false", l.at(path), KeyPath(path), Format(v))
			}
			allowed[name] = on
		}
	}
	return allowed, nil
}

// yes are the names in allowed that may be had, sorted.
func yes(allowed map[string]bool) []string {
	names := slices.Sorted(maps.Keys(allowed))
	return slices.DeleteFunc(names, func(name string) bool { return !allowed[name] })
}
