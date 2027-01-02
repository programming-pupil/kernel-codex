package session

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/declared"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/handoff"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/quota"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/turndiff"
	"github.com/programming-pupil/kernel-codex/userinput"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// SubmissionCapacity is how many submissions can wait in the queue. When
// it is full, the next submitter waits: the queue pushes back on whoever
// sends too fast. Codex's is 512 too (SUBMISSION_CHANNEL_CAPACITY).
const SubmissionCapacity = 512

// Config is what a session needs.
type Config struct {
	// Engine is how each turn runs. Its Notify is not used: what the
	// engine reports goes to the event queue.
	Engine engine.Config
	// Instructions, if not "", is a developer message recorded once,
	// before the first turn.
	Instructions string
	// InstructionsNow, if not nil, are the instructions the session would
	// start with now, with the config c on the model m: once they are others
	// than the model was told last, it is told these. nil: it goes on with
	// those it has, whatever they are. Lesson 84.
	InstructionsNow func(c *Config, m models.Info) string
	// DeveloperInstructions, if not "", are the user's own, which add to
	// Instructions: a developer message after them, before the rest of what
	// the model is told of where it works. A session that goes on from another
	// one's history is told what is another by now (fragment.ForUser). Lesson
	// 82.
	DeveloperInstructions string
	// CompactPrompt, if not "", asks for the summary of the conversation in the
	// place of compact.DefaultPrompt (StartCompact). Lesson 95.
	CompactPrompt string
	// CompactBy is who makes the conversation short, "" for the model. Lesson 102.
	CompactBy compact.By
	// AutoCompact says when the session makes the conversation short by itself.
	// Lesson 96.
	AutoCompact compact.When
	// ManagedInstructions, if not "", are an administrator's, for everyone: a
	// developer message of their own, after all the rest that is told before
	// the user speaks (fragment.ForAdmin). Lesson 82.
	ManagedInstructions string
	// CacheKey, if set, says under which key the server is to keep the
	// requests of the session with this id in its prompt cache
	// (model.Prompt.CacheKey); "": under none. nil: the id is the key, so
	// the session finds what it sent, also once it is resumed, and nothing
	// of another's. It is asked once, as the session starts. Lesson 77.
	CacheKey func(id string) string
	// Admit, if set, is asked for room before each turn's task runs:
	// room shared with other sessions, say. It returns a release, called
	// once the task is over, or an error: then the task does not run. It
	// is asked in the turn's own goroutine, after TurnStarted, so the
	// loop never waits on it; it must return once ctx ends. Codex's
	// AgentTurnAdmission is asked the same way (core/src/tasks/
	// admission.rs); when there is no room, it says so (AgentLimitReached)
	// rather than wait for some. The release must return soon: input that
	// comes for a turn that is finishing waits for it (Lesson 12).
	Admit func(ctx context.Context, turnID string) (release func(), err error)
	// InstantInterrupt, if set, makes input steered into a turn stop it
	// waiting for the reply on its way: the next request carries the input
	// at once (engine.Config.Preempt). If not, the input waits for the
	// reply, as in Lesson 12. Codex's instant_interrupt feature does the
	// same; it is marked under development there, yet on by default.
	// Lesson 14.
	InstantInterrupt bool
	// NoTTY keeps terminals from the model: exec_command loses its tty
	// parameter, and a call with it is refused. Codex's unified_exec_tty
	// feature, off. Lesson 51.
	NoTTY bool
	// CommandEnv is where the environment of the commands comes from, the
	// model's and the user's: the variables the program has, and what of
	// them its policy lets a command see. The zero Env: all of them.
	// Lesson 53.
	CommandEnv shellenv.Env
	// Shell is the user's shell: the commands, the model's and the user's,
	// run in it, as login shells, and the model may ask for another. The
	// zero Shell: /bin/sh -c, and no startup file is read. NoLoginShell
	// has the model's run in shells that are not login shells: Codex's
	// allow_login_shell, off. Lesson 54.
	Shell        usershell.Shell
	NoLoginShell bool
	// SnapshotDir, if not "", is where the session keeps its snapshots of
	// what the startup files of Shell set up, for the commands to source
	// instead of reading the files each time. Codex's shell_snapshot
	// feature. Lesson 54.
	SnapshotDir string

	// OutputsDir, if not "", is where the session saves the outputs its model
	// gets a part of, in a folder of its own (spill.Folder), OutputLimits how
	// much of them. OutputsFrom are the folders of the sessions it was forked
	// from: what those saved it may read too. They stay as the session ends, for
	// whoever resumes it; without a Rollout nobody can, and they go. Lesson 92.
	OutputsDir   string
	OutputLimits spill.Limits
	OutputsFrom  []string
	// WashOutputs has the model read what commands write, the user's too, the way
	// a person would have seen it in the end: no progress that was drawn over, no
	// codes, and lines that are the same once (package wash). The user gets it as
	// it came, and so does a script. Lesson 93.
	WashOutputs bool
	// Screens has the model read, of a program that fills the screen of its terminal, an
	// editor or a menu, what is on it when a call ends; not what it wrote to draw it
	// (package vt). A script gets that. Lesson 94.
	Screens bool
	// ShortenOutputs has what tools returned long ago give way to a few lines, and the
	// path of a file with all of it (package shorten): where OutputsDir is. Lesson 101.
	ShortenOutputs bool
	// FitOutputs has the model get no more of a tool's output than there is room for before
	// the conversation is made short. Lesson 106.
	FitOutputs bool
	// TellRemaining has the model told once that little more goes into the conversation, from
	// AutoCompact.Remind on. Lesson 106.
	TellRemaining bool
	// AskTimeout is how long a question of the model's waits for the
	// user's answer (UserInputRequested); past it the turn goes on, and
	// the model reads that nobody answered. 0: as long as it takes, which
	// is for a client whose user is there. Codex's core waits as long as
	// it takes; its TUI counts down, two minutes in all, where a question
	// does not block. Lesson 61.
	AskTimeout time.Duration
	// DynamicToolTimeout is how long a call to a tool of the host's waits
	// for its result (DynamicToolCall); past it the turn goes on, and the
	// model reads that the tool may have done what it was called for. 0:
	// as long as it takes, as Codex does, where a turn whose host lost the
	// call hangs until it is stopped (its issue 68444). Lesson 66.
	DynamicToolTimeout time.Duration
	// HostTools are the host's tools the session starts with, as the host
	// described them; those of Engine that run them are made of these.
	// ReplaceHostTools puts others in their place. Lesson 67.
	HostTools []dynamic.Tool
	// toolsets counts how often it did: a turn sees by it that the tools
	// of its next request are others.
	toolsets int
	// windows is what the session learned of how much its models take. Lesson 97.
	windows *windows
	// server is what the session knows of what its server does not read: NotRead, and what it
	// has said since. Lesson 108.
	server *dialect.Memory
	// ago is for tests: how long ago a time was, by a computer that sleeps, or whose clock was
	// set. nil: since. Lesson 105.
	ago func(time.Time) time.Duration
	// Clock is what the model reads the time from, with clock.curr_time.
	// nil: the system's. Lesson 68.
	Clock clock.Clock
	// TimeReminder, if more than 0, tells the model the time before a
	// request, unless it was told less than that long ago: a message of
	// its own, after all the others. 0: never. Lesson 68.
	TimeReminder time.Duration
	// Environment, if set, tells the model where it works: in Cwd, in Shell,
	// on which system, on what day by Clock. Before the user's first words,
	// and again what of it has changed since. nil: it is not told. Lesson 80.
	Environment *environment.Config
	// AgentsMD, if set, tells the model the rules that hold in Cwd, the user's
	// and the project's: before the environment, and the user's first words;
	// and again once they are others. nil: no file is looked for. Lesson 81.
	AgentsMD *agentsmd.Config
	// UntrustedAsMessages: what the program brings and does not vouch for goes
	// in messages of the user's, between marks, not as the output of a tool
	// (package hostcontext). Lesson 82.
	UntrustedAsMessages bool
	// TellCommands tells the model which of the commands it left running run
	// on, and which exited, once that is not as it was last told
	// (worldstate.Commands). Lesson 83.
	TellCommands bool
	// TellSources tells the model in the conversation where the tools come
	// from that it has to look for (toolsearch.Sources), and not in the
	// description of tool_search, at the head of every request. Lesson 84.
	TellSources bool
	// IncrementalTools has a session whose model takes it (Responses Lite)
	// tell the model of its tools in the conversation: all of them as it
	// starts, then what changes (package declared). It is for sessions the
	// model has not answered in yet; one that has its tools at the head of its
	// requests keeps them there, and one that has them in its history does,
	// whatever this says. Lesson 85.
	IncrementalTools bool
	// IncrementalExecTools: in a session that tells of its tools in the
	// conversation, a model that has exec alone is told of the pieces of exec's
	// description that changed, not given exec anew. Lesson 86.
	IncrementalExecTools bool
	// Warnings are what whoever started the session has to say of it, a
	// tool it had that it does not have any more, say. Its first regular
	// turn starts with them, a Warning event each: that is where a client
	// reads. Lesson 66.
	Warnings []string

	// Approvals says whether somebody is asked before a call runs that changes
	// something, ApprovalTimeout how long it waits for them; past it the call
	// does not run, the turn goes on, and the model reads why. 0: as long as it
	// takes. The zero Approvals: nobody is, and every call runs, as if they had agreed to it. Lesson 110.
	Approvals       Approvals
	ApprovalTimeout time.Duration
	// ReadOnly are the commands that run without anybody being asked, for they only look;
	// nil: none does. Lesson 111.
	ReadOnly *readonly.List
	// Rules are the user's for commands, and come before ReadOnly and before the user: what
	// one allows runs, what one forbids does not, and what one wants asked about is, each
	// time. With ApprovalsOff too: every call runs then but those that a rule stops. nil:
	// there are none. They are read by whoever starts the session, once. Lesson 115.
	Rules *execpolicy.Policy
	// Remember is where what the user says yes to from now on is kept, and read from: what
	// they said before counts too, in a session with nobody to ask as well. nil: there is no
	// such yes. Keeps says for which commands it is to be had; nil: remember.Known. Lesson 116.
	Remember remember.Keeper
	Keeps    *remember.Table
	// Permissions say what the model may read and write, with the tools that open files
	// themselves: what is shut stays so, whoever agrees. nil: nothing is held back, as before
	// there were any. Lesson 118. What a command opens once it runs the system keeps to them, if there
	// is a sandbox here. Lesson 120.
	Permissions *door.Permissions
	// Cages says what there is of sandboxes. nil: what this machine has (cage.Here). Lesson 120.
	Cages func() cage.System
	// PermissionsFor are those of another name, for a session that is to go by them from its next turn on
	// (Settings.Permissions), or the error that says why it may not. They are the same each time it is asked for one
	// name. nil: there are no others. Lesson 119.
	PermissionsFor func(name string) (*door.Permissions, error)
	// TellPermissions has the model told what runs at once, what the user is asked about,
	// and what they agreed to already; and told anew once any of it is different. Not set,
	// it finds out by trying, and what it was told before is taken back. Lesson 113.
	TellPermissions bool
	// Approval and Cwd are the approval policy and the working directory
	// the session starts with; with Engine.ModelName and the effort of
	// Engine.Reasoning, they are its Settings, which UpdateSettings
	// changes as it runs. "": ApprovalOnRequest, and the working
	// directory of the process. Lesson 23.
	Approval string
	Cwd      string
	// Check, if set, says whether settings may be changed to these: the
	// admin's rules, say, the models one may use (Lesson 20). An error
	// refuses the change, whole, and says why. It is asked for every
	// change, besides kcodex's own rules (Settings.Check), not for the
	// settings the session starts with: those are the program's to get
	// right. Codex checks each change against the requirements the same
	// way (StepSettings::apply, core/src/session/step_settings.rs). It
	// must be quick: the loop waits for it. Lesson 23.
	Check func(Settings) error

	// Lookup, if set, is the catalog's entry for a model (package
	// models). Each turn looks up the model it asks for, and decides from
	// its entry what its requests send (Params): a turn after the model
	// changed follows the new model's entry. If not set, requests send
	// the settings as they are, as before Lesson 24. Codex looks up the
	// model the same way, each time the model changes
	// (TurnContext::with_model), and builds each request from its entry.
	Lookup func(model string) models.Info
	// Models, if set, is the catalog kept up to date from the server
	// (Lesson 34); Lookup reads it. A reply that comes with the ETag of
	// the catalog in force (codexapi.ModelsETag) has it checked on the
	// side: the turn does not wait. A catalog the server sent puts the
	// settings back within what the model's entry offers (models.Info.Fit),
	// for the next turn on, and SettingsApplied says so. Codex does both:
	// refresh_if_new_etag, in the turn; model_catalog_settings::apply, in
	// its submission loop.
	Models *models.Manager
	// Verbosity is the verbosity to ask for: "low", "medium", "high"; "":
	// the model's default. Not a setting: Codex too keeps model_verbosity
	// for the life of the session (ModelClient). Lesson 24.
	Verbosity string

	// ID, if not "", is the session's id; "": a new one, a UUID that
	// begins with the time (ids.NewV7), as Codex names its threads.
	// InstallationID is the installation's (config.InstallationID), ""
	// for none. Each request of a turn carries both, with the turn's id
	// (model.Metadata). Lesson 30.
	ID             string
	InstallationID string
	// Metadata is the program's own (model.Metadata.Extra): each request
	// carries it too. Lesson 30.
	Metadata map[string]string

	// Provider is who the requests go to, by the id its config has: it goes
	// with each request in the account (Spent), for a price is the
	// provider's. "": OpenAI. Lesson 89.
	Provider string
	// NoCompaction says that the provider's server is not known to make conversations short
	// (provider.Info.Compacts). What another provider's made it is not sent. Lesson 103.
	NoCompaction bool
	// NotRead is what the provider's server does not read of a conversation, as far as is known
	// (provider.Info.NotRead): its requests have it written another way. What its API has no
	// place for goes without saying (model.Capabilities.NotRead), and the server may say more.
	// Lesson 108.
	NotRead dialect.Set
	// Limits, if set, is what is known of the limits of the account the
	// requests go out on: the clients that send them tell it
	// (codexapi.Client.Heard). The session hands on what it has to say
	// unasked, as LimitLow. It is the account's, not the session's: several
	// may have the same one. Read as the session starts. Lesson 90.
	Limits *quota.Keeper
	// OneTurn says that nobody goes on after the session's turn: nothing is begun for the
	// next (AutoCompact.Ahead). Lesson 104.
	OneTurn bool

	// PrewarmWait is how long a regular turn waits for a warmup on its
	// way (Prewarm), counted from the warmup's start; past that the turn
	// goes on without it. 0: DefaultPrewarmWait. Lesson 33.
	PrewarmWait time.Duration
	// Access says which access program each turn asks for, if any: worked
	// out as the turn starts, from the model it asks (AccessPrograms.For).
	// The zero AccessPrograms asks for none. Lesson 37.
	Access AccessPrograms
	// WebSearch is how the model may search the web. The zero Config: it
	// may not. With the tool the server runs (Lesson 63); or, for a model
	// asked through Responses Lite, which has none of those, with web.run
	// (tools.WebRun, among Engine's tools), if there is a Searcher. Without
	// one the caller's Lookup says there is no Lite.
	WebSearch websearch.Config
	// Searcher is who searches for web.run: a server with that service.
	// nil: the session has no web.run. Lesson 64.
	Searcher Searcher
	// ImageGen is how the model has pictures made, with tools.ImageGen,
	// among Engine's tools, and Drawer who makes them: a server with that
	// service. With a nil Drawer the model does not get the tool, nor in a
	// turn whose model takes no pictures. Lesson 69.
	ImageGen imagegen.Config
	Drawer   Drawer
	// ToolSearchFrom is how many bytes the descriptions of the tools that
	// may wait (tools.Deferred) must take together for the model to look
	// for them, with tools.ToolSearch, among Engine's tools, instead of
	// having them in every request. 0: DefaultToolSearchFrom. Below 0: it
	// never has to. Lesson 65.
	ToolSearchFrom int
	// ToolMode is how the model gets its tools, if tools.CodeMode is among
	// Engine's: models.ToolModeDirect, without it; ToolModeCodeMode, with
	// it beside them; ToolModeCodeModeOnly, in it. "": as the model's
	// catalog entry says, else beside them (toolMode). Lesson 71.
	ToolMode string
	// ScriptHost is what the scripts of tools.CodeMode have a process of
	// their own by; nil: they run in this one. Read as the session starts.
	// Lesson 74.
	ScriptHost *codemode.Host
	// Rollout, if set, is where the session writes itself down: the items
	// of its history and a few of its events, each before anyone hears of
	// it. The file is made as the first turn starts; the session closes
	// it as it shuts down. Read as the session starts: a Refresh does not
	// change it. nil: nothing is written. Lesson 38.
	//
	// A threadstore.Thread: a rollout.Recorder writes the file, the
	// store's Create and Resume hand one out; whatever keeps the lines,
	// the session writes them the same way. Lesson 43.
	Rollout threadstore.Thread
	// Reread, if set, reads back what is kept of session id, while it is open: a Store's
	// Load. nil: the session reads the file at Rollout's Path. Lesson 103.
	Reread func(id string) (*rollout.Saved, error)
	// Restored, if set, is a session read back from its file (Restore):
	// the session goes on from it, with its id (ID is not used), its
	// history and its turn ids. Instructions are not recorded again: the
	// history has them already. Rollout, if set, is to write on at the
	// end of the same file (rollout.Resume). Lesson 39.
	Restored *Restored
	// Pinned, if its Model is set, is the effort the session's requests
	// send at the top level from its first turn on, as if its first turn
	// had pinned it: a fork takes over the pin of the session it forks,
	// open in the process (Session.Pinned). Lesson 45.
	Pinned Pinned
	// HandedOff, if not nil, is what the session was opened with, from another one: the model
	// is told of it before the user's first words, and again whenever the conversation has it
	// no more. Lesson 109.
	HandedOff *handoff.Brief
}

