package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/programming-pupil/kernel-codex/patch"
)

// Lesson 55: one program under several names. Models were taught to call
// apply_patch in the shell too, and do so even when they have it as a tool.
// kcodex gives the commands they run an apply_patch: a link to itself, in
// a directory that comes first in their PATH. Started by that name, it is
// apply_patch, and nothing else. Codex does the same (arg0_dispatch and
// prepare_path_env_var_with_aliases in arg0/src/lib.rs); busybox is a
// whole system of such links.

// patchNames are the names under which kcodex is apply_patch. The second
// is a slip models make; Codex has both.
var patchNames = []string{"apply_patch", "applypatch"}

const patchUsage = "Usage: apply_patch 'PATCH'\n       echo 'PATCH' | apply_patch\n"

// runApplyPatch is the command apply_patch: it applies the patch it is
// given, as its one argument or on stdin, below the working directory. It
// is the tool's code, so it checks the whole patch first, too: Codex's
// command does not, and changes files up to the first that does not fit.
func runApplyPatch(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var text string
	switch len(args) {
	case 0:
		data, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintln(stderr, "apply_patch: reading the patch from stdin:", err)
			return 1
		}
		text = string(data)
	case 1:
		text = args[0]
	}
	if strings.TrimSpace(text) == "" { // or more than one argument
		fmt.Fprint(stderr, patchUsage)
		return 2
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "apply_patch:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out, err := patch.Run(ctx, dir, text)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprint(stdout, out)
	return 0
}

// linkCommands makes the directory with apply_patch in it, a link to the
// program exe, and returns it. It is below home, kcodex's, and has a name
// of its own for every exe, so that two versions of kcodex that run at the
// same time do not get each other's; and it stays, for the next kcodex at
// the same place. The directories of programs that are gone are removed.
// (Codex makes one for every process, and needs a lock in each to tell
// whose process is gone.)
func linkCommands(home, exe string) (string, error) {
	all := filepath.Join(home, "tmp", "arg0")
	sum := sha256.Sum256([]byte(exe))
	dir := filepath.Join(all, hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(dir, 0o700); err != nil { // what is in it gets run
		return "", err
	}
	for _, name := range patchNames {
		link := filepath.Join(dir, name)
		if to, err := os.Readlink(link); err == nil && to == exe {
			continue
		}
		_ = os.Remove(link) // it is not there, or not what kcodex made
		if err := os.Symlink(exe, link); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	others, _ := os.ReadDir(all) // unreadable: nothing to remove
	for _, e := range others {
		old := filepath.Join(all, e.Name())
		if _, err := os.Stat(filepath.Join(old, patchNames[0])); errors.Is(err, fs.ErrNotExist) {
			for _, name := range patchNames {
				_ = os.Remove(filepath.Join(old, name))
			}
			_ = os.Remove(old) // fails if anything else is in it
		}
	}
	return dir, nil
}

// isPatchName says whether kcodex was started as apply_patch.
func isPatchName(arg0 string) bool { return slices.Contains(patchNames, filepath.Base(arg0)) }
