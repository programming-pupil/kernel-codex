package provenance

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// usual says whether a command runs the project's tests, or builds it, and nothing besides:
// make test, go vet ./..., npm run lint. The user says "run the tests", the model finds in
// the Makefile how that is done here, and so it is always in something it read, and never in
// what they said. In a whole run of gpt-6-luna, which put right what a customer had
// reported, two of two commands the user was asked about were such ones: who is told
// of that each time stops reading. What they start is in the project's files; that is why
// they are asked.
//
// It goes by what it knows: with any other word in it, or flag, the command is one to be told
// of, make deploy, say, or go test -exec ./x.sh.
func (f *finder) usual(args []string) bool {
	if len(args) == 0 {
		return false
	}
	program, args := args[0], slices.DeleteFunc(slices.Clone(args[1:]), flags.MatchString)
	paths := false
	switch program {
	case "make", "just":
	case "npm", "pnpm", "yarn":
		if len(args) > 1 && args[0] == "run" {
			args = args[1:]
		}
	case "go", "cargo":
		paths = true
	case "python", "python3":
		if len(args) < 2 || args[0] != "-m" || args[1] != "pytest" {
			return false
		}
		return f.inProject(args[2:])
	case "pytest":
		return f.inProject(args)
	default:
		return false
	}
	return len(args) > 0 && slices.Contains(jobs, args[0]) && (len(args) == 1 || paths && f.inProject(args[1:]))
}

var (
	jobs  = []string{"test", "tests", "check", "build", "lint", "fmt", "format", "vet", "clippy", "typecheck"}
	flags = regexp.MustCompile(`^(-q|-v|-vv|-x|-s|-j[0-9]*|-race|-short|-count=1|--silent)$`)
)

// inProject says whether args are files and directories of the project, that are there.
func (f *finder) inProject(args []string) bool {
	return !slices.ContainsFunc(args, func(a string) bool {
		if a == "./..." {
			return false
		}
		_, err := os.Lstat(filepath.Join(f.dir, a))
		return err != nil || !filepath.IsLocal(a) || a[0] == '-'
	})
}

// How much is read to say which file it was: so many files that a command names, each so long.
const mostFiles, mostBytes = 20, 1 << 20

// fileOf is the first file named in the command call that says p, as it is now; "" if none
// does. A model likes to read six files with one command, and which of them it was, the
// command does not say.
func (f *finder) fileOf(call string, p piece) string {
	left := mostFiles
	for _, c := range roughly(call) {
		for _, a := range c.Args[1:] {
			if left == 0 {
				return ""
			}
			path := filepath.Join(f.dir, a)
			if fi, err := os.Stat(path); f.dir == "" || !filepath.IsLocal(a) || err != nil || !fi.Mode().IsRegular() {
				continue
			}
			left--
			if s := (said{text: plain(start(path))}); s.has(p) {
				return a
			}
		}
	}
	return ""
}

// start is the text of the file path, or as much of it as is looked at; "" if it cannot be read.
func start(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	b, _ := io.ReadAll(io.LimitReader(file, mostBytes))
	return string(b)
}
