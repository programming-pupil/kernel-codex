package projectroot

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestFind: the nearest folder with a marker, whichever of them it is; a .git
// folder that is no repository does not count.
func TestFind(t *testing.T) {
	top := t.TempDir()
	for _, dir := range []string{"shop/.git", "shop/api/orders", "shop/web/.git", "shop/vendor/lib"} {
		if err := os.MkdirAll(filepath.Join(top, dir), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	for file, text := range map[string]string{"shop/.git/HEAD": "ref: refs/heads/main\n", "shop/vendor/lib/.git": "gitdir: elsewhere\n", "shop/api/go.mod": "module api\n"} {
		if err := os.WriteFile(filepath.Join(top, file), []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		dir     string
		markers []string
		root    string // under top; "": none
		marker  string
	}{
		{"shop/api/orders", []string{".git"}, "shop", ".git"},
		{"shop/api/orders", []string{".git", "go.mod"}, "shop/api", "go.mod"},
		{"shop/web", []string{".git"}, "shop", ".git"}, // its .git holds nothing
		{"shop/vendor/lib", []string{".git"}, "shop/vendor/lib", ".git"},
		{"shop/api/orders", nil, "", ""},
		{"shop/api/orders", []string{"no-such-marker-81"}, "", ""},
	} {
		want := tt.root
		if want != "" {
			want = filepath.Join(top, want)
		}
		if root, marker := Find(filepath.Join(top, tt.dir), tt.markers); root != want || marker != tt.marker {
			t.Errorf("%s by %q: %q, %q; want %q, %q", tt.dir, tt.markers, root, marker, want, tt.marker)
		}
	}
}

func TestDown(t *testing.T) {
	for _, tt := range []struct {
		root, dir string
		want      []string
	}{
		{"/w/shop", "/w/shop/api/orders", []string{"/w/shop", "/w/shop/api", "/w/shop/api/orders"}},
		{"/w/shop", "/w/shop", []string{"/w/shop"}},
		{"/", "/w", []string{"/", "/w"}},
	} {
		if got := Down(tt.root, tt.dir); !slices.Equal(got, tt.want) {
			t.Errorf("Down(%q, %q) = %q", tt.root, tt.dir, got)
		}
	}
}
