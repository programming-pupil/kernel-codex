package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 44: kcodex sessions lists, searches, names, archives and deletes
// the sessions kept in the kcodex home, through the Local store, with the
// index (Lesson 42). Codex has archive, unarchive and delete as commands
// of their own (codex archive SESSION ...: cli/src/main.rs, TUI's
// session_archive_commands.rs), and lists, searches, names in its TUI;
// kcodex has no TUI yet, and puts them all here.

const sessionsUsage = `Usage: kcodex sessions list [-archived] [-from SESSION] [-sort created|updated] [-n N] [-cursor CURSOR]
       kcodex sessions search [-archived] [-sort created|updated] [-n N] [-cursor CURSOR] TERM
       kcodex sessions rename SESSION NAME
       kcodex sessions archive SESSION
       kcodex sessions unarchive SESSION
       kcodex sessions delete [-force] SESSION
       kcodex sessions rollback [-turns N | -before TURN] SESSION
       kcodex sessions usage [-requests] SESSION
       kcodex sessions approvals [-full] [-all] SESSION

The sessions kept in the kcodex home, newest first: each one's id, when
it was last written to, where it last ran, its title: its name, else its
first message. A page at a time: the next page's command follows it. One that was
opened from another, by kcodex exec -from, says from which; -from lists those that
were opened from SESSION, an id.

search finds the sessions in which TERM was said, by you or the model, in
any case, with the words around it. Not what a tool printed, nor what
kcodex sent the model besides.

SESSION is a session's id, or its title, exactly as list shows it; two
sessions with that title, give the id. rename names it: list shows the
name, exec resume NAME goes on with it. archive moves its file out of the
way, to archived_sessions in the kcodex home, unarchive back; neither
while a kcodex runs it. delete removes its file, its name, all kcodex
keeps of it, for good: it asks first, unless -force, which takes an id
only. The outputs it saved go with it (tool_outputs in the kcodex home).

rollback drops the last turns of a session, the last one unless -turns
says how many, or turn TURN and every one after it, -before: exec resume
goes on from the turn before them, as if they had never been. It says
which it dropped. What they did to your files stays done. Its files are
kept as they were: a fork of it keeps all it took. A kcodex exec compact is a
turn too: with it dropped, the conversation is as long as it was.

usage says what a session has cost so far: how many requests it sent, what
each model counted for them, and what that comes to at the provider's prices;
those a rollback dropped too. -requests lists them one by one.

approvals says who let what run: each command, patch and input that somebody
had to agree to, what was said to it, and after how long, those of turns a rollback
dropped too: what ran has run. -full has all of each, -all the commands too that
nobody was asked about, for they only look, or a rule of yours allows them. What ran
under -yolo is not in it, for nobody was asked; what a rule kept from running is.
`

// runSessions runs "kcodex sessions …".
func runSessions(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, sessionsUsage)
		return 2
	}
	home, err := config.Home(os.Getenv("KCODEX_HOME"))
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	dir := filepath.Join(home, rollout.SubDir)
	store, err := threadstore.NewLocal(dir, threadstore.LocalOptions{Index: openIndex(dir, stderr), OutputsDir: filepath.Join(home, spill.SubDir)})
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	switch args[0] {
	case "list", "search":
		return runSessionsList(store, args[0], args[1:], stdout, stderr)
	case "rename", "archive", "unarchive", "delete":
		return runSessionsChange(store, args[0], args[1:], stdout, stderr)
	case "rollback":
		return runSessionsRollback(store, args[1:], stdout, stderr)
	case "usage":
		return runSessionsUsage(store, args[1:], stdout, stderr)
	case "approvals":
		return runSessionsApprovals(store, args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "kcodex: sessions: unknown command %q\n\n%s", args[0], sessionsUsage)
	return 2
}

