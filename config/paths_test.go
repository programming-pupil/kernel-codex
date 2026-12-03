package config

import (
	"path/filepath"
	"testing"
)

// TestPaths: a relative path is relative to the folder of the file that
// set it, whichever folder kcodex runs in: the user's file, a project's
// .kcodex folder, the command line's working directory; ~ is the home
// folder; an absolute path stays as it is.
func TestPaths(t *testing.T) {
	r := newRepo(t)
	t.Setenv("HOME", filepath.Join(filepath.Dir(r.home), "me"))
	catalog := func(s *Stack) string {
		t.Helper()
		v, err := s.Values()
		if err != nil {
			t.Fatal(err)
		}
		return v.ModelCatalogJSON
	}

	r.user("model_catalog_json = \"catalogs/mine.json\"\n")
	if got, want := catalog(r.load(r.sub)), filepath.Join(r.home, "catalogs/mine.json"); got != want {
		t.Errorf("from the user's file: %s, want %s", got, want)
	}

	r.user("model_catalog_json = \"~/mine.json\"\n")
	if got, want := catalog(r.load(r.sub)), filepath.Join(filepath.Dir(r.home), "me", "mine.json"); got != want {
		t.Errorf("~: %s, want %s", got, want)
	}

	r.user("model_catalog_json = \"/etc/kcodex/models.json\"\n")
	if got := catalog(r.load(r.sub)); got != "/etc/kcodex/models.json" {
		t.Errorf("absolute: %s", got)
	}

	// A project's file, trusted: relative to its .kcodex folder.
	r.user("[projects.%ROOT%]\ntrust_level = \"trusted\"\n")
	write(t, filepath.Join(r.root, ".kcodex"), FileName, "model_catalog_json = \"models.json\"\n")
	s := r.load(r.sub)
	if got, want := catalog(s), filepath.Join(s.Origins()["model_catalog_json"].Path, "models.json"); got != want || s.Origins()["model_catalog_json"].Kind != Project {
		t.Errorf("from the project: %s, want %s", got, want)
	}

	// The command line: relative to the working directory, over the
	// project's.
	ov, _ := ParseOverride("model_catalog_json=here.json")
	if got, want := catalog(r.load(r.sub, ov)), filepath.Join(r.sub, "here.json"); got != want {
		t.Errorf("from -c: %s, want %s", got, want)
	}

	// The layers hold what the files say: only Values resolves.
	if v := s.Origins()["model_catalog_json"].Values["model_catalog_json"]; v != "models.json" {
		t.Errorf("the project's layer says %v", v)
	}
}

// TestModelKeys: the keys that change a model's entry are read, as
// numbers.
func TestModelKeys(t *testing.T) {
	r := newRepo(t)
	r.user("model_context_window = 128000\nmodel_auto_compact_token_limit = 100000\ntool_output_token_limit = 2500\n")
	v, err := r.load("").Values()
	if err != nil {
		t.Fatal(err)
	}
	if v.ModelContextWindow != 128_000 || v.ModelAutoCompactTokenLimit != 100_000 || v.ToolOutputTokenLimit != 2500 {
		t.Errorf("%d, %d, %d", v.ModelContextWindow, v.ModelAutoCompactTokenLimit, v.ToolOutputTokenLimit)
	}
	r.user("model_context_window = \"big\"\n")
	if _, err := r.load("").Values(); err == nil {
		t.Error("a string for a window: no error")
	}
	if u := r.load("").Unknown(); len(u) != 0 {
		t.Errorf("unknown keys: %v", u)
	}
}
