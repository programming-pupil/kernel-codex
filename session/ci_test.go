package session

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestCIRunsAll: the CI has package session run in two goes, and the others in a third (Lesson
// 116). Each test of session is in one of the two, and not in both, and each package is in one
// of the parts: nothing is left out because nobody noticed.
func TestCIRunsAll(t *testing.T) {
	b, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var goes [][2]string // flag, pattern
	var others []*regexp.Regexp
	alike := map[string]bool{}
	for line := range strings.Lines(string(b)) {
		cmd, ok := strings.CutPrefix(strings.TrimSpace(line), "run: go test ")
		if !ok {
			continue
		}
		if m := regexp.MustCompile(`^(.*) -(run|skip) (\S+) \./session$`).FindStringSubmatch(cmd); m != nil {
			alike[m[1]] = true
			goes = append(goes, [2]string{m[2], m[3]})
		} else if m := regexp.MustCompile(`^(.*) \$\(go list \./\.\.\. \| grep -v '([^']+)'\)$`).FindStringSubmatch(cmd); m != nil {
			alike[m[1]] = true
			others = append(others, regexp.MustCompile(m[2]))
		} else {
			t.Errorf("what does this run? go test %s", cmd)
		}
	}
	if len(goes) != 2 || len(others) != 1 || len(alike) != 1 {
		t.Fatalf("session in %v, the others but for %v, with %v: want two goes, one part, and the same flags", goes, others, alike)
	}

	// As package testing does: -run and -skip look for the pattern anywhere in the name.
	for _, name := range testNames(t) {
		n := 0
		for _, g := range goes {
			if regexp.MustCompile(g[1]).MatchString(name) == (g[0] == "run") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s runs %d times", name, n)
		}
	}

	root := os.DirFS("..")
	out := 0
	err = fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if name := d.Name(); p != "." && (strings.HasPrefix(name, ".") || name == "testdata") {
			return fs.SkipDir
		}
		if tests, _ := fs.Glob(root, path.Join(p, "*_test.go")); len(tests) > 0 && others[0].MatchString(path.Join("github.com/programming-pupil/kernel-codex", p)) {
			out++
			if p != "session" {
				t.Errorf("%s runs in no part", p)
			}
		}
		return nil
	})
	if err != nil || out != 1 {
		t.Errorf("%d packages are left out of the others, %v: want session", out, err)
	}
}

// testNames are all that go test may run of this package: tests, examples and fuzz tests.
func testNames(t *testing.T) (names []string) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && regexp.MustCompile(`^(Test|Example|Fuzz)([^a-z]|$)`).MatchString(fn.Name.Name) && fn.Name.Name != "TestMain" {
				names = append(names, fn.Name.Name)
			}
		}
	}
	walks := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !strings.Contains(n, "Walk") })
	if len(walks) < 5 || len(names) < 10*len(walks) {
		t.Errorf("%d tests, %d of them walks: this looks at the wrong files", len(names), len(walks))
	}
	return names
}
