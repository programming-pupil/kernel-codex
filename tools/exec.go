package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/patch"
	"github.com/programming-pupil/kernel-codex/plan"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/turndiff"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 50: tools that run commands, and what a call knows of its turn.

// Turn is what a call gets to know of the turn it runs in. The session
// puts it in the turn's context (WithTurn); Registry.RunCall hands it to
// the tool, in Call.Turn. The engine, between the two, knows nothing of
// it. Codex hands each call its turn the same way (ToolInvocation's
// turn).
type Turn struct {
	Cwd string // the turn's working directory: where commands run
	// Terminals are the session's command sessions: commands started in
	// one turn can be polled in the next. nil if the session has none.
	Terminals *unifiedexec.Manager
	// Truncation is how much of a tool's output the turn's model keeps:
	// the most a command's output may take (Lesson 22's catalog).
	Truncation models.TruncationPolicy
	// Fits, if not nil, says what Truncation is for the call callID: less than that, if there is
	// little room left in the conversation. Not for what a script calls, for that is not going
	// there. Lesson 106.
	Fits func(callID string) models.TruncationPolicy
	// Remaining is about how many more tokens go into the conversation; false: nobody knows. nil:
	// neither. For get_context_remaining. Lesson 106.
	Remaining func() (int64, bool)
	// NewWindow has a new context window start before the turn's next request; or its error says
	// why not. nil: there are none. For new_context. Lesson 107.
	NewWindow func() error
	// NoTTY refuses a command that asks for a terminal: the feature
	// unified_exec_tty is off (Lesson 51).
	NoTTY bool
	// Env is where the commands' environment comes from, and ThreadID the
	// session, which it names (shellenv.ThreadID). Lesson 53.
	Env      shellenv.Env
	ThreadID string
	// Permissions is the name of the profile of permissions in force, which they have in their
	// environment: what Door is made of. Lesson 119.
	Permissions string
	// Shell is how the commands start: in which shell, as a login shell or
	// not, with a snapshot of its startup files or without. Lesson 54.
	Shell usershell.Commands
	// Looks are the commands that run without anybody being asked, for they only look.
	// nil: none does. Lesson 111.
	Looks *readonly.List
	// Rules are the user's for commands: which run without a question, which are asked about
	// each time, and which do not run. nil: there are none. Lesson 115.
	Rules *execpolicy.Policy
	// Kept are the rules the user said yes to from now on, in this session or before, which are
	// for this project: as it is now, for they may say so while the turn goes on. nil: there are
	// none. Keeps says for which commands there may be more; nil: for none, there is no place to
	// keep them. Lesson 116.
	Kept  func() *execpolicy.Policy
	Keeps *remember.Table
	// Home is the folder kcodex has its settings in, the user's; "": nobody said. Lesson 116.
	Home string
	// Door says what may be read and written, and is asked about each file as it is opened. nil:
	// nothing is held back. Lesson 118.
	Door *door.Door
	// Cages is how a command is held to that once it runs, and what it starts. nil: as this machine does it
	// (cage.Here). Unasked says that everything was agreed to beforehand, what only looks too. Tell tells
	// the user something that they need hear once; nil: nobody is there. Lesson 120.
	Cages   func() cage.System
	Unasked bool
	Tell    func(string)
	// Diff adds up what the turn's patches change; nil: nobody does.
	// Lesson 57.
	Diff *turndiff.Tracker
	// Plan is told of each plan the model gives with update_plan; nil:
	// nobody is. Lesson 58.
	Plan func(plan.Update)
	// Ask puts questions to the user, under the id of the call that asks,
	// and waits for the answers; the error says why none came. nil: there
	// is nobody to ask. Lesson 61.
	Ask func(ctx context.Context, callID string, qs []ask.Question) (ask.Answers, error)
	// Post shows questions of the call callID to the user, and does not
	// wait: the answer is a message of theirs. nil: nobody would see them.
	// Lesson 62.
	Post func(callID string, qs []ask.Posted)
	// Search looks something up on the web, for web.run, and returns what
	// the model reads. nil: the session cannot. Lesson 64.
	Search func(ctx context.Context, c codexapi.SearchCommands) (string, error)
	// MadeUp are the addresses of pages that such a call would have fetched from their sites,
	// and that the model put together itself. nil: nobody is asked about any. Lesson 114.
	MadeUp func(c codexapi.SearchCommands) []string
	// Draw has a picture made, for the call callID of imagegen. The error
	// says why there is none, and whether to try again. nil: the session
	// makes none. Lesson 69.
	Draw func(ctx context.Context, callID string, d Drawing) (Drawn, error)
	// Shown returns the pictures of the conversation as the model has them,
	// oldest first, and Pictures is the directory with the ones made in this
	// session; "": they are not kept. Lesson 69.
	Shown    func() []Picture
	Pictures string
	// Dynamic hands a call to the host whose tool it is, under the call's
	// id, and waits for what came of it; the error says why nothing did.
	// nil: there is no host. Lesson 66.
	Dynamic func(ctx context.Context, callID string, c dynamic.Call) (dynamic.Result, error)
	// Gone says whether the host had the function name of namespace in
	// this session, and took it away. nil: it never did. Lesson 67.
	Gone func(namespace, name string) bool
	// Images is how big a picture the turn's model takes from a tool. The
	// zero Budget: it takes none, and NoImages is why, in words that end a
	// sentence begun with "because". Lesson 59.
	Images   images.Budget
	NoImages string
	// Deferred are the tools the turn's model was not given, for
	// tool_search to find. nil: it was given all there are. Lesson 65.
	Deferred []codexapi.Tool
	// Scriptable are the tools of the turn's requests, for exec's scripts to
	// call, those of Deferred too; and Nested has the engine run such a
	// call: it returns once the engine has it, and wait waits for the
	// result (engine.Nested). nil: no scripts. Lesson 70.
	Scriptable []codexapi.Tool
	Nested     func(ctx context.Context, call codexapi.Item) (wait func() (out codexapi.Result, success bool), err error)
	// Cells are the session's scripts: one may run on when the call that
	// started it is over, if the model has wait to ask after it, and then
	// Outlive makes the context it runs under (engine.Outlive). nil: a call
	// waits for the end of its script. Lesson 72.
	Cells   *Cells
	Outlive func(ctx context.Context) context.Context
	// Clock is what the turn's tools tell the time by. nil: the system's.
	// Lesson 68.
	Clock clock.Clock
	// Outputs is where the outputs go that the model gets a part of, and Reader
	// how it can look up the rest. "": they are not saved; what is in Outputs
	// from before can be read. Lesson 92.
	Outputs *spill.Folder
	Reader  spill.Reader
	// Wash has the model read what commands write, and what scripts show, the way
	// a person would have seen it in the end (package wash). Lesson 93.
	Wash bool
	// Screens has the model read what a program that fills the screen of its terminal
	// has on it (package vt). Lesson 94.
	Screens bool
	// Came returns a channel that is closed once something waits for the
	// turn's next request, what the user steered in, say; closed already,
	// if something does now. nil: nothing ever comes. Lesson 68.
	Came func() <-chan struct{}
	// Held is how long the script that the call script started has stood still
	// for the user, who was asked about its calls, and a channel that is closed
	// once it goes on, if it stands still now. nil: nobody is asked. Lesson 110.
	Held func(script string) (total time.Duration, asking <-chan struct{})
}

