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
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Lesson 118: kcodex debug access shows what a table of permissions comes to, here: each line with what it is
// about, and for each path whether it may be read and written, and which line says so. A table is easy to
// write and hard to read: whether the line one has added does what one meant, nobody sees by looking at it.

const debugAccessUsage = `Usage: kcodex debug access [-list | -f FILE] [-permission-profile NAME] [-p profile] [-c key=value]... [-strict-config] [PATH]...

What may be read and written here, and which line of which table says so: the
profile that default_permissions names in your config, or -permission-profile,
or :workspace, if nothing does. Where a line comes from a file, the file is
named, and the line in it. What a project you trust takes away from that, or an
admin, is a table of its own below: only what all of them let is let. -list says
which profiles there are, and which of them are not to be had.

FILE is a profile by itself, as it stands below [permissions.<name>] in a config
file, to try out:

  [filesystem]
  ":root" = "read"
  [filesystem.":workspace_roots"]
  "." = "write"
  "docs" = "read"
  "config/secrets.yaml" = "deny"
  "**/*.env" = "deny"

Nothing is opened but these files, and what has to be looked at to tell which
file a path is.
`

func runDebugAccess(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug access", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugAccessUsage) }
	var c configFlags
	c.add(fs)
	file := fs.String("f", "", "the file with the profile")
	list := fs.Bool("list", false, "the profiles there are")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *list && (*file != "" || fs.NArg() > 0) {
		fmt.Fprintln(stderr, "kcodex: debug access: -list goes alone")
		return 2
	}
	stack, cfg, err := loadConfig(c, stderr)
	var h *heldHere
	if err == nil {
		h, err = permissionsHere(stack, cfg, *file, nil, stderr)
	}
	if err == nil && *list {
		printProfiles(stdout, h.all.List(), h.p.InForce())
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	printTable(stdout, h)
	for i, path := range fs.Args() {
		if i == 0 {
			fmt.Fprintln(stdout)
		}
		printAccess(stdout, h.door, h.at, path)
	}
	return 0
}

// heldHere are the permissions that hold in a folder.
type heldHere struct {
	p    *door.Permissions
	door *door.Door
	at   door.Setting
	home string // kcodex's
	all  *config.Profiles
}

// permissionsHere are those that hold for a session of exec's here, or for ran gone on with; with file, the profile
// in it, by itself. What the user is to know goes to w.
func permissionsHere(stack *config.Stack, cfg config.Values, file string, ran *rollout.Saved, w io.Writer) (*heldHere, error) {
	all, err := permissionsIn(stack, cfg, false)
	if err != nil {
		return nil, err
	}
	h := &heldHere{all: all.all}
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if h.home, err = config.Home(os.Getenv("KCODEX_HOME")); err != nil {
		return nil, err
	}
	if file == "" {
		h.p, err = all.pick(ran, w)
	} else {
		prof, notes, wrong := profileIn(file)
		for _, n := range notes {
			fmt.Fprintln(w, "kcodex: warning:", n)
		}
		h.p, err = all.here(&door.Permissions{Profile: prof}), wrong
	}
	if err != nil {
		return nil, err
	}
	also := filepath.Join(h.home, spill.SubDir)
	h.at = h.p.Setting(dir, also)
	h.door, err = h.p.At(dir, also)
	return h, err
}

// printProfiles lists the profiles there are; the one called now holds.
func printProfiles(w io.Writer, all []config.ProfileInfo, now string) {
	width := 0
	for _, i := range all {
		width = max(width, len(inLine(i.Name)))
	}
	for _, i := range all {
		mark, text := " ", inLine(i.Description)
		if i.Name == now {
			mark = "*"
		}
		if i.Not != "" {
			text = "not to be had: " + inLine(i.Not)
		}
		fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("%s %-*s  %s", mark, width, inLine(i.Name), text), " "))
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

// printTable says what the permissions come to where the session works.
func printTable(w io.Writer, h *heldHere) {
	p, d, at := h.p, h.door, h.at
	dir := at.Roots[0]
	name := approval.Show(cmp.Or(p.Profile.Name, "without a name"))
	if p.Name != "" {
		name += ", in the place of " + inLine(p.Name)
	}
	fmt.Fprintf(w, "permissions %s\n", name)
	for _, root := range p.Profile.Roots {
		fmt.Fprintf(w, "  %s is %s as well\n", access.Workspace, inLine(root))
	}
	if !p.Profile.Holds() {
		fmt.Fprintf(w, "  %s: nothing is held back\n", p.Profile.Kind)
	}
	for _, t := range d.Tables() {
		if t.Limit {
			switch {
			case t.By == "": // who asked for it has it take away from what they got
				fmt.Fprintf(w, "and no more than %s lets, which is what was asked for:\n", inLine(t.Name))
			case t.Partial:
				fmt.Fprintf(w, "less what %s takes away:\n", shortFile(t.By, dir))
			default:
				fmt.Fprintf(w, "and no more than %s lets, by %s:\n", inLine(t.Name), shortFile(t.By, dir))
			}
		}
		printLines(w, t, dir)
	}
	for _, v := range d.Vain() { // Lesson 119
		by := approval.Show(v.By.Line.String()) + stands(v.By.Line, dir)
		if v.By.Nothing {
			by = "what another table does not name is shut, and it"
		}
		fmt.Fprintf(w, "note: %s%s gives nothing here: %s does not let it\n", approval.Show(v.Line.String()), stands(v.Line, dir), by)
	}
	if d != nil && at.Project != "" && at.Project != dir && d.Denies() {
		fmt.Fprintf(w, "  what is denied below %s is denied below the project's root as well: %s\n", access.Workspace, approval.Show(at.Project))
	}
}

func printLines(w io.Writer, t door.Table, dir string) {
	table := t.Entries()
	width := 0
	for _, l := range t.Files {
		width = max(width, len(l.Where()))
	}
	for _, l := range t.Files {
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
		fmt.Fprintf(w, "  %-*s  %-5s  %s%s\n", width, approval.Show(l.Where()), l.Mode, strings.Join(places, "; "), stands(l, dir))
	}
	if !t.Limit {
		fmt.Fprintf(w, "  in what may be written, these may only be read, there or not: %s\n", strings.Join(access.Kept, " "))
	}
	for _, e := range table {
		if e.Kept != "" {
			fmt.Fprintf(w, "  and so is %s, where %s leads\n", approval.Show(e.Place.Path), e.Kept)
		}
	}
	for _, o := range access.Opens(table) {
		fmt.Fprintf(w, "  note: %q opens a part of what %q shuts\n", approval.Show(o[1].String()), approval.Show(o[0].String()))
	}
}

// printAccess says what may be done with path: on the first line in a few words, then by which line.
func printAccess(w io.Writer, d *door.Door, at door.Setting, path string) {
	dir := at.Roots[0]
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
		fmt.Fprintf(w, ": %s%s, but for %s", approval.Show(v.Line.String()), stands(v.Line, dir), v.Kept)
	case v.Names > 1:
		fmt.Fprintf(w, ": %s%s, but it is one file with %d names", approval.Show(v.Line.String()), stands(v.Line, dir), v.Names)
	case v.Line == (access.Line{}):
	default:
		fmt.Fprintf(w, ": %s%s", approval.Show(v.Line.String()), stands(v.Line, dir))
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
			fmt.Fprintf(w, "  in it is %s: %s%s\n", what, approval.Show(h.Line.String()), stands(h.Line, dir))
		}
	}
}
