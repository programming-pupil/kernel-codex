package tools

import (
	"context"
	"slices"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/gitrepo"
	"github.com/programming-pupil/kernel-codex/patch"
	"github.com/programming-pupil/kernel-codex/readonly"
)

// Lesson 110: which calls somebody has to agree to. Each tool says it of its
// own, and one that says nothing is asked about: a new tool is not let through
// because nobody thought of it.

// Approver is a Tool that says what somebody has to agree to before one of its
// calls runs. It is asked as the call is about to: it looks, changes nothing,
// and returns at once, or waits for no more than what was to be there already. The arguments fit the schema by then. Of a call that
// will come to nothing, for what is wrong with it, it says approval.Free: the
// model reads what is wrong, and nobody was troubled.
//
// Free with a Kind is for a call of that kind that changes nothing: nobody is asked,
// and that it ran without is written down (Lesson 111).
//
// Tool and Text may be left out: they are the call's name then, and its
// arguments.
type Approver interface {
	Tool
	Approval(ctx context.Context, call Call) approval.Request
}

// Free returns t, saying that nobody need be asked: its calls change nothing
// but the conversation. A tool that only reads is one, if it reads no more than
// the model may know.
func Free(t Tool) Tool { return free{t} }

// Must returns t, saying that nobody may have a call of it run without a person's yes: not
// where nobody is there to ask either. It is for a tool of the program's own that sends
// something, or spends something. One that says nothing is asked about if anybody is there,
// and runs if not. Lesson 114.
func Must(t Tool) Tool { return must{t} }

type must struct{ Tool }

func (m must) Unwrap() Tool { return m.Tool }

func (must) Approval(context.Context, Call) approval.Request {
	return approval.Request{Need: approval.Must}
}

type free struct{ Tool }

func (f free) Unwrap() Tool { return f.Tool }

func (free) Approval(context.Context, Call) approval.Request {
	return approval.Request{Need: approval.Free}
}

// Approval is what somebody has to agree to before call runs. One that does not
// get to its tool, for there is none of its name or its arguments do not fit,
// is free: RunOutput says why. It fits engine.Config's Approval.
func (r *Registry) Approval(ctx context.Context, call codexapi.Item) (req approval.Request) {
	defer func() {
		if recover() != nil { // it does not know what it is about to do
			req = approval.Request{Need: approval.Must, Tool: call.QualifiedName(), Text: call.CallInput(), Once: true}
		}
	}()
	e, c, wrong := r.find(ctx, call)
	if wrong != "" {
		return approval.Request{Need: approval.Free}
	}
	if a, ok := as[Approver](e.tool); ok {
		req = a.Approval(ctx, c)
	}
	if req.Tool == "" {
		req.Tool = call.QualifiedName()
	}
	if req.Dir != "" {
		req.Home = absolute(c.Turn.Cwd)
	}
	if req.Text == "" && req.Kind == approval.Tool {
		req.Text = call.CallInput()
	}
	return req
}

func (execCommand) Approval(ctx context.Context, call Call) approval.Request {
	free := approval.Request{Need: approval.Free}
	var args execArgs
	t := call.Turn
	if decodeArguments(call.Arguments, &args) != nil || t.Terminals == nil || args.TTY && t.NoTTY || patch.Bare(args.Cmd) {
		return free
	}
	sh, login, err := t.Shell.ForCall(args.Shell, args.Login)
	if err != nil {
		return free
	}
	dir := absolute(within(t.Cwd, args.Workdir))
	stops := t.Rules.Stops(args.Cmd)
	if r, ok := forbidden(stops); ok { // before all else: a patch may be a part of it
		r.Kind, r.Text, r.Dir, r.Shell, r.Login, r.TTY = approval.Command, args.Cmd, dir, sh.Path, login, args.TTY
		return r
	}
	if text, cd, ok := patch.FromShell(args.Cmd); ok && isDir(within(dir, cd)) {
		return t.patchApproval(within(dir, cd), text, args.Justification)
	}
	r := approval.Request{Need: approval.Must, Kind: approval.Command, Text: args.Cmd, Dir: dir, Shell: sh.Path, Login: login, TTY: args.TTY}
	r.Rules, r.Once = stops, len(stops) > 0
	if t.Looks != nil || t.Door != nil { // Lesson 111
		p, looks := t.place(ctx, sh, login, dir), t.Looks
		if looks == nil {
			looks = readonly.Known // for what it reads, and not for whether it runs by itself
		}
		parts := looks.Judge(args.Cmd, p)
		if r.Shut = readonly.IsShut(parts); len(r.Shut) > 0 { // Lesson 118
			if r.Once = true; r.Shut[0].Sure {
				r.Need, r.Rules = approval.Forbidden, nil
				return r
			}
		}
		if t.Looks == nil {
			parts = nil
		}
		if r.Parts = parts; readonly.Free(r.Parts) && len(stops) == 0 {
			if readonly.Git(r.Parts) { // Lesson 112
				r.With = gitrepo.Calm(p.Env)
			}
			r.Need, r.Parts = approval.Free, nil
			return r
		}
	}
	parts := r.Parts
	if sh.Path == t.Shell.User.Path {
		hits, left := t.allowed(args.Cmd, dir, r.Parts)
		if hits != nil && len(stops) == 0 && len(r.Shut) == 0 {
			r.Need, r.Parts, r.Rules = approval.Free, nil, hits
			return r
		}
		for i := range left {
			if len(parts[i].Shut) > 0 { // no rule lets that
				left[i] = parts[i]
			}
		}
		r.Parts, r.Ruled = left, t.Rules.Has(execpolicy.Allow) || t.kept().Has(execpolicy.Allow)
	}
	r.Own = t.ownIn(args.Cmd, dir) // Lesson 116
	r.Once = r.Once || len(r.Own) > 0
	r.Keep, r.NoKeep = t.keep(r, parts)
	r.Runs, r.Unclear = approval.Programs(dir, args.Cmd)
	for _, part := range r.Parts {
		for _, f := range part.Found {
			var unclear bool
			r.Runs, unclear = approval.AddFound(r.Runs, f)
			r.Unclear = r.Unclear || unclear
		}
	}
	r.Reason = args.Justification
	return r
}