type turnKey struct{}

// WithTurn returns ctx carrying t, for the calls run under it.
func WithTurn(ctx context.Context, t Turn) context.Context {
	return context.WithValue(ctx, turnKey{}, t)
}

// TurnOf returns the Turn ctx carries; the zero Turn if none.
func TurnOf(ctx context.Context) Turn {
	t, _ := ctx.Value(turnKey{}).(Turn)
	return t
}

// ExecCommand is exec_command: it runs a shell command line, waits a
// while for it, and returns what it wrote. A command still running by
// then runs on, in a session of the turn's Terminals; the answer says
// which, and write_stdin polls it. The model need not guess how long a
// command takes: a build of an hour does not hold up the turn, nor is it
// killed after some minutes.
//
// Its calls may run alongside others, as Codex lets them
// (supports_parallel_tool_calls): two commands run at once, each in its
// own process. That they might write the same files is the model's to
// keep apart, as it is a person's at two terminals.
//
// When the turn is stopped, a call finishes itself (Lesson 49): the
// command goes on, and the answer says so, with its session.
func ExecCommand() Tool { return FinishOnCancel(Parallel(execCommand{})) }

// WriteStdin is write_stdin: it polls a session ExecCommand started, and
// returns what the command wrote since; or types at it, if it runs on a
// terminal (tty, Lesson 51). At one without, it writes nothing else than
// an interrupt, "\u0003": the command's stdin is closed. Stopped with the
// turn, a call gets the engine's "aborted by user", as in Codex; the
// session goes on.
func WriteStdin() Tool { return Parallel(writeStdin{}) }