// Session is a conversation run by a goroutine of its own, the loop. A
// client talks to it only through the two queues: it submits, and it
// reads events. Codex's Session runs submission_loop the same way; a
// CodexThread is what a client holds.
type Session struct {
	id string // Lesson 30
	// cfg is the config in force: each turn takes a copy as it starts
	// (turnContext), and keeps it to its end. Refresh puts another in
	// its place. Lesson 21.
	cfg atomic.Pointer[Config]
	ids atomic.Int64 // the last submission id handed out

	sq       chan submission // the submission queue
	events   *eventQueue     // the event queue
	turnDone chan turnResult // a turn's goroutine reports back to the loop
	done     chan struct{}   // closed when the loop has stopped

	// Only the loop touches active, and only the task in it touches the
	// history, through its permit. Once the loop has taken the permit
	// back, it closes the turn's books in the history (abortTurn).
	active *activeTurn
	// goesBy is the name of the permissions that the last turn went by. Only the loop touches it. Lesson 119.
	goesBy  string
	history history.History
	// pin is the effort the requests send at the top level, while the
	// effort changes through configuration_update items (Lesson 24). Only
	// the turn running touches it, and a warmup, when none runs.
	pin effortPin
	// warm is the warmup on its way, or done, that the next regular turn
	// takes over (Lesson 33). Only the loop touches it.
	warm *warmup
	// catalog says the server sent a catalog, for the loop to fit the
	// settings to it; one value stands for any number. unwatch ends the
	// watch. Lesson 34.
	catalog chan struct{}
	unwatch func()
	// unlimit ends the watch of Config.Limits. Lesson 90.
	unlimit func()
	// checks are the checks of the catalog against a reply's ETag that the
	// turns started on the side; shutdown waits for them. Lesson 34.
	checks sideChecks
	// besides are the commands the user typed that run beside a turn, and
	// besideDone is where each reports back to the loop when it is over.
	// Only the loop touches besides. Lesson 52.
	besides    []*beside
	besideDone chan besideResult
	// last is the model that answered last, and the usage of its
	// reply: the next turn on another model checks that the
	// history fits. Only the turn running touches it, through its permit,
	// as the history. Lesson 35.
	last lastTurn
	// account is what the session has used. Lesson 89.
	account account
	// lastTools is about what the tools took of what last counts. Written and
	// read with it. Lesson 88.
	lastTools int64
	// kept is what the server has of the conversation in its cache: when it was sent it last, in
	// a request or a warmup. Zero: never, or nobody knows. It is read and written as last is.
	// Lessons 101 and 105.
	kept promptcache.Kept
	// lastBeside are the tools that went beside the conversation then, for the server reads
	// them first; nil: nobody knows, or none did. Lesson 101.
	lastBeside []codexapi.Tool
	// lastRead is what the server has read of it by then. Lesson 104.
	lastRead lastRead
	// absent are the models that cannot be asked for a summary any more. Lesson 98.
	absent absent
	// unsealed are the models with which the server, asked to make the conversation short,
	// did something else, or did not know what that is: it is not asked again with them. For
	// this session only, and not in its file: the next may have another server. Lesson 102.
	unsealed absent
	// inWords: what the server made could not be opened once, in this session, and the model
	// writes all summaries from then on, whatever Config.CompactBy says. A user who goes back
	// and forth between two models would pay for the whole of the conversation each time. For
	// this session only, and not in its file. Lesson 103.
	inWords atomic.Bool
	unread  unread // what the server could not open. Lesson 103
	// sealedBy is who made what the server made of the conversation; nil: it made nothing of
	// it, or nobody said who. Written and read as last is. Lesson 103.
	sealedBy *rollout.SealedBy
	// window counts how often a summary took the place of the conversation: 0,
	// it did not yet; dropped, how many of the user's messages went by that.
	// Written and read as last is. Lesson 95.
	window  int64
	dropped int
	// ahead is the summary that is written on the side, if there is one. Lesson 104.
	ahead ahead
	// rest is what the loop does while nobody is there. Only the loop touches it. Lesson 105.
	rest rest
	// rec writes the session down, if set (Config.Rollout); closeErr is
	// what closing it said, for ShutdownAndWait. Lesson 38.
	rec      threadstore.Thread
	closeErr error
	// resumed is the model that answered last in the file, until the
	// first regular turn after the resume starts: if it asks another, it
	// warns. Only the loop touches it. Lesson 39.
	resumed string
	// warnings is Config.Warnings, until a regular turn starts (Lesson
	// 66).
	warnings []string
	// open is the turn the file of a resumed session left open, until a
	// turn starts: RecoverTurn goes on with it, and with no other. Only
	// the loop touches it. Lesson 40.
	open *openTurn
	// terminals are the commands the model started (exec_command) that
	// keep running past their call: the session's, not a turn's, so the
	// next turn can poll them. Stopping a turn leaves them running;
	// CleanBackgroundTerminals and the end of the session stop them.
	// Codex keeps them in its session too (unified_exec_manager).
	// Lesson 50.
	terminals *unifiedexec.Manager
	// snapshots are the session's (Lesson 54): nil until a turn, or the
	// session's start, has one taken. Only the loop touches it. noSnapshot
	// tells the loop why one could not be taken.
	snapshots  *usershell.Snapshots
	noSnapshot chan error
	// rules reads the user's and the project's rules, for all the session's
	// turns; nil without Config.AgentsMD. Lesson 81.
	rules *agentsmd.Reader
	// host is what calls to the host's tools have to pass. Lesson 67.
	host hostGate
	// outputs are the ones the model got a part of. nil: they are not saved.
	// Lesson 92. passing: nothing is kept of the session, and they go with it.
	outputs *spill.Folder
	passing bool
	// cells are the scripts the model started (exec) that may run past
	// their call, and their turn, and floor is what keeps their calls and
	// the model's from running together when they must not: both are the
	// session's. Interrupt stops the scripts, CleanBackgroundTerminals
	// does, and the end of the session. Lesson 72.
	cells *tools.Cells
	// approvals is what the user agreed to, and what they are asked. Lesson 110.
	approvals *consents
	// once is what the user has been told of the sandbox. Lesson 120.
	once  *toldOnce
	floor *engine.Floor
	// startedHere are the notes this session made of what it has going, for a
	// conversation made short. Lesson 99.
	startedHere startedNotes
	// beforePermit is for tests: permit.before of the turns that start. Lesson 99.
	beforePermit func()
	// notices is what they say while nobody waits for them. Lesson 73.
	notices notices
	// late are what the turns that are over wait for, by turn, while a
	// script runs: it may have been started in one of them, and call the
	// host's tools as that turn's. Only the loop touches it. Lesson 72.
	late map[string]*waits
}

