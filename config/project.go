package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/internal/projectroot"
)

// ProjectDir is the name of a project's config folder: a .kcodex/ in any
// folder from the project root down to the working directory. Codex's is
// .codex/.
const ProjectDir = ".kcodex"

// ProjectInfo is what Load found out about the project the working
// directory is in.
type ProjectInfo struct {
	// Root is the project's root: the nearest folder, from the working
	// directory up, that holds one of the root markers; the working
	// directory itself if none does.
	Root string
	// Marker is the marker found in Root; "" if none was.
	Marker string
	// Trust is what the user said of the working directory.
	Trust Trust

	// What the config says without the project's own files: they say neither
	// what marks a root nor whom to trust.
	markers  []string
	projects map[string]ProjectConfig
}

// Has says whether dir is in the project, and not in one of its own inside of it. dir may be gone: then
// it is where the nearest folder above it is that is there. Lesson 117.
func (p ProjectInfo) Has(dir string) bool {
	if p.Root == "" || dir == "" {
		return false
	}
	at := filepath.Clean(dir)
	for {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			at = real
			break
		}
		up := filepath.Dir(at)
		if up == at {
			return false
		}
		at = up
	}
	if root, _ := projectroot.Find(at, p.markers); root != "" {
		at = root
	} else if at != realOr(dir) { // there was nothing to say where a project began: each folder is one
		return false
	}
	return at == realOr(p.Root)
}

// Trust is what the user's config says of a folder.
type Trust struct {
	// Level is "trusted", "untrusted", or "" if the config says nothing.
	Level string
	// Key is the projects key the level was found under; if none was,
	// the key that would trust the project: its root's real path.
	Key string
	// By is the layer that said Level: nil if none did. Lesson 20: it may
	// be the admin's managed file, which the user cannot change.
	By *Layer
}

// denied are the keys a project's config may not set, trusted or not: a
// project comes from someone else's repository, and must not get to say
// where the user's key goes, or which commands run on the user's machine.
// They are dropped, with a warning. kcodex reads openai_base_url,
// model_provider and model_providers (Lesson 26), so far; the others are
// Codex's (PROJECT_LOCAL_CONFIG_DENYLIST in config/src/loader/mod.rs),
// kept out before kcodex has them.
var denied = []string{
	"openai_base_url",
	"chatgpt_base_url",
	"apps_mcp_product_sku",
	"responses_api_metadata",
	"model_provider",
	"model_providers",
	"notify",
	"profile",
	"profiles",
	"experimental_realtime_webrtc_call_base_url",
	"experimental_realtime_ws_base_url",
	"otel",
	"ui_plugins", // kcodex's own: programs that run as the user (Lesson 75)
}

// loadProject finds the project cwd is in and reads its layers: one for
// each .kcodex folder from the root down to cwd, the nearest to cwd last,
// so that it wins. v is the configuration without the project layers: what
// marks a root and which projects the user trusts are read from it, never
// from a project's own files, so that a project can neither move its root
// nor trust itself. A layer of a project the user does not trust is read
// all the same, and disabled, with the reason.
//
// origins say which layer set each key of v: what a trust level says is
// told apart by who said it.
func loadProject(cwd, home, userFile string, v Values, origins map[string]*Layer, strict bool) (ProjectInfo, []Layer, []string, error) {
	cwd, err := filepath.Abs(cwd)
	if err != nil {
		return ProjectInfo{}, nil, nil, err
	}
	p := ProjectInfo{markers: v.ProjectRootMarkers, projects: v.Projects}
	p.Root, p.Marker = projectroot.Find(cwd, v.ProjectRootMarkers)
	if p.Root == "" {
		p.Root = cwd
	}
	trust := func(dir string) Trust {
		t := trustOf(v.Projects, dir, p.Root)
		if t.Level != "" {
			t.By = origins[KeyPath([]string{"projects", t.Key, "trust_level"})]
		}
		return t
	}
	p.Trust = trust(cwd)

	var layers []Layer
	var warnings []string
	realHome := realOr(home)
	for _, dir := range projectroot.Down(p.Root, cwd) {
		folder := filepath.Join(dir, ProjectDir)
		if fi, err := os.Stat(folder); err != nil || !fi.IsDir() {
			continue
		}
		if realOr(folder) == realHome {
			continue // the kcodex home is the user layer, not a project's
		}
		reason := disabledReason(trust(dir), userFile)
		l := Layer{Kind: Project, Path: folder, Values: map[string]any{}, Disabled: reason}
		file := filepath.Join(folder, FileName)
		b, err := os.ReadFile(file)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			l.Missing = true
		case err != nil:
			return ProjectInfo{}, nil, nil, err
		default:
			vals, err := parseFile(file, b)
			if err != nil && reason == "" {
				return ProjectInfo{}, nil, nil, err
			}
			if err == nil {
				// A file of a project not trusted that is not even
				// TOML is no reason to stop: it is not used anyway.
				l.Values, l.raw = vals, b
			}
		}
		if dropped := dropDenied(l.Values); len(dropped) > 0 && reason == "" {
			warnings = append(warnings, fmt.Sprintf(
				"Ignored project config keys in %s: %s. Set them in your user config if you want them.",
				file, strings.Join(dropped, ", ")))
		}
		if strict && reason == "" && !l.Missing {
			// After the keys a project may not set are dropped: those
			// have their own warning.
			if err := checkStrict(file, b, l.Values); err != nil {
				return ProjectInfo{}, nil, nil, err
			}
		}
		if reason == "" {
			if err := l.ownPermissions(); err != nil { // Lesson 119
				return ProjectInfo{}, nil, nil, err
			}
		}
		layers = append(layers, l)
	}
	return p, layers, warnings, nil
}

// trustOf looks up what projects says of dir: under dir itself, then
// under the project's root, each by its real path first, then as written.
// So trusting a project's root trusts every folder in it.
func trustOf(projects map[string]ProjectConfig, dir, root string) Trust {
	for _, d := range []string{dir, root} {
		for _, key := range []string{realOr(d), d} {
			if p, ok := projects[key]; ok && p.TrustLevel != "" {
				return Trust{Level: p.TrustLevel, Key: key}
			}
		}
	}
	return Trust{Key: realOr(root)}
}

// disabledReason says why a layer under t is disabled; "" if it is not.
func disabledReason(t Trust, userFile string) string {
	switch t.Level {
	case "trusted":
		return ""
	case "untrusted":
		if t.By != nil && t.By.Kind == Managed {
			return t.Key + " is marked as untrusted by " + t.By.Name() + ", which only an admin can change."
		}
		return t.Key + " is marked as untrusted. To load project config, change its trust_level in your config."
	}
	return "To load project config, add " + t.Key + " as a trusted project in " + userFile + "."
}

// dropDenied takes the denied keys out of a project's values, and says
// which it took.
func dropDenied(v map[string]any) []string {
	var out []string
	for _, k := range denied {
		if _, ok := v[k]; ok {
			delete(v, k)
			out = append(out, k)
		}
	}
	return out
}

// realOr is path's real path, or path, cleaned, if it has none.
func realOr(path string) string {
	if r, err := realPath(path); err == nil {
		return r
	}
	return filepath.Clean(path)
}
