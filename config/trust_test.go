package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSaveTrust: the trust goes at the end of the file, which keeps what
// was there byte for byte; Load then trusts the project.
func TestSaveTrust(t *testing.T) {
	r := newRepo(t)
	before := "# my settings\nmodel = \"user\" # the one I like\n[tui]\ntheme = \"dark\""
	r.user(before)
	write(t, r.root, ".kcodex/config.toml", "model = \"project\"\n")
	key := r.load(r.sub).Project.Trust.Key
	if err := SaveTrust(r.userFile, key); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.userFile)
	want := before + "\n\n[projects." + quote(key) + "]\ntrust_level = \"trusted\"\n"
	if string(b) != want {
		t.Errorf("the file is\n%s\nwant\n%s", b, want)
	}
	if v, _ := r.load(r.sub).Values(); v.Model != "project" {
		t.Errorf("model = %s, want project", v.Model)
	}
}

// TestSaveTrustNewFile: no file, no home folder: both are made.
func TestSaveTrustNewFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "home", FileName)
	if err := SaveTrust(file, "/src/app"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	if want := "[projects.\"/src/app\"]\ntrust_level = \"trusted\"\n"; string(b) != want {
		t.Errorf("the file is %q, want %q", b, want)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}

// TestSaveTrustCannotAppend: a file that says something of the project
// already, or holds the projects inline, could not take the trust at its
// end. Lesson 21 edits it in place: what it said stays.
func TestSaveTrustCannotAppend(t *testing.T) {
	for before, after := range map[string]string{
		"[projects.\"/src/app\"]\nnote = \"mine\"\n":                      "[projects.\"/src/app\"]\nnote = \"mine\"\ntrust_level = \"trusted\"\n",
		"projects = { \"/src/other\" = { trust_level = \"trusted\" } }\n": "projects = {\"/src/app\" = {trust_level = \"trusted\"}, \"/src/other\" = {trust_level = \"trusted\"}}\n",
	} {
		file := write(t, t.TempDir(), FileName, before)
		if err := SaveTrust(file, "/src/app"); err != nil {
			t.Errorf("%q: err = %v", before, err)
		}
		if b, _ := os.ReadFile(file); string(b) != after {
			t.Errorf("the file changed to %q, want %q", b, after)
		}
	}
}