// Op is an operation a client submits, other than user input: a control
// operation. Codex's Op has 35 kinds; kcodex has a few so far.
type Op interface{ isOp() }

// Shutdown ends the session: it stops the turn running, if any, as
// Interrupt does, sends ShutdownComplete, the last event, and closes the
// event queue. Codex's Op::Shutdown does the same: the turn is aborted as
// interrupted, and ShutdownComplete follows.
type Shutdown struct{}

func (Shutdown) isOp() {}

// Interrupt stops the turn running, and only the turn: the session goes
// on. The scripts that the model has running stop with it, those of earlier
// turns too (Lesson 72): what they do is the model's work, and the user has
// had enough of it. The turn's last event is TurnAborted, out before the loop takes
// the next submission, so a StartTurn submitted right after Interrupt
// finds the slot free. With no turn running, Interrupt does nothing and
// sends no event. Codex's Op::Interrupt is the same: it names no turn,
// and on an idle session it stops nothing.
type Interrupt struct{}

func (Interrupt) isOp() {}

// RunUserShellCommand runs a command the user typed, without the model: in
// Codex's TUI, a line that starts with "!". If no turn is running, it
// takes a turn of its own, whose id is the submission's, and what it did
// goes into the history, where the model reads it in the next turn.
//
// If a turn is running, the command runs beside it (Lesson 52): no turn
// of its own, no TurnStarted. ShellStarted and ShellDone carry the id of
// the turn, and the submission's in Submission. What it did goes into the
// turn running when it is over, as steered input does (Lesson 12): a
// regular turn asks the model once more to carry it. If none runs, it goes
// into the history, for the next turn; none starts for it. Interrupting
// the turn stops it; the turn ending on its own does not. Codex's
// Op::RunUserShellCommand does the same
// (UserShellCommandMode::ActiveTurnAuxiliary).
type RunUserShellCommand struct {
	Command string
	// Timeout is how long the command may run before it is killed; 0
	// means an hour. Codex's Op has timeout_ms. Lesson 52.
	Timeout time.Duration
}

