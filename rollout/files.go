package rollout

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
)

// Lesson 46: a session rolled back keeps its id, and gets a new file: one
// that points at what is kept of the old one (HistoryBase), which stays
// as it is (threadstore's Rollback). So a session may have more than one
// file, and a file has an id of its own, its file id: in its name, after
// the session's,
//
//	rollout-2026-12-24T10-00-00-<session id>.jsonl               its first file
//	rollout-2026-12-24T10-05-00-<session id>_<file id>.jsonl     a later one
//
// The first file's id is the session's. Codex names its files so: "Threads
// that have been reverted use rollout-<timestamp>-<thread-id>_<rollout-id>.jsonl"
// (rollout's metadata.rs), and calls the file id the rollout id.
//
// Which of a session's files is the one it goes on with? Its newest: the
// one whose file id is newest. kcodex's ids are UUIDv7, whose first 48
// bits are the milliseconds they were made at: the newer sorts after, as
// a string too. Codex looks for the newest name the same way, when its
// database does not say (find_thread_path_by_id_str: it "chooses the
// newest matching filename"); kcodex's index says the same as the files
// (package state). Everything that looks through the files for sessions
// (Latest, the index, the list, the search) takes only that one of each.

// FileIDFromPath is the id of the file at path, as its name says: the one
// after the session's id, or the session's, for its first file. "" if the
// name is not one New makes.
func FileIDFromPath(path string) string {
	session, file := namedIDs(path)
	if file == "" {
		return session
	}
	return file
}

// namedIDs are the ids a file's name ends with: its session's, and its
// own if it has one ("" if not). Both "" if the name is not one New makes.
func namedIDs(path string) (session, file string) {
	name := strings.TrimSuffix(filepath.Base(path), CompressedExt)
	const stamp = len("2006-01-02T15-04-05-")
	rest, ok := strings.CutPrefix(name, "rollout-")
	if !ok {
		return "", ""
	}
	rest, ok = strings.CutSuffix(rest, ".jsonl")
	if !ok || len(rest) <= stamp {
		return "", ""
	}
	session, file, two := strings.Cut(rest[stamp:], "_")
	if two && (session == "" || file == "" || strings.Contains(file, "_")) {
		return "", ""
	}
	return session, file
}

// fileName is the name of a file of session id made at stamp: with the
// file's own id, if file is not "" nor the session's.
func fileName(stamp, id, file string) string {
	if file == "" || file == id {
		return "rollout-" + stamp + "-" + id + ".jsonl"
	}
	return "rollout-" + stamp + "-" + id + "_" + file + ".jsonl"
}

// Newer: the file at a is newer than the one at b, of the same session:
// its file id sorts after b's.
func Newer(a, b string) bool {
	return FileIDFromPath(a) > FileIDFromPath(b)
}

// Current keeps, of paths, the newest file of each session (Newer), in
// the order they come in: the files a session goes on with. The others
// are its older files, kept for what points at them.
func Current(paths []string) []string {
	newest := map[string]string{}
	for _, p := range paths {
		id := IDFromPath(p)
		if id == "" {
			continue
		}
		if n, ok := newest[id]; !ok || Newer(p, n) {
			newest[id] = p
		}
	}
	var out []string
	for _, p := range paths {
		if id := IDFromPath(p); id != "" && newest[id] == p {
			out = append(out, p)
		}
	}
	return out
}

// Files are all the files of session id in folder: its .jsonl names,
// compressed or not (Lesson 43), oldest first. A folder of the day is
// "*/*/*" below the sessions folder; the archived folder is flat.
func Files(folder, id string) ([]string, error) {
	return filesOf(folder, id, false)
}

// filesOf is Files; in the folders of the day below folder, if days.
func filesOf(folder, id string, days bool) ([]string, error) {
	var found []string
	dir := folder
	if days {
		dir = filepath.Join(folder, "*", "*", "*")
	}
	for _, pattern := range []string{"rollout-*-" + id + ".jsonl", "rollout-*-" + id + "_*.jsonl"} {
		for _, ext := range []string{"", CompressedExt} {
			m, err := filepath.Glob(filepath.Join(dir, pattern+ext))
			if err != nil {
				return nil, err
			}
			for _, p := range m {
				if IDFromPath(p) == id && !slices.Contains(found, PlainPath(p)) {
					found = append(found, PlainPath(p))
				}
			}
		}
	}
	sortByFile(found)
	return found, nil
}

// SessionFiles are all the files of session id below dir, the sessions
// folder, oldest first.
func SessionFiles(dir, id string) ([]string, error) {
	return filesOf(dir, id, true)
}

// FindFile is the file whose id is file, below dir, the sessions folder,
// or in the archived folder beside it: "" if in neither. A fork's or a
// rolled back session's first line points at a file by its id
// (HistoryBase): Codex's find_rollout_path_by_rollout_id.
func FindFile(dir, file string) (string, error) {
	if file == "" || strings.ContainsAny(file, `/\*?[_`) {
		return "", nil
	}
	for _, folder := range []struct {
		dir  string
		days bool
	}{{dir, true}, {ArchivedDir(dir), false}} {
		d := folder.dir
		if folder.days {
			d = filepath.Join(d, "*", "*", "*")
		}
		for _, pattern := range []string{"rollout-*-" + file + ".jsonl", "rollout-*_" + file + ".jsonl"} {
			for _, ext := range []string{"", CompressedExt} {
				m, err := filepath.Glob(filepath.Join(d, pattern+ext))
				if err != nil {
					return "", err
				}
				for _, p := range m {
					if FileIDFromPath(p) == file {
						return PlainPath(p), nil
					}
				}
			}
		}
	}
	return "", nil
}

// sortByFile sorts paths oldest first, by their file ids.
func sortByFile(paths []string) {
	slices.SortStableFunc(paths, func(a, b string) int {
		return cmp.Compare(FileIDFromPath(a), FileIDFromPath(b))
	})
}
