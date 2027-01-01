package readonly

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// in is path, as a program that runs in dir finds it. Not filepath.Join: that
// takes link/.. away, and where that leads is for the link to say.
func in(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return dir + string(filepath.Separator) + path
}

// reach says why path, one of k to something that runs in dir, has to be asked about:
// it is not in one of the roots once links are followed, or its name says that what is
// in it is a secret. "": it may be read.
func (j *judge) reach(dir, path string, k kind) string {
	if path == "" {
		return "a file without a name"
	}
	if path == os.DevNull {
		return ""
	}
	real, err := follow(in(dir, path))
	if err != nil {
		return path + ": it is not to be seen where that is"
	}
	if !j.inside(real) {
		if real != filepath.Clean(path) {
			j.told = path + " leads outside the working directory" // who made a link wrote where it leads
			return path + " is " + real + ", outside the working directory"
		}
		return path + " is outside the working directory"
	}
	if k != aFile && k != aTree {
		return ""
	}
	for _, p := range []string{path, real} {
		if s := Secret(p); s != "" {
			return s + ": a name for secrets"
		}
	}
	if fi, err := os.Stat(real); err == nil && !fi.Mode().IsRegular() && (k == aFile || !fi.IsDir()) {
		if fi.IsDir() {
			return path + " is a directory"
		}
		return path + " is no file"
	}
	return ""
}

// inside says whether path, with no link in it, is in one of the roots.
func (j *judge) inside(path string) bool {
	return slices.ContainsFunc(j.Roots, func(root string) bool {
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real
		}
		rel, err := filepath.Rel(root, path)
		return err == nil && filepath.IsLocal(rel)
	})
}

// follow is where path is, links followed to the end. What is not there is where it
// would be.
func follow(path string) (string, error) {
	rest := ""
	for {
		real, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(real, rest), nil
		}
		if fi, lerr := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) || lerr == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return "", err // a link to nowhere: a name in another place
		}
		i := strings.LastIndexByte(path, filepath.Separator)
		if i < 0 || path[i+1:] == ".." {
			return "", err
		}
		path, rest = path[:max(i, 1)], filepath.Join(path[i+1:], rest)
	}
}

// secrets are names of files that hold keys, and secretDirs of directories: what is in .git
// says where the repository comes from, and often with which token. They are the ones
// written here; there are others. A file that says what an .env is to look like has none. Who
// reads one by its name is asked about it; a search that comes by one is not stopped here:
// rg leaves out what begins with a dot, unless an .ignore in the project says !.env, and
// what no model is to read at all, the permissions say (Lesson 117).
var (
	secrets = []string{".env", ".env.*", ".envrc", "*.pem", "*.key", "*.p12", "*.pfx", "*.jks", "*.keystore", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519",
		".netrc", "_netrc", ".npmrc", ".pypirc", ".pgpass", ".my.cnf", ".git-credentials", ".htpasswd", "*credentials.json", ".vault-token", "*.tfstate", "*.tfstate.*",
		".bash_history", ".zsh_history", ".python_history", ".psql_history", ".mysql_history"}
	secretDirs = []string{".git", ".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker"}
	examples   = []string{".env.example", ".env.sample", ".env.template", ".env.dist", ".env.defaults"}
)

// Secret is the name in p that says that it is one; "": none does.
func Secret(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for _, part := range parts {
		if slices.Contains(secretDirs, strings.ToLower(part)) {
			return part
		}
	}
	base := strings.ToLower(parts[len(parts)-1]) // macOS has one file for .env and .ENV
	if slices.Contains(examples, base) {
		return ""
	}
	if slices.ContainsFunc(secrets, func(s string) bool { ok, _ := path.Match(s, base); return ok }) {
		return parts[len(parts)-1]
	}
	return ""
}

// hidden are names that rg leaves out, and that are not to be read: what a pattern with a *
// is tried on.
var hidden = func() []string {
	names := slices.Clone(secretDirs)
	for _, s := range secrets {
		if s == ".env.*" {
			for _, of := range strings.Fields("local production prod development dev staging stage test ci backup bak old") {
				names = append(names, ".env."+of)
			}
		} else if s[0] == '.' {
			names = append(names, s)
		}
	}
	return names
}()

// secretGlob is what g, a pattern of rg's, may have it read of secrets: rg leaves out what
// begins with a dot, but not if a pattern fits it, and one may let it into .aws and the next
// take credentials there. So a pattern is asked about if any name in it may begin with a
// dot, whatever comes then. * may too, and is tried on hidden: *.go fits none of those.
func secretGlob(g string) string {
	if strings.HasPrefix(g, "!") {
		return "" // it leaves out more
	}
	for _, g := range braces(strings.ToLower(g)) {
		names := strings.FieldsFunc(g, func(r rune) bool { return r == '/' })
		for i, name := range names {
			switch {
			case strings.ContainsRune(`.[?\`, rune(name[0])):
				return "names with a dot in front"
			case name[0] != '*' || i < len(names)-1: // **/x.go is no .aws, and rg goes into none for it
			case strings.Contains(name, "["): // path.Match has no [!a], and names are in small letters here
				return "names with a dot in front"
			default:
				for _, s := range hidden {
					if ok, err := path.Match(name, s); ok || err != nil {
						return s
					}
				}
			}
		}
	}
	return ""
}

// braces are the patterns that one with {a,b} in it is.
func braces(g string) []string {
	before, rest, ok := strings.Cut(g, "{")
	in, after, closed := strings.Cut(rest, "}")
	if !ok {
		return []string{g}
	}
	if !closed || strings.Contains(in, "{") {
		return []string{"*"} // whatever it is
	}
	var all []string
	for _, a := range strings.Split(in, ",") {
		all = append(all, braces(before+a+after)...)
	}
	return all
}