// What is typed at a program is asked about each time: "y" is an answer to
// something else every time, and a shell runs whatever it is. To poll one, or
// to interrupt it, nobody need be asked. What a rule forbids, nobody types at a shell
// (Lesson 115).
func (writeStdin) Approval(_ context.Context, call Call) approval.Request {
	free := approval.Request{Need: approval.Free}
	var args writeArgs
	if decodeArguments(call.Arguments, &args) != nil || call.Turn.Terminals == nil {
		return free
	}
	into := call.Turn.Terminals.Typed(args.SessionID)
	if into == "" || args.Chars == "" || args.Chars == "\x03" {
		return free
	}
	r := approval.Request{Need: approval.Must}
	if opensShell(into) {
		stops := call.Turn.Rules.Stops(args.Chars)
		if no, ok := forbidden(stops); ok {
			r = no
		} else {
			r.Rules = stops
		}
	}
	if r.Need == approval.Must { // Lesson 118: python reads a file as well as a shell does
		r.Shut = readonly.Named(args.Chars, readonly.Place{Dir: absolute(call.Turn.Terminals.Dir(args.SessionID)), Door: call.Turn.Door})
	}
	r.Kind, r.Text, r.Into, r.Dir, r.TTY, r.Once = approval.Keys, args.Chars, into, absolute(call.Turn.Terminals.Dir(args.SessionID)), true, true
	return r
}

func (applyPatch) Approval(_ context.Context, call Call) approval.Request {
	text, err := patchOf(call)
	if err != nil {
		return approval.Request{Need: approval.Free}
	}
	return call.Turn.patchApproval(absolute(call.Turn.Cwd), text, "")
}

// patchApproval is about the patch text, applied in dir: which files it writes,
// where they really are, links followed. One that does not fit the files as they
// are changes nothing, and nobody is asked about it. (Between now and then
// another program may have put them right; whoever has one running that does,
// needs no patch.)
func (t Turn) patchApproval(dir, text, reason string) approval.Request {
	p, err := patch.Parse(text)
	if err != nil {
		return approval.Request{Need: approval.Free}
	}
	pl, err := patch.Way{Door: t.Door}.Plan(p, dir)
	if err != nil { // what the permissions shut, too: the model reads so, and nobody is asked
		return approval.Request{Need: approval.Free}
	}
	r := approval.Request{Need: approval.Must, Kind: approval.Patch, Text: text, Dir: dir, Paths: pl.Paths(), Reason: reason, Beyond: pl.Beyond()}
	r.Own = t.own(r.Paths) // Lesson 116
	// Lesson 118: what is in a kept folder has other programs run something. It is what is written there this
	// time that they agree to, not the name of the file.
	r.Once = len(r.Own) > 0 || slices.ContainsFunc(r.Beyond, func(v access.Verdict) bool { return v.Kept != "" })
	return r
}

// A picture costs money, and changes nothing: it is asked about if anybody is
// there, and "from now on" is for any picture.
func (imageGen) Approval(context.Context, Call) approval.Request {
	return approval.Request{Need: approval.Ask, Same: ImageGenName}
}