func (RunUserShellCommand) isOp() {}

// CleanBackgroundTerminals stops every command the model started that
// still runs (BackgroundTerminals), and all they started, and waits for
// them to exit. A turn running goes on; a call of it waiting on one of
// them gets its exit code. Interrupt does not stop them: a turn stopped
// leaves its commands running, for the next turn to poll. Codex's
// Op::CleanBackgroundTerminals (its TUI's /stop) is this, and its
// Op::Interrupt stops the turn alone too ("without terminating
// background terminal processes"). Lesson 50.
//
// The scripts of the model's stop first (Lesson 72): one could start the
// next command. Codex's stops commands alone.
type CleanBackgroundTerminals struct {
	done chan struct{} // closed once they exited (CleanBackgroundTerminalsAndWait)
}

func (CleanBackgroundTerminals) isOp() {}

// CleanBackgroundTerminalsAndWait submits CleanBackgroundTerminals and
// waits until the commands exited, or ctx ends. A session that ended
// meanwhile stopped them as it ended. Lesson 50.
func (s *Session) CleanBackgroundTerminalsAndWait(ctx context.Context) error {
	op := CleanBackgroundTerminals{done: make(chan struct{})}
	if _, err := s.Submit(ctx, op); err != nil {
		return err
	}
	select {
	case <-op.done:
	case <-s.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// BackgroundTerminals lists the commands the model started that the
// session keeps: the ones still running, and the ones that exited but
// whose last output and exit code no call has collected yet. Codex's TUI
// lists them with /ps. Lesson 50.
func (s *Session) BackgroundTerminals() []unifiedexec.Info { return s.terminals.List() }

// submission is one entry of the submission queue: an id, and a control
// operation, user input, or a change of settings. Codex's Submission is
// the same: its op (SubmissionOp) is an Op, or TurnInput, which only core
// can build; a change of settings is an Op there (Op::ThreadSettings).
type submission struct {
	id       string
	op       Op              // a control operation, or
	turn     *turnInput      // user input, or
	settings *settingsChange // a change of settings (Lesson 23)
}

// turnInput is user input on its way to the loop. It waits for an answer
// on reply: Codex's SubmissionOp::TurnInput carries a reply channel the
// same way.
type turnInput struct {
	mode   inputMode // start a turn, or steer the input into the running one
	turnID string    // with steerOnly: the turn to steer into
	task   task      // what to run: user input is a regularTask
	// said is the user's message, its files read, its pictures checked
	// (Lesson 60), and what the program brought with it (Lesson 82).
	said     utterance
	settings SettingsUpdate   // made if the input is taken (Lesson 23)
	reply    chan inputAnswer // room for the one answer: the loop never waits on it
}

// inputAnswer is the loop's answer to user input: what it did, or why it
// did nothing at all (a change of settings it refused).
type inputAnswer struct {
	start TurnStart
	err   error
}

// TurnStart is what the session did with user input: TurnID or NotStarted
// is set, never both. Codex answers with TurnInputSubmission (Started,
// Steered, NotSubmitted, ...).
type TurnStart struct {
	TurnID string // the turn it started, or steered the input into; its events carry this id
	// Steered: the input went into a turn already running, which carries
	// it in its next request. No TurnStarted comes for it. The input is
	// taken, not seen yet: InputRecorded says when the model gets it.
	Steered    bool
	NotStarted Reason // why it went into no turn
	Running    string // with NotStarted: the turn running, if any
}

// Reason says why user input started no turn.
type Reason string

// NotIdle: a turn is running, and the input asked only to start one
// (StartTurn). Codex's start_turn_if_idle answers NotSubmitted { reason:
// NotIdle }. StartOrSteer would steer it into the turn running instead.
const NotIdle Reason = "not idle"

// activeTurn is the one slot: the turn running, if any, and its task.
// Codex's is ActiveTurn, behind a lock (Mutex<Option<ActiveTurn>>).
type activeTurn struct {
	id     string
	task   task
	cancel context.CancelFunc
	permit *permit // what its task writes the history and reports with
	// pending is the input steered into the turn, waiting for the next
	// request (Lesson 12).
	pending *pendingInput
	// input is what the user said to start the turn, which its task
	// records: Suspend records it if the task never did (Lesson 40).
	input utterance
	// cwd is the turn's working directory, where a command the user types
	// while it runs runs too, policy how much its model keeps of what that
	// command writes (Lesson 52), and env where that command's environment
	// comes from (Lesson 53).
	cwd    string
	policy models.TruncationPolicy
	env    shellenv.Env
	// shell is how that command starts (Lesson 54).
	shell usershell.Commands
	// saving is where all it writes goes (Lesson 92).
	saving saving
	// waits are what the turn waits for the client to answer (Lesson 61).
	waits *waits
	// reported is true once the loop has the turn's report: abortTurn has
	// nothing more to wait for.
	reported bool
	// answered is the turn's result once the answer is there and the turn is only
	// making the conversation short for the next; else nil. Lesson 96.
	answered atomic.Pointer[engine.Result]
}

type turnResult struct {
	id  string
	res engine.Result
	err error
}

// Start starts a session and its loop, and returns at once. The first
// event is SessionConfigured. The session lasts until ctx ends.
func Start(ctx context.Context, cfg Config) *Session {
	s := &Session{
		sq:       make(chan submission, SubmissionCapacity),
		events:   newEventQueue(),
		turnDone: make(chan turnResult, 1),
		done:     make(chan struct{}),
		catalog:  make(chan struct{}, 1),
		id:       cfg.ID,
		rec:      cfg.Rollout,
		warnings: cfg.Warnings,

		terminals: unifiedexec.NewManager(), // Lesson 50

		besideDone: make(chan besideResult), // Lesson 52
		noSnapshot: make(chan error, 1),     // Lesson 54
		floor:      engine.NewFloor(),       // Lesson 72
	}
	var before []codexapi.Item
	if cfg.Restored != nil {
		before = cfg.Restored.items
	}
	if cfg.AgentsMD != nil {
		s.rules = agentsmd.NewReader(*cfg.AgentsMD) // Lesson 81; who may read them: Lessons 118 and 119
	}
	s.approvals, s.once = &consents{}, &toldOnce{}
	s.cells = tools.NewCells(0)
	if cfg.Restored != nil {
		s.cells = cfg.Restored.scripted.Cells()
	}
	s.cells.OnNotice(s.notices.put) // Lesson 73
	s.cells.RunIn(cfg.ScriptHost)   // Lesson 74
	if cfg.Restored != nil {
		s.id = cfg.Restored.id // before the key is made of it (Lesson 77)
	}
	if s.id == "" {
		s.id = ids.NewV7()
	}
	cfg.windows = &windows{} // Lesson 97
	cfg.server = s.learning(cfg.NotRead)
	cfg.Engine.CacheKey = s.id // Lesson 77
	if cfg.CacheKey != nil {
		cfg.Engine.CacheKey = cfg.CacheKey(s.id)
	}
	s.outputs = spill.Open(cfg.OutputsDir, s.id, cfg.OutputsFrom, cfg.OutputLimits) // Lesson 92
	s.passing = cfg.Rollout == nil && cfg.Restored == nil
	s.cfg.Store(&cfg)
	s.host.add(cfg.HostTools)           // Lesson 67
	s.host.told(declared.Given(before)) // Lesson 85
	if cfg.Restored != nil {
		s.host.told(cfg.Restored.given) // Lesson 100
	}
	if cfg.Pinned.Model != "" {
		s.pin.pinned(cfg.Pinned) // Lesson 45
	}
	if cfg.Restored != nil {
		s.restore(cfg.Restored) // Lesson 39
	} else if cfg.Instructions != "" {
		s.record(fragment.New(fragment.Instructions, cfg.Instructions))
	}
	var names []string
	for _, t := range cfg.Engine.Tools {
		names = append(names, t.QualifiedNames()...) // Lesson 47: a namespace's tools
	}
	s.deliver(Event{Msg: SessionConfigured{Model: cfg.Engine.ModelName, Tools: names}})
	if m := cfg.Models; m != nil { // Lesson 34
		s.unwatch = m.Watch(s.catalogChanged)
		if from := m.Status().From; from == models.FromServer || from == models.FromCache {
			// Fetched before the session started: fit to it now, before
			// the loop runs, or a turn sent at once might start first.
			s.fitSettings()
		}
	}
	if k := cfg.Limits; k != nil { // Lesson 90
		s.unlimit = k.Watch(func(n quota.Notice) { s.events.push(Event{Msg: LimitLow{n}}) })
	}
	s.commands(&cfg) // the snapshot is to be there by the first command (Lesson 54)
	go s.loop(ctx)
	return s
}

// catalogChanged tells the loop the server sent a catalog. It never
// waits: it runs on the goroutine that fetched it.
func (s *Session) catalogChanged() {
	select {
	case s.catalog <- struct{}{}:
	default: // the loop has yet to take the last one: it reads the latest
	}
}

// fitSettings puts the settings back within what the entry of their
// model offers, now that the server sent a catalog; if that changes
// them, SettingsApplied says so, as for any change. A model the server
// does not list is left as it is: the catalog says nothing of it. A turn
// running keeps the settings it took. Lesson 34.
func (s *Session) fitSettings() {
	c := s.cfg.Load()
	if c.Lookup == nil {
		return
	}
	st := c.Settings()
	m := c.Lookup(st.Model)
	if m.Origin != models.Provider {
		return
	}
	next := st
	next.Effort, next.ServiceTier = m.Fit(st.Effort, st.ServiceTier)
	if next != st {
		s.apply(s.nextID(), next)
	}
}

// sawModelsETag has the catalog checked against an ETag a reply came
// with, on the side: the fetch, if any, takes up to models.FetchTimeout,
// and the reply must not wait for it. Lesson 34.
func sawModelsETag(m *models.Manager, c *sideChecks) func(string) {
	return func(etag string) {
		c.start(func() { _ = m.SawETag(context.Background(), etag) })
	}
}

// sideChecks are checks of the catalog under way on the side, which the
// session's shutdown waits for: a program that ends with the session,
// exec after its one turn, would cut a fetch short, and a catalog the
// server says is new would never reach the cache. The wait is at most
// models.FetchTimeout. A check after the shutdown is not made: the
// session that asked for it is gone. Lesson 34.
type sideChecks struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func (c *sideChecks) start(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.wg.Add(1) // under mu: never once wait has begun
	go func() {
		defer c.wg.Done()
		f()
	}()
}

func (c *sideChecks) wait() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.wg.Wait()
}

// ID is the session's id: Config.ID, or the one Start made. It stays for
// the life of the session, whatever Refresh puts in force. Lesson 30.
func (s *Session) ID() string { return s.id }

// Done is closed once the session is over: its loop has stopped, by
// Shutdown, by Suspend, or as the ctx it was started with ended. Lesson
// 41: whoever keeps track of sessions knows by it that one is gone.
func (s *Session) Done() <-chan struct{} { return s.done }

// StartTurn submits user input and waits for the loop's answer: the turn
// it started, or why it started none. It does not wait for the turn: the
// turn's events come on the event queue, with TurnStart.TurnID as their
// ID. Codex's start_turn_if_idle waits only for the routing decision too.
// It starts a turn only if none is running; StartOrSteer and Steer can
// add to the one running.
func (s *Session) StartTurn(ctx context.Context, text string) (TurnStart, error) {
	return s.start(ctx, regularTask{}, text)
}

// StartTurnWith is StartTurn with a change of settings, u, made as the
// turn starts: the turn runs with it, and the turns after it too, and
// SettingsApplied, with the turn's id, comes right before TurnStarted. If
// no turn starts, nothing changes. A change that is refused starts no
// turn: the error says why (ErrSettings). Codex's turn/start takes
// settings the same way (TurnInputRequest.thread_settings). Lesson 23.
func (s *Session) StartTurnWith(ctx context.Context, text string, u SettingsUpdate) (TurnStart, error) {
	return s.StartTurnInput(ctx, userinput.Words(text), u)
}

// start submits task t with its input, to run if no turn is running, and
// waits for the loop's answer.
func (s *Session) start(ctx context.Context, t task, text string) (TurnStart, error) {
	return s.submitInput(ctx, userinput.Words(text), &turnInput{mode: ifIdle, task: t})
}

// submitInputAs is submitInput, the submission's id given: RecoverTurn
// submits under the id of the turn it goes on with, as Codex does, and
// takes no new one (Lesson 40).
func (s *Session) submitInputAs(ctx context.Context, id string, in *turnInput) (TurnStart, error) {
	in.reply = make(chan inputAnswer, 1)
	if err := s.send(ctx, submission{id: id, turn: in}); err != nil {
		return TurnStart{}, err
	}
	a, err := answer(s, in.reply)
	if err != nil {
		return TurnStart{}, err
	}
	return a.start, a.err
}

// answer waits for the loop's answer to a submission, on reply. The loop
// answers at once; it never waits on anything while it decides. Codex's
// caller waits the same way, without a timeout. If the loop has stopped,
// and never got to the submission, it returns ErrClosed.
func answer[T any](s *Session, reply chan T) (T, error) {
	select {
	case r := <-reply:
		return r, nil
	case <-s.done:
		select {
		case r := <-reply: // it answered, then stopped
			return r, nil
		default: // it stopped before getting to it
			var zero T
			return zero, ErrClosed
		}
	}
}

// Submit puts a control operation in the submission queue and returns its
// id, without waiting for it to be handled: the events that answer it
// carry that id. Once the session is over it returns ErrClosed. Codex's
// submit does the same, InternalAgentDied for ErrClosed.
func (s *Session) Submit(ctx context.Context, op Op) (string, error) {
	id := s.nextID()
	return id, s.send(ctx, submission{id: id, op: op})
}

// ShutdownAndWait submits Shutdown and waits for the loop to stop. A
// session that is over already is fine. Codex has one by the same name.
func (s *Session) ShutdownAndWait(ctx context.Context) error {
	if _, err := s.Submit(ctx, Shutdown{}); err != nil && !errors.Is(err, ErrClosed) {
		return err
	}
	select {
	case <-s.done:
		return s.closeErr // the file's last lines, if any, could not be written (Lesson 38)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// NextEvent returns the next event, waiting for one. After the last event
// of a session that has stopped, it returns ErrClosed.
func (s *Session) NextEvent(ctx context.Context) (Event, error) {
	ev, err := s.events.pop(ctx)
	if errors.Is(err, ErrClosed) {
		// The loop closes the queue, and has only to return. Until it has,
		// Submit takes what nobody will read any more: whoever hears here that
		// the session is over is to hear it there too.
		<-s.done
	}
	return ev, err
}

// nextID hands out submission ids: "1", "2", ... Codex uses UUIDv7s,
// unique across sessions and ordered by time.
func (s *Session) nextID() string {
	return strconv.FormatInt(s.ids.Add(1), 10)
}

// send puts a submission in the queue, waiting while the queue is full.
// The queue is never closed: a send on a closed channel would panic, and a
// client may send at any time. done says the loop has stopped instead.
// Codex's channel closes on its own, when the last sender is dropped; a
// send after that is an error, not a panic.
func (s *Session) send(ctx context.Context, sub submission) error {
	select {
	case <-s.done:
		return ErrClosed
	default:
	}
	select {
	case s.sq <- sub:
		return nil
	case <-s.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// loop is the session's own goroutine. It takes the submissions in the
// order they came and hands each to its handler; it hears when a turn is
// over. It never runs a turn itself: a turn may take minutes, and the
// loop must stay free to take the next submission. Codex's
// submission_loop: a select over the queue and a few signals, then a
// match on the op.
func (s *Session) loop(ctx context.Context) {
	defer close(s.done)
	defer s.rest.stop()
	for {
		select {
		case sub := <-s.sq:
			if exit := s.handle(ctx, sub); exit {
				return
			}
		case <-s.catalog: // Lesson 34
			s.fitSettings()
		case r := <-s.turnDone:
			// A turn left behind by abortTurn may report long after; its
			// books are closed, and the slot may hold another turn by now.
			if s.active == nil || r.id != s.active.id {
				continue
			}
			if r.err != nil && ctx.Err() != nil {
				// The session's context ended and stopped the turn, whose
				// report was taken before ctx.Done(): the turn is stopped,
				// not complete. Codex's task does not say it is finished
				// if it was cancelled either (core/src/tasks/mod.rs).
				s.active.reported = true
				s.shutdown("")
				return
			}
			s.finishTurn(r)
		case r := <-s.besideDone: // Lesson 52
			s.besideOver(r)
		case err := <-s.noSnapshot: // Lesson 54
			s.warnNoSnapshot(err)
		case <-s.rest.tick(s.idleIn()): // Lesson 105
			s.idle()
		case <-s.rest.written():
			s.aheadReady()
		case <-ctx.Done():
			// Like Shutdown, with no submission to answer. Codex's loop
			// tears down the same way when its channel closes.
			s.shutdown("")
			return
		}
	}
}

// handle hands a submission to its handler, and says whether the loop is
// to stop.
func (s *Session) handle(ctx context.Context, sub submission) (exit bool) {
	if in := sub.turn; in != nil {
		r, err := s.handleInput(ctx, sub.id, in)
		in.reply <- inputAnswer{start: r, err: err}
		return false
	}
	if c := sub.settings; c != nil {
		st, err := s.updateSettings(sub.id, c.update)
		c.reply <- settingsAnswer{settings: st, err: err}
		return false
	}
	switch op := sub.op.(type) {
	case Shutdown:
		s.shutdown(sub.id)
		return true
	case Interrupt:
		if s.active != nil {
			s.abortTurn(Interrupted)
		}
	case RunUserShellCommand:
		s.runUserShellCommand(ctx, sub.id, userShellTask{command: op.Command, timeout: op.Timeout, wash: s.cfg.Load().WashOutputs})
	case CleanBackgroundTerminals:
		s.stopScripts()            // Lesson 72: first, or one starts the next command
		s.terminals.TerminateAll() // Lesson 50
		if op.done != nil {
			close(op.done)
		}
	case Prewarm:
		s.prewarm(ctx) // Lesson 33
	case UserInputAnswer: // Lesson 61
		if err := s.takeAnswer(op); err != nil {
			s.deliver(Event{ID: sub.id, Msg: Error{Err: err}})
		}
	case approvalOp: // Lesson 110
		s.respondApproval(op)
	case dynamicToolOp: // Lesson 66
		op.reply <- s.takeResult(op.DynamicToolResponse)
	case contextSizeOp: // Lesson 88
		op.reply <- s.contextSize()
	case replaceToolsOp: // Lesson 67
		op.reply <- s.replaceHostTools(ctx, op.HostTools)
	case suspendOp:
		out, exit, err := s.suspend(sub.id) // Lesson 40
		op.reply <- suspendAnswer{out: out, err: err}
		return exit
	}
	return false
}

// runUserShellCommand starts a turn for a user shell command, if none is
// running; if one is, it runs the command beside it (Lesson 52). A turn
// that took its last look is over but for its report: settle waits for
// that, and the command takes a turn of its own. Codex's
// run_user_shell_command (core/src/session/handlers.rs) does the same,
// but for the wait: a task still in the slot, if only to report, gets the
// command beside it.
func (s *Session) runUserShellCommand(ctx context.Context, id string, t userShellTask) {
	s.settle()
	if s.active == nil {
		s.startTask(ctx, id, t, utterance{}, nil)
		return
	}
	s.runBeside(ctx, id, t)
}

// startTask starts task t as turn id, if no turn is running, and says
// which. The task runs in a goroutine of its own; TurnStarted goes on the
// queue before that goroutine starts, so it comes before anything the
// task reports. Codex's start_task puts the task in its one slot
// (active_turn) the same way; there each kind of task sends TurnStarted
// itself.
//
// st, if not nil, are settings checked already, to put in force before
// the turn takes its copy of the config: the turn runs with them, and so
// do the turns after it. If the turn does not start, they are not put in
// force. Codex's apply_started makes them the same way, before it builds
// the turn's context (core/src/session/turn_input.rs).
func (s *Session) startTask(ctx context.Context, id string, t task, input utterance, st *Settings) TurnStart {
	return s.startTaskWith(ctx, id, t, input, st, startOptions{})
}

// startOptions are what a turn starts with besides its settings, for it
// alone: the turns after it do not keep them. Codex's TurnStartOptions.
// Lesson 40.
type startOptions struct {
	// program, if not nil, is the access program the turn asks for, in
	// place of the one Config.Access works out: a turn going on asks for
	// what it started with.
	program *string
}

// startTaskWith is startTask, the turn started with o.
func (s *Session) startTaskWith(ctx context.Context, id string, t task, input utterance, st *Settings, o startOptions) TurnStart {
	if s.active != nil {
		return TurnStart{NotStarted: NotIdle, Running: s.active.id}
	}
	s.open = nil // a turn starts: the file's open one is not the last any more (Lesson 40)
	if st != nil {
		s.apply(id, *st)
	}
	taskCtx, cancel := context.WithCancel(ctx)
	p := &permit{before: s.beforePermit}
	pending := newPendingInput()
	s.active = &activeTurn{id: id, task: t, cancel: cancel, permit: p, pending: pending, input: input}
	s.materialize() // Lesson 38
	s.deliver(Event{ID: id, Msg: TurnStarted{}})
	s.notePermissions(id) // Lesson 119
	if t.kind() == kindRegular {
		s.resumeWarning(id) // Lesson 39
		s.startWarnings(id) // Lesson 66
	}
	s.recordNotices(id, s.notices.attach(pending)) // Lesson 73: before the turn writes
	tc := s.turnContext(id, p)
	tc.said, tc.pending = input, pending
	pending.told = tc.told // Lesson 82: before anybody can put
	tc.program = o.program // Lesson 40
	// A command the user types while the turn runs runs where it does, for
	// the model it asks (Lesson 52).
	s.active.cwd, s.active.policy, s.active.env = tc.cfg.Cwd, tc.cfg.model().TruncationPolicy, tc.cfg.CommandEnv
	s.active.saving = tc.saving    // Lesson 92
	tc.shell = s.commands(&tc.cfg) // Lesson 54
	s.active.shell = tc.shell
	s.active.waits = tc.waits // Lesson 61
	tc.answered = s.active.answered.Store
	if t.kind() == kindRegular || t.kind().apart() {
		tc.warm, s.warm = s.warm, nil // the warmup is the turn's to wait for (Lesson 33)
	}
	go s.runTask(taskCtx, tc, t)
	return TurnStart{TurnID: id}
}

// runTask is a turn's goroutine: it runs the task, then reports back to
// the loop. It closes no books: the loop does that for every task, in
// finishTurn, and the slot needs no lock, since only the loop touches it.
// Codex closes them in each task's own future (on_task_finished), with a
// lock on the slot.
func (s *Session) runTask(ctx context.Context, tc *turnContext, t task) {
	res, err := s.admitAndRun(ctx, tc, t)
	tc.diff.Finish() // Lesson 57: before the event that ends the turn; for a turn stopped, too
	// A turn left behind may report after the loop has stopped: then
	// nobody takes the report, and the goroutine must not wait for that.
	select {
	case s.turnDone <- turnResult{id: tc.id, res: res, err: err}:
	case <-s.done:
	}
}

// admitAndRun asks Admit for room, if it is set, then runs the task.
// Refused, or stopped while asking, the task does not run; its input goes
// into the history all the same, since the user did say it. The room is
// released before runTask reports, so it is free again by the time the
// client reads TurnComplete. Codex does the same: it records the input of
// a turn refused or stopped before it ran (record_pending_initial_input),
// and lets go of the room before it sends TurnComplete.
//
// A regular task that ran without error takes a last look at what was
// steered in (Lesson 12): if something waits, it runs again, in this
// goroutine, holding its room, with no input of its own; if nothing does,
// the buffer is closed, and the turn ends. Codex's task runs run_turns
// again the same way (core/src/tasks/mod.rs).
func (s *Session) admitAndRun(ctx context.Context, tc *turnContext, t task) (engine.Result, error) {
	if admit := tc.cfg.Admit; admit != nil {
		release, err := admit(ctx, tc.id)
		if err != nil {
			tc.recordInput() // a task that runs records it itself
			return engine.Result{}, err
		}
		if release != nil {
			defer release()
		}
	}
	var res engine.Result
	for {
		tc.answered(nil)
		words, _ := userinput.SaidIn(tc.said.Item)
		r, err := t.run(ctx, tc, strings.Join(words, "\n"))
		res.Requests += r.Requests
		res.LastMessage = r.LastMessage
		if err == nil && t.kind() == kindRegular {
			res.Requests = tc.tidyUp(ctx, res) // Lesson 96
			tc.readyNext(ctx)                  // Lesson 104
		}
		if err != nil || t.kind() != kindRegular || tc.pending.finish() {
			return res, err
		}
		if ctx.Err() != nil { // what came in is not taken any more: abortTurn drops it, suspend keeps it
			return res, context.Cause(ctx)
		}
		tc.said = utterance{} // something came in after the engine's last look: go on
	}
}

// turnContext is what the task of turn id works with. It writes the
// history and reports through p, the turn's permit. Its config is a copy
// of the one in force: a Refresh while the turn runs is for the turns
// after it (Lesson 21).
func (s *Session) turnContext(id string, p *permit) *turnContext {
	cfg := *s.cfg.Load()
	budget, refused := cfg.toolImages(cfg.model()) // Lesson 59
	emit := func(m Msg) { p.do(func() { s.deliver(Event{ID: id, Msg: m}) }) }
	h := turnHistory{h: &s.history, p: p, rec: s.rec, images: cfg.pictureBudget(cfg.model()),
		policy: cfg.model().TruncationPolicy, cut: func(c engine.OutputCut) { emit(TurnEvent{c}) }, saving: s.saving(&cfg),
		sealed: func() { // Lesson 103
			s.sealedBy = &rollout.SealedBy{Model: cfg.Engine.ModelName, CompHash: cfg.model().CompHash, Provider: cfg.provider()}
		}}
	fitted := &fitting{keeps: h.policy}
	if cfg.FitOutputs { // Lesson 106
		h.fitted = fitted
	}
	tc := &turnContext{
		id:        id,
		fitted:    fitted,
		left:      &atomic.Pointer[compact.Remaining]{},
		windows:   &newWindows{},
		hadRead:   &hadRead{}, // Lesson 114
		sessionID: s.id,
		cfg:       cfg,
		history:   cfg.pictures(h, cfg.model()), // Lesson 60
		whole:     h,
		images:    budget,
		noImages:  refused,
		saving:    h.saving, // Lesson 92
		emit:      emit,
		persist:   func(items ...rollout.Item) { p.do(func() { s.persist(items...) }) },
		book:      s.book, // Lesson 89: with no permit
		pin:       &s.pin,
		checks:    &s.checks,
		last:      turnLast{s: s, p: p},
		absent:    &s.absent,
		unsealed:  &s.unsealed, // Lesson 102
		inWords:   &s.inWords,  // Lesson 103
		unread:    &s.unread,
		ahead:     &s.ahead, // Lesson 104
		window:    s.window,
		terminals: s.terminals,
		rules:     s.rules,
		cells:     s.cells,
		floor:     s.floor,
		waits:     &waits{},
		approvals: s.approvals, // Lesson 110
		once:      s.once,      // Lesson 120
		inForce:   s.cfg.Load,  // Lesson 67, as the next two
		host:      &s.host,
		given:     cfg.Engine.Tools,

		startedHere: &s.startedHere, // Lesson 99
	}
	s.approvals.goBy(tc.cfg.Permissions.Called()) // Lesson 119
	tc.diff = turndiff.New(tc.cfg.Cwd, func(d turndiff.Diff) { tc.emit(TurnEvent{engine.TurnDiff{Diff: d}}) })
	tc.dropped = s.dropped
	tc.replace = func(short compact.Short, ev engine.Compacted, settings rollout.Item) (done bool) { // Lesson 95
		p.do(func() {
			s.replace(tc, short, ev, settings)
			tc.window, tc.dropped = s.window, s.dropped // the turn may go on with it (Lesson 96)
			done = true
		})
		return done
	}
	tc.original = func() (original, error) { return s.original(id, p) }                                // Lesson 103
	tc.past = func() (*rollout.Saved, error) { return s.past(p) }                                      // Lesson 109
	tc.older = func(items []codexapi.Item) (older, bool) { return s.older(&tc.cfg, tc.saving, items) } // Lesson 101
	tc.replaceOld = func(short []codexapi.Item, tokens int64, ev engine.Shortened) (done bool) {
		p.do(func() {
			s.shortenOutputs(id, short, tokens, ev)
			done = true
		})
		return done
	}
	return tc
}

// finishTurn closes the books on a turn, whatever its task: TurnComplete
// is its last event.
//
// Input steered in that never reached the model goes into the history
// first, each with InputRecorded (Lesson 12): the turn failed before its
// next request, or its task asks no model (a user shell command). The next
// turn's model reads it. The turn has reported, so the loop is the
// history's only writer now, as in abortTurn. Codex records what is left
// the same way, once the task is over (on_task_finished, core/src/tasks/
// mod.rs). What a script said, and the turn did not get to, is the next
// turn's (Lesson 73).
func (s *Session) finishTurn(r turnResult) {
	s.keepWhatCame(r.id)
	s.active.cancel()
	s.active = nil
	s.saved(r.id) // Lesson 38
	s.deliver(Event{ID: r.id, Msg: TurnComplete{Result: r.res, Err: r.err}})
}

// keepWhatCame keeps, of turn id, which is over, what came in meanwhile and
// what it still waits for.
func (s *Session) keepWhatCame(id string) {
	for _, it := range s.notices.detach(s.active.pending) {
		s.record(it)
		s.deliver(Event{ID: id, Msg: TurnEvent{engine.InputRecorded{Item: it}}})
	}
	s.keepWaits() // Lesson 72
}

// shutdown ends the session: it stops the turn running, if any, the way
// Interrupt does, so the turn ends with TurnAborted; ShutdownComplete,
// with the id of the Shutdown, is the last event, and the event queue is
// closed. Codex's shutdown stops the turn the same way
// (abort_all_tasks(TurnAbortReason::Interrupted)).
func (s *Session) shutdown(id string) {
	if s.unwatch != nil {
		s.unwatch() // Lesson 34
		s.unwatch = nil
	}
	if s.active != nil {
		s.abortTurn(Interrupted)
	}
	_ = s.closeDown(id) // what it says is kept for ShutdownAndWait
}

// closeDown ends a session with no turn in its slot any more: what runs
// on the side stops, the file is closed, and ShutdownComplete, with id,
// is the last event. It returns what closing the file said, kept for
// ShutdownAndWait too. Shutdown and Suspend end with it (Lesson 40).
func (s *Session) closeDown(id string) error {
	if s.unlimit != nil {
		s.unlimit() // Lesson 90
		s.unlimit = nil
	}
	if s.unwatch != nil {
		s.unwatch() // Lesson 34
		s.unwatch = nil
	}
	if s.warm != nil {
		s.warm.stop() // Lesson 33
		s.warm = nil
	}
	s.ahead.close() // Lesson 104
	// The commands the model started stop with the session, and the
	// session waits for them to exit (Lesson 50). Codex stops them when
	// its session closes too. So do the commands the user typed, that
	// still run beside a turn that is over; the history says so (Lesson
	// 52).
	s.stopBesides(func(*beside) bool { return true })
	// Once the scripts are over, so are the calls they made: what was said to each
	// that waited for the user is in the file, which is closed below (Lesson 110).
	s.cells.Close() // Lesson 72: before what their calls use
	// What scripts said, and no turn came for: whoever resumes the session
	// has it. Lesson 73.
	s.recordNotices("", s.notices.take())
	s.terminals.Close()
	s.snapshots.Close() // after the commands that may read them (Lesson 54)
	s.checks.wait()     // Lesson 34
	s.ahead.wait()      // Lesson 104: what it was billed is in the file, too
	if s.rec != nil {
		s.closeErr = s.rec.Close() // Lesson 38
	}
	if s.passing {
		s.closeErr = s.outputs.Remove() // Lesson 92: nobody can go on from here, and read them
	}
	s.deliver(Event{ID: id, Msg: ShutdownComplete{}})
	s.events.close()
	return s.closeErr
}
