package access_test

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
)

// disk is a disk of which these files are there, and the folders they are in. No two of its names are
// one file.
type disk []string

func (d disk) there(path string) bool {
	for _, p := range d {
		if p == path || strings.HasPrefix(p, strings.TrimSuffix(path, "/")+"/") {
			return true
		}
	}
	return path == "/"
}

func (d disk) at(path string) access.Place {
	p := access.Place{Path: path, Steps: []access.Step{{Name: "/", ID: "/"}}}
	if path == "/" {
		return p
	}
	so := ""
	for name := range strings.SplitSeq(path[1:], "/") {
		so += "/" + name
		s := access.Step{Name: name}
		if d.there(so) {
			s.ID = access.ID(so)
		}
		p.Steps = append(p.Steps, s)
	}
	return p
}

// work is where :workspace_roots is, in these tests.
const work = "/work/shop"

// table has the lines, each "path = mode", with their places on d. A path that does not begin with / is
// below work.
func table(t *testing.T, d disk, lines ...string) []access.Entry {
	t.Helper()
	var all []access.Entry
	for _, text := range lines {
		at, mode, _ := strings.Cut(text, " = ")
		in := map[string]any{at: mode}
		if at[0] != '/' && at[0] != ':' {
			in = map[string]any{access.Workspace: map[string]any{at: mode}}
		}
		read, _, err := access.ReadFiles(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range read {
			all = append(all, entry(t, d, l))
		}
	}
	return all
}

func entry(t *testing.T, d disk, l access.Line) access.Entry {
	t.Helper()
	at := map[string]string{access.Root: "/", access.Workspace: work}[l.At]
	if at == "" {
		at = l.At
	}
	sub, g, err := l.Split()
	if err != nil {
		t.Fatal(err)
	}
	if sub != "" {
		at = strings.TrimSuffix(at, "/") + "/" + sub
	}
	return access.Entry{Line: l, Place: d.at(at), Glob: g}
}

// mode is what may be done with what is at path: the answers to both questions in one word.
func mode(table []access.Entry, p access.Place) access.Mode {
	switch {
	case access.Judge(table, p, access.Write).OK:
		return access.Write
	case access.Judge(table, p, access.Read).OK:
		return access.Read
	}
	return access.Deny
}

// TestCodexCases are the tests of Codex's that judge a path (protocol/src/permissions_tests.rs, v0.172),
// with the line each begins on. What is about how a policy is written down, or sent, or made from an
// older one, is not here; what is about links and about a disk that takes two names for one is where
// there is a disk (package door).
//
// Where kcodex answers another way, and means to, not says why.
func TestCodexCases(t *testing.T) {
	for _, c := range []struct {
		name  string
		lines []string
		want  map[string]access.Mode
		not   string
	}{
		{name: "1318 resolve_access_for_local_path_with_cwd_uses_most_specific_entry",
			lines: []string{". = write", "docs = read", "docs/private = deny", "docs/private/public = write"},
			want: map[string]access.Mode{"": "write", "docs": "read", "docs/private": "deny", "docs/private/public": "write",
				"docs/private/public/a.md": "write", "docs/private/b.md": "deny", "docs/c.md": "read"}},
		{name: "1521 root_deny_does_not_materialize_as_unreadable_root",
			lines: []string{":root = deny", "docs = read"},
			want:  map[string]access.Mode{"docs": "read", "": "deny", "src": "deny"}},
		{name: "1557 duplicate_root_deny_prevents_full_disk_write_access",
			lines: []string{":root = write", "/ = deny"},
			want:  map[string]access.Mode{"/": "deny", "docs": "deny"}},
		{name: "1587 same_specificity_write_override_keeps_full_disk_write_access",
			lines: []string{":root = write", "docs = read", "./docs = write"},
			want:  map[string]access.Mode{"docs": "write", "": "write"}},
		{name: "1489 root_write_with_read_only_child_is_not_full_disk_write",
			lines: []string{":root = write", "docs = read"},
			want:  map[string]access.Mode{"docs": "read", "docs/a.md": "read", "src": "write"}},
		{name: "1637 with_additional_writable_roots_skips_existing_effective_access",
			lines: []string{". = write", "./. = write"},
			want:  map[string]access.Mode{"": "write"}},
		{name: "776 writable_roots_skip_default_metadata_when_explicit_user_rule_exists",
			lines: []string{". = write", ".codex = write", ".aws = write"},
			want:  map[string]access.Mode{".codex/config.toml": "write", ".aws/config.toml": "write", ".git/config": "read"}},
		{name: "828 filesystem_policy_blocks_protected_metadata_path_writes_by_default",
			lines: []string{"/work/shop = write"},
			want:  map[string]access.Mode{".git/config": "read", ".agents/config": "read", ".codex/config.toml": "read", ".aws/config": "read", "src": "write"}},
		{name: "1784 workspace_write_with_extra_root_protects_metadata",
			lines: []string{":root = read", ". = write", "/extra = write"},
			want:  map[string]access.Mode{"/extra/.git": "read", "/extra/.git/config": "read", "/extra/a": "write", "/other": "read"}},
		{name: "1947 exact_path_and_descendants_are_denied",
			lines: []string{":root = read", "denied = deny"},
			want:  map[string]access.Mode{"denied": "deny", "denied/nested.txt": "deny", "other.txt": "read"}},
		{name: "1990 literal_patterns_and_globs_are_denied",
			lines: []string{":root = read", "private = deny", "**/*.txt = deny"},
			want:  map[string]access.Mode{"private": "deny", "notes.txt": "deny", "notes.md": "read"}},
		{name: "2008 glob_patterns_deny_matching_paths",
			lines: []string{":root = read", "private/secret?.txt = deny"},
			want:  map[string]access.Mode{"private/secret1.txt": "deny", "private/secret\xff.txt": "deny", "private/secret.txt": "read"}},
		{name: "2034 glob_patterns_do_not_cross_path_separators",
			lines: []string{":root = read", "*/file[0-9]?.txt = deny"},
			want: map[string]access.Mode{"app/file42.txt": "deny", "app/nested/file42.txt": "read", "app/file4.txt": "read",
				"app/fileab.txt": "read"}},
		{name: "2056 globstar_patterns_deny_root_and_nested_matches",
			lines: []string{":root = read", "**/*.env = deny"},
			want:  map[string]access.Mode{".env": "deny", "app/.env": "deny", "app/notes.txt": "read"}},
		// permissions/local_aliases_tests.rs, 68: the last lines of it.
		{name: "local_metadata_case_aliases: nested/.GIT/config",
			lines: []string{". = write"},
			want:  map[string]access.Mode{".GIT/config": "read", ".CoDeX/config.toml": "read", "nested/.GIT/config": "read"},
			not:   "Codex keeps .git right below the folder that may be written; one further down has hooks as well"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := disk{work + "/docs/private/public/a.md", work + "/src", "/extra/.git/config", work + "/denied/nested.txt", work + "/private"}
			entries := table(t, d, c.lines...)
			for path, want := range c.want {
				at := path
				if !strings.HasPrefix(path, "/") {
					at = strings.TrimSuffix(work+"/"+path, "/")
				}
				if got := mode(entries, d.at(at)); got != want {
					t.Errorf("%q: %s, want %s", path, got, want)
				}
			}
		})
	}
}