// The descriptions are Codex's (core/src/tools/handlers/shell_spec.rs),
// word for word: exec_command's says "in a PTY" though a command gets one
// only with tty, as the parameter's own description says. The parameters
// are the ones Codex keeps with no sandbox and one environment: cmd,
// workdir, tty, shell, login, yield_time_ms and max_output_tokens. A call
// is checked against all of them; a model may be offered fewer (Offer).
// strict is false, as in Codex: the optional parameters may be left out.
var (
	execCommandSpec = execCommandTool(execParams{tty: true, shell: true, login: true, why: true})
	writeStdinSpec  = codexapi.Tool{
		Type: "function", Name: "write_stdin", Strict: false,
		Description: "Writes characters to an existing unified exec session and returns recent output.",
		Parameters: json.RawMessage(`{"type":"object","properties":{` +
			`"session_id":{"type":"number","description":"Identifier of the running unified exec session."},` +
			`"chars":{"type":"string","description":"Bytes to write to stdin. Defaults to empty, which polls without writing."},` +
			`"yield_time_ms":{"type":"number","description":"Wait before yielding output. Non-empty writes default to 250 ms and cap at 30000 ms; empty polls wait 5000-300000 ms by default."},` +
			`"max_output_tokens":{"type":"number","description":"Output token budget. Defaults to 10000 tokens; larger requests may be capped by policy."}` +
			`},"required":["session_id"],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(unifiedexec.DataSchema), // Lesson 70
	}
)

// execParams are the parameters exec_command may do without.
type execParams struct {
	tty, shell, login, why bool
	must                   bool // it may not do without why, says the schema
}

// execCommandTool is exec_command's description, with the parameters in p;
// without tty, it says no word of a PTY either.
func execCommandTool(p execParams) codexapi.Tool {
	in, tty, sh, why := "", "", "", ""
	if p.tty {
		in = " in a PTY"
		tty = `"tty":{"type":"boolean","description":"True allocates a PTY for the command; false or omitted uses plain pipes."},`
	}
	if p.shell {
		sh = `"shell":{"type":"string","description":"Shell binary to launch. Defaults to the user's default shell."},`
	}
	if p.login {
		sh += `"login":{"type":"boolean","description":"Request login-shell startup. Omit to inherit."},`
	}
	required := `"cmd"`
	if p.must {
		required += `,"justification"`
	}
	if p.why { // Lesson 110: Codex has a justification too, of a command that is to run without the sandbox
		why = `"justification":{"type":"string","description":"` + whyAsked + `"},`
	}
	return codexapi.Tool{
		Type: "function", Name: "exec_command", Strict: false,
		Description: "Runs a command" + in + ", returning output or a session ID for ongoing interaction.",
		Parameters: json.RawMessage(`{"type":"object","properties":{` +
			`"cmd":{"type":"string","description":"Shell command to execute."},` +
			`"workdir":{"type":"string","description":"Working directory for the command. Defaults to the turn cwd."},` +
			tty + sh + why +
			`"yield_time_ms":{"type":"number","description":"Wait before yielding output. Defaults to 10000 ms; effective range is 250-30000 ms."},` +
			`"max_output_tokens":{"type":"number","description":"Output token budget. Defaults to 10000 tokens; larger requests may be capped by policy."}` +
			`},"required":[` + required + `],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(unifiedexec.DataSchema), // Lesson 70
	}
}

// Offer is t as the model of a turn gets it. exec_command loses its tty
// parameter if the model gets no terminals: Codex takes it out when its
// feature unified_exec_tty is off (ExecCommandHandler's spec). Lesson 51.
// It has shell and login if sh runs the commands in the user's shell;
// login not if there are to be no login shells: Codex leaves it in, for
// calls it then refuses. Lesson 54. Any other tool, a program's own
// exec_command included, is t as it is.
func Offer(t codexapi.Tool, noTTY bool, sh usershell.Commands) codexapi.Tool {
	return offer(t, noTTY, sh, false)
}

// OfferAsked is Offer in a session whose user is asked before commands run:
// exec_command has a parameter for why, and has to have it, as the model is
// told: while it was optional, gpt-6-luna gave none for five commands out of
// five. A command that comes without is asked about all the same. Lesson 110.
func OfferAsked(t codexapi.Tool, noTTY bool, sh usershell.Commands) codexapi.Tool {
	return offer(t, noTTY, sh, true)
}

func offer(t codexapi.Tool, noTTY bool, sh usershell.Commands, why bool) codexapi.Tool {
	if isOwnExec(t) {
		known := sh.User.Known()
		return execCommandTool(execParams{tty: !noTTY, shell: known, login: known && !sh.NoLogin, why: why, must: why})
	}
	return t
}

func isOwnExec(t codexapi.Tool) bool {
	return t.Name == execCommandSpec.Name && bytes.Equal(t.Parameters, execCommandSpec.Parameters)
}

// OfferListed is Offer in a session where commands on list run without the user being
// asked (Lesson 111), and all others with it, if asked, or not at all. exec_command says
// so, and says which, for the model writes what the user has to read: told nothing, it
// puts git status behind three looks, and the user is asked about all four.
//
// Who agrees to the others is not said here: that changes with the approval policy, and
// the tools are what a request begins with (Lesson 113, package permissions). asked is
// whether somebody is there who may be asked, as long as the session runs; the policy may
// be never all the same.
func OfferListed(t codexapi.Tool, noTTY bool, sh usershell.Commands, list *readonly.List, asked bool) codexapi.Tool {
	own, names := isOwnExec(t), list.Names()
	t = offer(t, noTTY, sh, asked)
	if !own || len(names) == 0 {
		return t
	}
	git := ""
	if !slices.ContainsFunc(names, func(name string) bool { return name == "git" || strings.HasPrefix(name, "git ") }) { // a program's own list
		git = "git (git status too), "
	}
	names = together(names, "git")
	t.Parameters = bytes.Replace(t.Parameters, []byte(whyAsked), []byte(whyListed), 1)
	t.Description += " A line runs at once if all it does is look: only " + strings.Join(names, ", ") + ", with plain words and quotes, joined with ; && || |." +
		" Any other needs the user's go-ahead, and they have to read all of it. So do not put " + git + "a glob, $, a loop, or what changes something in one line with looks: make it two calls."
	return t
}

// together is names with those of program's that are two words as one: git (status, diff). Lesson
// 112.
func together(names []string, program string) []string {
	var all, second []string
	at := 0
	for _, name := range names {
		if word, ok := strings.CutPrefix(name, program+" "); !ok {
			all = append(all, name)
		} else if second = append(second, word); len(second) == 1 {
			at = len(all)
		}
	}
	if len(second) == 0 {
		return names
	}
	return slices.Insert(all, at, program+" ("+strings.Join(second, ", ")+")")
}

// What the model reads of justification. It is to give one each time, with a list too:
// told to leave it empty for a line that runs at once, it left it empty for the others as
// well.
const (
	whyAsked  = "The user is asked before a command runs. In one short sentence, in their language: what this one changes, and why it is needed. They read it above the command itself."
	whyListed = "In one short sentence, in the user's language: what this one does, and why it is needed. If the user is asked about the line, they read it above the command itself."
)

// ttyError is an error in Codex's own words, which end in a full stop.
type ttyError string

func (e ttyError) Error() string { return string(e) }

// errNoTTY is what a call that asks for a terminal gets when there are to
// be none. Codex's words (core/src/tools/handlers/unified_exec/preparation.rs).
const errNoTTY = ttyError("TTY execution is disabled by config; omit `tty` or set it to false.")

// IsShell says whether name is one of the tools that run commands,
// exec_command and write_stdin: the ones a model whose catalog entry says
// shell_type "disabled" does not get.
func IsShell(name string) bool { return name == "exec_command" || name == "write_stdin" }

// errNoTerminals is what a call gets in a turn whose session runs no
// commands.
var errNoTerminals = errors.New("this session runs no commands")

type execCommand struct{}

type execArgs struct {
	Cmd             string  `json:"cmd"`
	Workdir         string  `json:"workdir"`
	TTY             bool    `json:"tty"`
	Shell           string  `json:"shell"`
	Login           *bool   `json:"login"`
	Justification   string  `json:"justification"` // Lesson 110
	YieldTimeMS     *uint64 `json:"yield_time_ms"`
	MaxOutputTokens *uint   `json:"max_output_tokens"`
}

func (execCommand) Spec() codexapi.Tool { return execCommandSpec }

func (t execCommand) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.Text, err
}

// HandleParts gives the answer twice: as the text the model reads, and as
// data for a script (Lesson 70).
func (execCommand) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	var none codexapi.Result
	start := time.Now()
	var args execArgs
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return none, err
	}
	m := call.Turn.Terminals
	if m == nil {
		return none, errNoTerminals
	}
	if args.TTY && call.Turn.NoTTY {
		return none, errNoTTY
	}
	sh, login, err := call.Turn.Shell.ForCall(args.Shell, args.Login) // Lesson 54
	if err != nil {
		return none, err
	}
	// A relative workdir is the turn's cwd's; an absolute one replaces
	// it. Codex: resolve_cwd (core/src/tools/handlers/unified_exec.rs).
	dir := within(call.Turn.Cwd, args.Workdir)
	if patch.Bare(args.Cmd) {
		return none, patch.ErrBare
	}
	// A command that only applies a patch needs no shell: done here, the
	// turn's diff has it (Lesson 57). That there is no such directory is
	// for the shell to say.
	if text, cd, ok := patch.FromShell(args.Cmd); ok && isDir(within(dir, cd)) {
		out, err := runPatch(ctx, call.Turn, within(dir, cd), text)
		return codexapi.Result{Text: out, Data: unifiedexec.Data{Output: out, ExitCode: new(int), WallTimeSeconds: time.Since(start).Seconds()}}, err
	}
	c := unifiedexec.Command{Line: args.Cmd, Dir: dir, TTY: args.TTY,
		Env: call.Turn.Env, ThreadID: call.Turn.ThreadID, CallID: call.ID, Permissions: call.Turn.Permissions, // Lessons 53 and 119
		With:  approval.Of(ctx).With, // Lesson 112
		Shell: sh, Login: login, Wash: call.Turn.Wash, Screen: call.Turn.Screens}
	if login {
		c.Snapshot = call.Turn.Shell.Snapshots.Ready(dir)
	}
	if err := call.Turn.caged(ctx, &c); err != nil { // Lesson 120
		return none, err
	}
	// All it writes is saved, for the answer may have only a part of it. But not
	// what it reads out of a saved output: that is there already, and running the
	// command again, for less of it, costs nothing. Lesson 92.
	if c.FromSaved = call.Turn.Outputs.Named(args.Cmd) || call.Turn.Outputs.Has(dir); !c.FromSaved {
		c.Log = call.Turn.log()
	}
	done := call.Turn.Diff.Command(dir, args.Cmd) // Lesson 57: what it changes
	out, err := m.Run(ctx, c, yieldOf(args.YieldTimeMS, unifiedexec.DefaultExecYield))
	defer out.Done()
	done(out.SessionID != 0)
	if ctx.Err() != nil {
		return codexapi.Result{Text: stopped(time.Since(start), out.SessionID)}, nil
	}
	if err != nil {
		return none, fmt.Errorf("exec_command failed: %w", err)
	}
	return answer(ctx, out, args.MaxOutputTokens, call.Turn), nil
}

