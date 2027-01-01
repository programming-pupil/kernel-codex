package tools

import (
	"context"
	"errors"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/gitrepo"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 111: a command that only looks runs without anybody being asked. Package
// readonly says which do. It has to know what the command will meet when it runs, and
// that is put together here, from what HandleParts starts it with: the same shell, the
// same directory, the same environment.

// place is where a command of the turn runs, started in sh, in dir.
func (t Turn) place(ctx context.Context, sh usershell.Shell, login bool, dir string) (p readonly.Place) {
	env, functions := map[string]string{}, map[string]bool{}
	for _, v := range (unifiedexec.Command{Env: t.Env, Shell: sh, Dir: dir}).Environment() {
		if v.Dropped == "" {
			env[v.Name] = v.Value
		}
	}
	p = readonly.Place{Dir: dir, Roots: append([]string{absolute(t.Cwd)}, t.Outputs.Folders()...),
		Env: func(name string) string { return env[name] }, Functions: functions}
	p.Git = func(path, dir string) (gitrepo.Repo, error) { // Lesson 112
		ctx, cancel := context.WithTimeout(ctx, lookFor)
		defer cancel()
		return gitrepo.Git{Path: path, Env: assignments(env), Roots: p.Roots}.Look(ctx, dir)
	}
	p.Shown = func(path, dir string, options, rest []string) ([]string, error) {
		ctx, cancel := context.WithTimeout(ctx, lookFor)
		defer cancel()
		return gitrepo.Git{Path: path, Env: assignments(env)}.Shown(ctx, dir, options, rest)
	}
	p.Door = t.Door // Lesson 118
	p.Object = func(path, dir, word string) string {
		ctx, cancel := context.WithTimeout(ctx, lookFor)
		defer cancel()
		return gitrepo.Git{Path: path, Env: assignments(env)}.Object(ctx, dir, word)
	}
	p.Searched = func(path, dir string, args []string) ([]string, error) {
		ctx, cancel := context.WithTimeout(ctx, lookFor)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir, cmd.Env = dir, assignments(env)
		out, err := cmd.Output()
		if exit := (&exec.ExitError{}); errors.As(err, &exit) && exit.ExitCode() == 1 && len(out) == 0 {
			return nil, nil // there is nothing to search
		}
		return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), err
	}
	defer func() { p.Names = slices.Collect(maps.Keys(env)) }() // what the startup files export is in it then

	// Before the command come the user's startup files: as a snapshot says, which the
	// user's shell sources, or read by the shell itself. Of both, names knows what they
	// set up; of those of another shell than the user's nobody does.
	var names *usershell.Names
	if sh.ReadsFiles(login) {
		names = t.Shell.Snapshots.Names(ctx, dir) // may have to wait for it, and then it is there for the next line too
	}
	own := sh.Kind == t.Shell.User.Kind
	sourced := login && t.Shell.Snapshots.Ready(dir) != nil
	reads := sh.ReadsFiles(login && !sourced)
	switch {
	case reads && !own, (reads || sourced) && names == nil:
		p.Unknown = "nobody knows what " + filepath.Base(sh.Path) + "'s startup files do before it"
		return p
	case reads || sourced:
		maps.Copy(env, names.Exports)
		if own {
			p.Aliases, p.Anywhere = names.Aliases, names.Anywhere
			maps.Copy(functions, names.Functions)
		}
		if !sourced && env["CDPATH"] == "" {
			env["CDPATH"] = "?" // a file may set it for the shell alone: names has what is exported
		}
	}
	if sh.Kind == usershell.Zsh || sourced && own {
		return p
	}
	// bash also runs the file that BASH_ENV names, and takes functions out of its
	// environment, unless it is told not to (-p), as with a snapshot.
	if sh.Kind == usershell.Bash && env["BASH_ENV"] != "" {
		p.Unknown = "BASH_ENV has it read a file first"
	}
	for name := range env {
		if f, ok := strings.CutPrefix(name, "BASH_FUNC_"); ok {
			functions[strings.TrimSuffix(f, "%%")] = true
		}
	}
	return p
}

// lookFor is how long git is waited for, that says what there is in a repository: it takes a
// few hundredths of a second, unless the disk hangs. Then the user is asked.
const lookFor = 5 * time.Second

func assignments(env map[string]string) []string {
	all := make([]string, 0, len(env))
	for name, value := range env {
		all = append(all, name+"="+value)
	}
	return all
}

// Approval is Free for any file but one whose name says that there is a key in it: what
// read_file reads goes to whoever runs the model, and nobody meant to send that. It is the
// same with cat.
func (t readFile) Approval(_ context.Context, call Call) approval.Request {
	var args pathArgs
	if decodeArguments(call.Arguments, &args) != nil || t.root == nil {
		return approval.Request{Need: approval.Free}
	}
	if !filepath.IsAbs(args.Path) && !call.Turn.Door.Ask(call.Turn.full(t.root, args.Path), access.Read).OK {
		return approval.Request{Need: approval.Free} // it is not opened, and says why. Lesson 118
	}
	name := readonly.Secret(args.Path)
	if real, err := filepath.EvalSymlinks(filepath.Join(t.root.Name(), args.Path)); err == nil && name == "" {
		name = readonly.Secret(strings.TrimPrefix(real, t.root.Name()))
	}
	if name == "" {
		return approval.Request{Need: approval.Free}
	}
	return approval.Request{Need: approval.Must, Same: args.Path, Parts: []readonly.Part{{Text: args.Path, Why: name + ": a name for secrets"}}}
}
