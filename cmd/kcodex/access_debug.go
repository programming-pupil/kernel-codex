package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/door"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Lesson 118: kcodex debug access shows what a table of permissions comes to, here: each line with what it is
// about, and for each path whether it may be read and written, and which line says so. A table is easy to
// write and hard to read: whether the line one has added does what one meant, nobody sees by looking at it.

const debugAccessUsage = `Usage: kcodex debug access [-f FILE] [-p profile] [-c key=value]... [-strict-config] [PATH]...

What may be read and written here, and which line of the table says so. FILE is
a profile, as it stands below [permissions.<name>] in a config file:

  [filesystem]
  ":root" = "read"
  [filesystem.":workspace_roots"]
  "." = "write"
  "docs" = "read"
  "config/secrets.yaml" = "deny"
  "**/*.env" = "deny"

Without -f it is the profile a session has that was given none. Nothing is
opened but FILE, and what has to be looked at to tell which file a path is.
`

func runDebugAccess(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug access", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugAccessUsage) }
	var c configFlags
	c.add(fs)
	file := fs.String("f", "", "the file with the profile")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	p, notes := access.Default(), []string(nil)
	_, cfg, err := loadConfig(c, stderr)
	if err == nil && *file != "" {
		p, notes, err = profileIn(*file)
	}
	for _, n := range notes {
		fmt.Fprintln(stderr, "kcodex: warning:", n)
	}
	var dir, home string
	if err == nil {
		dir, err = os.Getwd()
	}
	if err == nil {
		home, err = config.Home(os.Getenv("KCODEX_HOME"))
	}
	var d *door.Door
	all := permissionsOf(p, cfg)
	at := all.Setting(dir, filepath.Join(home, spill.SubDir))
	if err == nil {
		d, err = door.New(p, at)
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	printTable(stdout, d, at)
	for i, path := range fs.Args() {
		if i == 0 {
			fmt.Fprintln(stdout)
		}
		printAccess(stdout, d, at, path)
	}
	return 0
}

// permissionsOf is p for whoever runs kcodex, here.
func permissionsOf(p access.Profile, cfg config.Values) *door.Permissions {
	home, _ := os.UserHomeDir() // without one, a line about ~ is an error
	return &door.Permissions{Profile: p, RootMarkers: cfg.ProjectRootMarkers, Home: home, Tmp: os.Getenv("TMPDIR")}
}

// holdBack gives ac the profile that holds if nobody has chosen one, unless everything is let: -yolo.
func holdBack(ac *kc.Config, cfg config.Values, yolo bool) {
	if !yolo {
		ac.Permissions = permissionsOf(access.Default(), cfg)
	}
}

// profileIn is the profile in the file at path.
func profileIn(path string) (access.Profile, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return access.Profile{}, nil, err
	}
	var table map[string]any
	if err := toml.Unmarshal(b, &table); err != nil {
		return access.Profile{}, nil, fmt.Errorf("%s: %w", path, err)
	}
	p, notes, err := access.ReadProfile(strings.TrimSuffix(filepath.Base(path), ".toml"), table)
	if err != nil {
		err = fmt.Errorf("%s: %w", path, err)
	}
	return p, notes, err
}

func printTable(w io.Writer, d *door.Door, at door.Setting) {
	p := d.Profile()
	fmt.Fprintf(w, "permissions %s\n", approval.Show(cmp.Or(p.Name, "without a name")))
	if !p.Holds() {
		fmt.Fprintf(w, "  %s: nothing is held back\n", p.Kind)
		return
	}
	table := d.Table()
	width := 0
	for _, l := range p.Files {
		width = max(width, len(l.Where()))
	}
	for _, l := range p.Files {
		var places []string
		for _, e := range table {
			if e.Line == l && e.Kept == "" {
				s := approval.Show(e.Place.Path)
				switch {
				case e.Glob != nil:
					s += ", whatever fits below it"
				case !e.There():
					s += ", which is not there yet"
				}
				places = append(places, s)
			}
		}
		if places == nil {
			places = []string{"nothing here"}
		}
		fmt.Fprintf(w, "  %-*s  %-5s  %s\n", width, approval.Show(l.Where()), l.Mode, strings.Join(places, "; "))
	}
	fmt.Fprintf(w, "  in what may be written, these may only be read, there or not: %s\n", strings.Join(access.Kept, " "))
	for _, e := range table {
		if e.Kept != "" {
			fmt.Fprintf(w, "  and so is %s, where %s leads\n", approval.Show(e.Place.Path), e.Kept)
		}
	}
	for _, o := range access.Opens(table) {
		fmt.Fprintf(w, "  note: %q opens a part of what %q shuts\n", approval.Show(o[1].String()), approval.Show(o[0].String()))
	}
	if at.Project != "" && at.Project != at.Roots[0] {
		fmt.Fprintf(w, "  what is denied below %s is denied below the project's root as well: %s\n", access.Workspace, approval.Show(at.Project))
	}
}

// printAccess says what may be done with path: on the first line in a few words, then by which line.
func printAccess(w io.Writer, d *door.Door, at door.Setting, path string) {
	full := path
	if !filepath.IsAbs(path) {
		full = at.Roots[0] + string(filepath.Separator) + path // not filepath.Join: link/.. is for the link to say
	}
	words := map[bool]string{true: "yes", false: "no"}
	read, write := d.Ask(full, access.Read), d.Ask(full, access.Write)
	writes := words[write.OK]
	if !write.OK && !write.Final() {
		writes = "only if you agree"
	}
	fmt.Fprintf(w, "%s\n  read %s, write %s", approval.Show(path), words[read.OK], writes)
	v := write
	if !read.OK {
		v = read
	}
	switch {
	case v.Lost != "":
		fmt.Fprintf(w, ": nobody can tell where it leads (%s)\n", v.Lost)
		return
	case v.Nothing && !read.OK:
		fmt.Fprint(w, ": no line is about it")
	case v.Nothing:
		fmt.Fprint(w, ": kcodex keeps there what it has saved for the model")
	case v.Kept != "":
		fmt.Fprintf(w, ": %s, but for %s", approval.Show(v.Line.String()), v.Kept)
	case v.Names > 1:
		fmt.Fprintf(w, ": %s, but it is one file with %d names", approval.Show(v.Line.String()), v.Names)
	default:
		fmt.Fprintf(w, ": %s", approval.Show(v.Line.String()))
	}
	fmt.Fprintln(w)
	if real := whereis.Real(filepath.Clean(at.Roots[0])); v.Path != filepath.Clean(full) {
		if rel, err := filepath.Rel(real, v.Path); err == nil && filepath.IsLocal(rel) {
			if rel != filepath.Clean(path) {
				fmt.Fprintf(w, "  it is %s\n", approval.Show(rel))
			}
		} else {
			fmt.Fprintf(w, "  it is %s\n", approval.Show(v.Path))
		}
	}
	if info, err := os.Stat(full); err == nil && info.IsDir() && read.OK {
		if h := d.Inside(full); h != nil {
			what := "more files than anybody looks at, and maybe one that is not to be read"
			if h.Path != "" {
				what = approval.Show(h.Path) + ", which is not to be read"
			}
			fmt.Fprintf(w, "  in it is %s: %s\n", what, approval.Show(h.Line.String()))
		}
	}
}