// answer is out for the model, and for a script. Whoever asked is told of a file
// with all of it, in what it gets; the other is not there to read it (Lesson
// 92).
func answer(ctx context.Context, out unifiedexec.Output, maxTokens *uint, turn Turn) codexapi.Result {
	limit := maxTokensOf(maxTokens)
	var r codexapi.Result
	text, data := out, out
	if forScript(ctx) {
		data.Reader = turn.Reader
	} else {
		text.Reader = turn.Reader
	}
	r.Text, r.Cut = text.Read(limit, turn.Truncation)
	if maxTokens == nil {
		r.Data = data.Data(nil)
	} else {
		r.Data = data.Data(&limit)
	}
	return r
}

// within is the directory name stands for, in dir; dir itself for "".
func within(dir, name string) string {
	switch {
	case name == "":
		return dir
	case filepath.IsAbs(name):
		return name
	}
	return filepath.Join(dir, name)
}

// absolute is dir, "" the directory the program is in, as whoever is asked is to
// see it. Lesson 110.
func absolute(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// isDir says whether dir is a directory: "" is the one the program is in.
func isDir(dir string) bool {
	info, err := os.Stat(cmp.Or(dir, "."))
	return err == nil && info.IsDir()
}

// stopped is what a call answers when the turn is stopped while it waits.
// The first two lines are Codex's; the engine writes them for it, telling
// exec_command from the other tools by name (stopped_response in
// core/src/tools/parallel.rs). kcodex adds the session, when the
// command still runs: Codex leaves it out, and the model then knows of a
// command it cannot poll nor stop.
func stopped(took time.Duration, session int) string {
	s := fmt.Sprintf("Wall time: %.1f seconds\naborted by user", took.Seconds())
	if session != 0 {
		s += "\n" + unifiedexec.RunsOn(session)
	}
	return s
}

type writeStdin struct{}

type writeArgs struct {
	SessionID       int     `json:"session_id"`
	Chars           string  `json:"chars"`
	YieldTimeMS     *uint64 `json:"yield_time_ms"`
	MaxOutputTokens *uint   `json:"max_output_tokens"`
}

func (writeStdin) Spec() codexapi.Tool { return writeStdinSpec }

func (t writeStdin) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.Text, err
}