// runSessionsList runs list and search.
func runSessionsList(store *threadstore.Local, cmd string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sessions "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, sessionsUsage) }
	archived := fs.Bool("archived", false, "the archived sessions")
	sort := fs.String("sort", "created", "created: by when each started; updated: by when each was last written to")
	n := fs.Int("n", 0, "how many a page has: 25, unless set")
	cursor := fs.String("cursor", "", "the page after the one that gave it")
	from := "" // Lesson 109
	if cmd == "list" {
		fs.StringVar(&from, "from", "", "those opened from this session, by its id")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	key := threadstore.CreatedAt
	switch *sort {
	case "created":
	case "updated":
		key = threadstore.UpdatedAt
	default:
		fmt.Fprintf(stderr, "kcodex: sessions %s: -sort %s: want created or updated\n", cmd, *sort)
		return 2
	}
	more := fmt.Sprintf("kcodex sessions %s", cmd)
	if *archived {
		more += " -archived"
	}
	if *sort != "created" {
		more += " -sort " + *sort
	}
	if *n != 0 {
		more += fmt.Sprintf(" -n %d", *n)
	}
	if from != "" {
		more += " -from " + from
	}
	var next string
	if cmd == "list" {
		if fs.NArg() > 0 {
			fs.Usage()
			return 2
		}
		page, err := store.List(threadstore.ListParams{PageSize: *n, Cursor: *cursor, Sort: key, Archived: *archived, HandedOffFrom: from})
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		for _, i := range page.Items {
			printSession(stdout, i, key)
		}
		next = page.Next
	} else {
		if fs.NArg() != 1 {
			fs.Usage()
			return 2
		}
		page, err := store.Search(threadstore.SearchParams{Term: fs.Arg(0), PageSize: *n, Cursor: *cursor, Sort: key, Archived: *archived})
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		for _, h := range page.Items {
			printSession(stdout, h.ThreadInfo, key)
			fmt.Fprintf(stdout, "    %s\n", h.Snippet)
		}
		next = page.Next
		more += " " + shellQuote(fs.Arg(0))
	}
	if next != "" {
		fmt.Fprintf(stderr, "more: %s -cursor %s\n", more, next)
	}
	return 0
}

// printSession prints a line of a list: the session's id, its time (when
// it started, or was last written to, as the list is sorted), where it
// last ran, its title.
func printSession(w io.Writer, i threadstore.ThreadInfo, key threadstore.SortKey) {
	at := i.CreatedAt
	if key == threadstore.UpdatedAt {
		at = i.UpdatedAt
	}
	title := strings.Join(strings.Fields(i.Title()), " ")
	if r := []rune(title); len(r) > 60 {
		title = string(r[:60]) + "…"
	}
	fmt.Fprintf(w, "%s  %s  %s  %s\n", i.ID, at.Local().Format("2006-01-02 15:04"), i.Cwd, title)
	if i.HandedOffFrom != "" { // Lesson 109
		fmt.Fprintf(w, "    opened from %s\n", i.HandedOffFrom)
	}
}

// shellQuote is s as a shell reads it back: in single quotes, if it needs
// any.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`*?[]#~&;|<>(){}!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// runSessionsChange runs rename, archive, unarchive and delete.
func runSessionsChange(store *threadstore.Local, cmd string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sessions "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, sessionsUsage) }
	force := false
	if cmd == "delete" {
		fs.BoolVar(&force, "force", false, "delete without asking: SESSION must be an id")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	want := 1
	if cmd == "rename" {
		want = 2
	}
	if fs.NArg() != want {
		fs.Usage()
		return 2
	}
	target := fs.Arg(0)
	if force && !ids.Valid(target) {
		fmt.Fprintln(stderr, "kcodex: -force requires a session UUID; names must be confirmed interactively")
		return 2
	}
	// Where to look for it: Codex's search scopes.
	scope, among := "active", []bool{false}
	switch cmd {
	case "unarchive":
		scope, among = "archived", []bool{true}
	case "delete":
		scope, among = "active or archived", []bool{false, true}
	}
	// An id is taken as it is, as Codex takes a UUID: the store says if
	// there is no such session. delete asks first, with its name.
	id, name := target, ""
	if !ids.Valid(target) || cmd == "delete" && !force {
		found, title, err := resolveSession(store, target, among)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		if found == "" {
			fmt.Fprintf(stderr, "kcodex: No %s session found matching '%s'.\n", scope, target)
			return 1
		}
		id, name = found, title
	}
	label := id
	if name != "" {
		label = fmt.Sprintf("%s (%s)", name, id)
	}
	var err error
	switch cmd {
	case "rename":
		err = store.SetName(id, fs.Arg(1))
		if err == nil {
			fmt.Fprintf(stdout, "Renamed session %s to '%s'.\n", id, rollout.NormalizeName(fs.Arg(1)))
		}
	case "archive":
		if err = store.Archive(id); err == nil {
			fmt.Fprintf(stdout, "Archived session %s.\n", label)
		}
	case "unarchive":
		if err = store.Unarchive(id); err == nil {
			fmt.Fprintf(stdout, "Unarchived session %s.\n", label)
		}
	case "delete":
		if !force {
			ok, err := confirmDelete(name, id, stderr)
			if err != nil {
				fmt.Fprintln(stderr, "kcodex:", err)
				return 1
			}
			if !ok {
				fmt.Fprintln(stdout, "Delete cancelled.")
				return 0
			}
		}
		if err = store.Delete(id); err == nil {
			fmt.Fprintf(stdout, "Deleted session %s.\n", label)
		}
	}
	if errors.Is(err, threadstore.ErrNotFound) {
		fmt.Fprintf(stderr, "kcodex: No %s session found matching '%s'.\n", scope, target)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// resolveSession is the id of the session target names, and what to
// call it: target, if it is an id, and a session has it, with its name;
// else the one session whose title, as list shows it, is target, among
// the active sessions, the archived, or both, with that title. "" if
// none. Two with that title are an error,
// in Codex's words (TUI's named_session_lookup.rs).
func resolveSession(store *threadstore.Local, target string, among []bool) (id, title string, err error) {
	byID := ids.Valid(target)
	var found []threadstore.ThreadInfo
	for _, archived := range among {
		p := threadstore.ListParams{PageSize: threadstore.MaxPageSize, Archived: archived}
		for {
			page, err := store.List(p)
			if err != nil {
				return "", "", err
			}
			for _, i := range page.Items {
				if (byID && i.ID == target) || (!byID && i.Title() == target) {
					found = append(found, i)
				}
			}
			if page.Next == "" {
				break
			}
			p.Cursor = page.Next
		}
	}
	switch {
	case len(found) == 0:
		return "", "", nil
	case len(found) > 1:
		return "", "", saidError(fmt.Sprintf("Multiple sessions match '%s' (including %s and %s); use a session UUID to disambiguate.",
			target, found[0].ID, found[1].ID))
	}
	if byID {
		return found[0].ID, found[0].Name, nil
	}
	return found[0].ID, found[0].Title(), nil
}

// saidError is an error in Codex's words, a sentence as they are.
type saidError string

func (e saidError) Error() string { return string(e) }

// confirmDelete asks on the terminal whether to delete the session: y or
// yes, in any case, is yes. With no terminal to ask on, it is an error:
// -force. Codex's confirm_session_delete, in its words.
func confirmDelete(name, id string, stderr io.Writer) (bool, error) {
	if !isTerminal(stdin) || !isTerminal(stderr) {
		return false, errors.New("cannot confirm session deletion without an interactive terminal; rerun with -force and a session UUID")
	}
	if name != "" {
		fmt.Fprintf(stderr, "Permanently delete session '%s' (%s)?\n", name, id)
	} else {
		fmt.Fprintf(stderr, "Permanently delete session %s?\n", id)
	}
	fmt.Fprintln(stderr, "This cannot be undone.")
	fmt.Fprint(stderr, "Continue? [y/N]: ")
	answer, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	answer = strings.TrimSpace(answer)
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), nil
}
