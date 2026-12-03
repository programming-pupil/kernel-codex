package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// managed writes the admin's managed_config.toml for r, next to its system
// file; %ROOT% stands for the root's real path, as a TOML string.
func (r *repo) managed(text string) string {
	r.t.Helper()
	return write(r.t, filepath.Dir(r.system), ManagedName, strings.ReplaceAll(text, "%ROOT%", quote(realOr(r.root))))
}

// TestManagedOnTop: the managed file is the highest layer, above the
// command line: what it sets, no -c changes. No file, no layer.
func TestManagedOnTop(t *testing.T) {
	r := newRepo(t)
	r.user("model = \"gpt-6.2-sol\"\nmodel_reasoning_effort = \"high\"\n")
	if s := r.load(r.sub); s.Layers[len(s.Layers)-1].Kind != Flags {
		t.Fatalf("no managed file: the top layer is %s, want flags", s.Layers[len(s.Layers)-1].Kind)
	}
	file := r.managed("model = \"gpt-6-mini\"\n")
	s := r.load(r.sub, Override{Path: []string{"model"}, Value: "gpt-6.2-astra"})
	top := s.Layers[len(s.Layers)-1]
	if top.Kind != Managed || top.Path != file {
		t.Fatalf("top layer = %s %s, want managed %s", top.Kind, top.Path, file)
	}
	v, err := s.Values()
	if err != nil {
		t.Fatal(err)
	}
	if v.Model != "gpt-6-mini" || v.ReasoningEffort != "high" {
		t.Errorf("model %s, effort %s; want the managed model, the user's effort", v.Model, v.ReasoningEffort)
	}
	if l := s.Origins()["model"]; l.Kind != Managed {
		t.Errorf("model comes from %s, want managed", l.Kind)
	}
}

// TestManagedDecidesTrust: the managed file takes part in finding the
// project and its trust, on top of the command line: an admin may trust
// a project for everyone, or not trust it, whatever the user says. The
// reason a layer is left out then says who decided.
func TestManagedDecidesTrust(t *testing.T) {
	r := newRepo(t)
	write(t, r.root, ".kcodex/config.toml", "model = \"gpt-6.2-sol\"\n")

	r.managed("[projects.%ROOT%]\ntrust_level = \"trusted\"\n")
	if s := r.load(r.sub); s.Project.Trust.Level != "trusted" || s.Project.Trust.By.Kind != Managed {
		t.Errorf("managed trusts it: trust %+v", s.Project.Trust)
	}

	file := r.managed("[projects.%ROOT%]\ntrust_level = \"untrusted\"\n")
	r.user("[projects.%ROOT%]\ntrust_level = \"trusted\"\n")
	s := r.load(r.sub, Override{Path: []string{"projects", realOr(r.root), "trust_level"}, Value: "trusted"})
	var project *Layer
	for i := range s.Layers {
		if s.Layers[i].Kind == Project {
			project = &s.Layers[i]
		}
	}
	want := realOr(r.root) + " is marked as untrusted by managed " + file + ", which only an admin can change."
	if project == nil || project.Disabled != want {
		t.Errorf("project layer = %+v, want it disabled: %s", project, want)
	}

	// Its root markers find the root too: with none, the root is cwd.
	r.managed("project_root_markers = []\n")
	if s := r.load(r.sub); s.Project.Root != r.sub {
		t.Errorf("root = %s, want %s", s.Project.Root, r.sub)
	}
}

// TestManagedStrict: the managed file is checked as the others are.
func TestManagedStrict(t *testing.T) {
	r := newRepo(t)
	file := r.managed("efort = \"high\"\n")
	_, err := Load(Options{Home: r.home, SystemFile: r.system, Strict: true})
	if want := file + ":1:1: unknown configuration field `efort`"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}