func (writeStdin) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	var none codexapi.Result
	var args writeArgs
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return none, err
	}
	m := call.Turn.Terminals
	if m == nil {
		return none, errNoTerminals
	}
	out, err := m.Write(ctx, args.SessionID, args.Chars, yieldOf(args.YieldTimeMS, unifiedexec.DefaultWriteYield))
	if err != nil {
		return none, fmt.Errorf("write_stdin failed: %w", err)
	}
	defer out.Done()
	return answer(ctx, out, args.MaxOutputTokens, call.Turn), nil
}

// yieldOf is ms milliseconds, or def if the model did not say.
func yieldOf(ms *uint64, def time.Duration) time.Duration {
	if ms == nil {
		return def
	}
	return time.Duration(min(*ms, uint64(time.Hour/time.Millisecond))) * time.Millisecond // clamped later anyway
}

// maxTokensOf is n, or, if the model did not say, as many as it keeps of a
// tool's output, however many that are. 0 is 0: an answer with no output, only
// the header.
//
// Codex has 10,000 for a model that did not say, whatever the catalog and the
// config have: a user who raises tool_output_token_limit finds commands cut
// where they were (openai/codex#64408). So had kcodex, up to Lesson 91.
func maxTokensOf(n *uint) int {
	const all = math.MaxInt32
	if n == nil {
		return all
	}
	return int(min(*n, all))
}
