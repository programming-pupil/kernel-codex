// Package kcodex is what a Go program imports to have kcodex's engine
// inside it: one package, one Config, and sessions that run turns.
// Lesson 16 adds it.
//
// The packages below it (session, engine, model, tools, codexapi) stay
// importable: the lessons build them, and kcodex's own debug commands use
// them to look inside. This package is the part made for other programs.
// What it exports is what such a program needs, nothing more, and its zero
// values are Codex's defaults, where the packages below keep the behavior
// of the lessons that made them (no retry, replies taken up once whole,
// no instant interrupt), so that their tests never change.
//
// Codex does the same with codex-core-api, a crate that only re-exports
// what a host needs from codex-core and the crates around it
// (core-api/src/lib.rs), and a sample program that may depend on nothing
// else (thread-manager-sample).
package kcodex

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/instructions"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/threadstore"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/toolsearch"
)

// DefaultMaxRetries is how many times a failed request goes out again when
// Config.MaxRetries is 0: Codex's stream_max_retries.
const DefaultMaxRetries = 5

// DefaultToolSearchFrom is Config.ToolSearchFrom when it is 0
// (session.DefaultToolSearchFrom). Lesson 65.
const DefaultToolSearchFrom = session.DefaultToolSearchFrom

// The values of Config.ProcessMode, Codex's [responses] process_mode.
const (
	// ProcessStreaming takes up the items of a reply as they come in, and
	// runs its calls at once (Lesson 13). The default.
	ProcessStreaming = "streaming"
	// ProcessAfterCompleteResponse takes up a reply once it is whole.
	ProcessAfterCompleteResponse = "after_complete_response"
)

// Config is what the sessions of an Agent share. ModelName is required,
// and APIKey unless Model is set; any other field left zero means Codex's
// default.
type Config struct {
	// Model is who answers. nil: the Responses API at BaseURL, with APIKey;
	// at OpenAI's own address (BaseURL ""), over a WebSocket, one for each
	// session, HTTP kept for when it fails (Lesson 32). A test sets a fake
	// (model/modeltest).
	Model Model
	// APIKey is the key for the Responses API. kcodex reads no environment
	// variable: the program decides where its key comes from, and may have
	// one per user. Codex's sample program turns its environment variable
	// off the same way (enable_codex_api_key_env: false).
	APIKey string
	// BaseURL is where requests go. "": codexapi.DefaultBaseURL.
	BaseURL string
	// HTTPClient sends the requests to BaseURL. nil: http.DefaultClient,
	// which goes by Go's proxy variables (no ALL_PROXY; read once) and
	// trusts the system's certificates. For kcodex's rules, the
	// program makes one with httpclient.New from the variables it
	// chooses: kcodex reads none. Lesson 29.
	HTTPClient *http.Client
	// ModelName is the model to ask for, e.g. "gpt-6-luna".
	ModelName string
	// Catalog is the models the Agent knows: their windows, efforts,
	// what they read (package models). nil: the catalog built into
	// kcodex; otherwise this one, and nothing of the built-in one, as with
	// Codex's model_catalog_json. Lesson 22.
	Catalog *models.Catalog
	// Models, if set, is the catalog in force, kept up to date from a
	// server (models.Manager): a turn looks up its model in the catalog
	// as it is when the turn starts, and a session fits its settings to a
	// new one between turns. Not with Catalog. Lesson 34.
	Models *models.Manager
	// ModelOverrides change the model's entry: its window, when to
	// compact, how much of a tool's output to keep. Lesson 22.
	ModelOverrides models.Overrides
	// Effort is the reasoning effort: "low", "medium", "high". "": the
	// default of the model each turn asks for, as its catalog entry says
	// (Lesson 24).
	Effort string
	// Summary is the summary of the reasoning to ask for: "auto",
	// "concise", "detailed", "none". "": the model's default, which is
	// none for the models of the built-in catalog. Lesson 24.
	Summary string
	// Verbosity is how much the model writes: "low", "medium", "high".
	// "": the model's default. Sent only to a model that takes it.
	// Lesson 24.
	Verbosity string
	// ServiceTier is the tier to ask for: "priority" (or "fast"), "flex".
	// "": none; "default": the standard one. Sent only if the model's
	// catalog entry lists it, or it is flex. Lesson 24.
	ServiceTier string
	// AllowedModels, if not nil, are the models a session may ask for:
	// ModelName must be one, and a change of settings to any other is
	// refused (Session.UpdateSettings, RunWith). An admin's allowed_models
	// goes here (Lesson 20). Lesson 23.
	AllowedModels []string
	// Approval is the approval policy each session starts with:
	// ApprovalUntrusted, ApprovalOnRequest, ApprovalNever. "": on-request,
	// Codex's default. Lesson 23. The first two ask about every command and
	// patch, so far; never asks about none, and lets none run: package session
	// says how they differ. Lesson 110.
	Approval string
	// AllowedApprovals, if not nil, are the policies a session may have, as
	// AllowedModels are the models. An admin's allowed_approval_policies goes
	// here. Lesson 110.
	AllowedApprovals []string
	// Approve, if set, is asked before a call runs that changes something: a
	// command, a patch, what is typed at a program, a tool of the host's or of
	// Tools that does not say it is free (FreeTool). The call waits, and keeps
	// its place: those behind it wait too. nil: there is nobody to ask, and
	// commands, patches and input do not run. The model reads that nobody was
	// there, and hands over what it would have run. (Other tools run: Tools has
	// them because the program wants them called.)
	//
	// One call is asked about at a time, in the order they came, in a goroutine
	// of its own. (The one before may still be returning, if its question was
	// closed.) What it returns: Approved, this once; ApprovedForSession, this and
	// whatever is the same, to the letter, while the session is open;
	// ApprovedFromNowOn, if there is a Remember: see there; Denied, the turn goes on,
	// and the model reads Note, the user's words; Abort, and the turn stops too. An
	// error, and what is none of these, is taken for nobody's answer: the call does
	// not run, and a Warning says so.
	//
	// ctx ends once the question is closed: by ApprovalTimeout, or by the turn
	// being stopped. Approve must return then, and what it returns goes nowhere.
	//
	// It is no sandbox. The user agrees to a command, and what that does is up to
	// the programs it starts. Lesson 110.
	Approve func(ctx context.Context, r ApprovalRequest) (ApprovalAnswer, error)
	// ReadOnly are the commands that run without Approve being asked, and where nobody is
	// there to be asked: they only look. nil: readonly.Known. readonly.Parse makes another,
	// with the program's own commands below the lines of readonly.Default; &readonly.List{}
	// has none on it. Lesson 111.
	//
	// It saves questions, and keeps nothing out: a command is read, not watched.
	ReadOnly *readonly.List
	// Rules are for commands: what one allows runs, and Approve is not asked; what one
	// forbids does not, whatever Approve would say, and with BypassApprovals too; what one
	// wants asked about is, each time, and where nobody is, it does not run. nil: there are
	// none. execpolicy.Read reads them from a text; kcodex exec finds them in the folders
	// that config.Stack.CommandRules names. Lesson 115.
	Rules *execpolicy.Policy
	// Remember keeps what the user says yes to from now on, ApprovedFromNowOn, and has what they
	// said so before: that runs, and Approve is not asked. nil: there is no such yes, for it
	// would be gone with the session. remember.Open makes one that has a file, as kcodex exec
	// does, for one project; the program may have a place of its own. All the sessions of the
	// Agent go by it, those that are open too.
	//
	// What that yes would be about is in ApprovalRequest.Keep. Show all of it, and then offer
	// it; Approve says which answer it was, and cannot say that it was about more. If Keep is
	// empty, it is no answer. Rememberable says for which commands there is something in it;
	// nil: remember.Known. remember.Parse makes another. Lesson 116.
	Remember     remember.Keeper
	Rememberable *remember.Table
	// Permissions say which files the model may read and write: what a tool of kcodex's opens, it
	// opens by them, and so does a patch. What they deny, nobody can let through: Approve is not
	// asked. What they only do not let be written, Approve is asked about, and
	// ApprovalRequest.Beyond says what and why; where nobody can be asked it is not written, and with
	// BypassApprovals it is, as if they had said yes. nil: nothing is held back.
	//
	//	Permissions: &kcodex.Permissions{Profile: profile, Home: home, Tmp: os.Getenv("TMPDIR")}
	//
	// Of commands they hold back those of ReadOnly, or of readonly.Known, that name a file that is
	// denied. What any other command opens, nobody here sees: python x.py reads what its user may.
	// The program's own Tools open what they like, and so does a server's. Lesson 118.
	Permissions *Permissions
	// PermissionsFor are those of another name, for a session to go by from its next turn on
	// (SettingsUpdate.Permissions), or the error that says why it may not. For one name they are the same each time.
	// It is asked too when a fork is to go by what the session it is of goes by. nil: there are no others, and a
	// session keeps to Permissions. Lesson 119.
	PermissionsFor func(name string) (*Permissions, error)
	// ApprovalTimeout is how long a call waits for Approve; past it, it does not
	// run, and the turn goes on. 0: as long as it takes.
	ApprovalTimeout time.Duration
	// BypassApprovals has every call run that no Rule stops, and for which no Permissions shut a file, and
	// nobody asked: kcodex exec's -yolo.
	// Only where something else holds in what the model does: a container, a
	// machine that has nothing on it. Lesson 110.
	BypassApprovals bool
	// NoPermissionsInstructions keeps from the model what it is told otherwise, unless every
	// call runs (BypassApprovals): who is asked before a call runs, whether anybody is, and
	// what they have agreed to already. What runs, and what does not, is the same either
	// way; the model finds out by trying. Lesson 113.
	NoPermissionsInstructions bool
	// Cwd is each session's working directory, an absolute path. "": the
	// working directory of the process. The commands the user types run
	// there (package session, RunUserShellCommand); the facade runs none
	// yet. The tools in Tools stay where they were made, an os.Root and
	// all. Lesson 23.
	Cwd string
	// CommandEnv is the environment the commands start from, the model's
	// (ExecCommand) and the user's, and the policy that says what of it
	// they see. The zero CommandEnv: all the variables of the process,
	// which a server that keeps its keys in them does not want: it sets a
	// Policy, or a Base of its own. kcodex's Policy is
	// shell_environment_policy in config.toml. Lesson 53.
	CommandEnv CommandEnv
	// Shell is the user's shell, UserShell($SHELL) as a rule: the
	// commands, the model's (ExecCommand) and the user's, run in it as
	// login shells, and the model may ask for another. The zero Shell:
	// /bin/sh -c, which reads no startup file: right for a server, whose
	// account's files are nobody's settings. Lesson 54.
	Shell Shell
	// NoLoginShell keeps the model's commands from login shells, and
	// refuses a call that asks for one. The commands the user types run
	// in one all the same. kcodex's is allow_login_shell in config.toml,
	// the other way round, as Codex's is. Lesson 54.
	NoLoginShell bool
	// SnapshotDir, if not "", is the folder where each session keeps a
	// snapshot of what the startup files of Shell set up: it runs them
	// once, in the background, as it starts, and the commands source the
	// snapshot instead of running them again. The files hold what those
	// files export: only the user can read them, and Close deletes them.
	// kcodex exec's is shell_snapshots in the kcodex home. The feature
	// shell_snapshot, off, takes none. Lesson 54.
	SnapshotDir string
	// OutputsDir, if not "", is the folder where each session, in a folder of
	// its own, by its id, saves the outputs that are too long for the model: the
	// model gets the start and the end, and is told where the file with all of
	// it is, to search it or read a part. Without, the middle is gone, and the
	// model runs the command again, for ten minutes, or twice, or in vain. The
	// files hold what the commands printed, whatever it was: only the user can
	// read them. They stay until the session is deleted: the paths are in its
	// history, and the model may read on when it is resumed. Choose a folder that
	// stays where it is, outside what is worked on: git would see it there.
	// OutputLimits is how much is saved; what is beyond is not, the zero value 64
	// MiB of an output, and 256 MiB of a session's. When nothing can be written,
	// no turn fails for it. kcodex exec's is tool_outputs in the kcodex home. The
	// feature saved_outputs, off, saves none. Lesson 92. They are saved as they were
	// written; the model reads them washed (feature washed_outputs), Lesson 93, and
	// what is drawn on the whole screen as it looks (terminal_screens), Lesson 94.
	OutputsDir   string
	OutputLimits OutputLimits
	// Instructions, if not "", is a developer message each session starts
	// with. One that started with others, and is resumed or forked, is told
	// that these take their place (Lesson 84); resumed without any, it goes by
	// those it started with again.
	Instructions string
	// DeveloperInstructions, if not "", are added to those: a developer
	// message of its own, right after them, in the words of whoever uses the
	// program. The model puts it above what is said to it in the chat, also
	// above what the same person says there later: what they may want to
	// change their mind on belongs in AGENTS.md (AgentsMD). A session resumed
	// or forked with others is told that they are others now. kcodex exec's is
	// developer_instructions in config.toml, as Codex's is. Lesson 82.
	DeveloperInstructions string
	// CompactPrompt, if not "", is what Compact asks the model with for the
	// summary, in the place of the one kcodex has (compact.DefaultPrompt), all
	// of it: also that it is not to go on with the task, and what to keep. The
	// tools are kept from it all the same. Any text is taken for a summary then:
	// kcodex does not know what it should look like. Lesson 95.
	CompactPrompt string
	// CompactBy is who makes a conversation short. ByModel, or "": the model writes a
	// summary. ByServer: the server is asked with the conversation's next request, and
	// sends back one item that nobody can read but it, for models of the same
	// comp_hash: nobody can check what is missing. It takes about as much time and
	// money; what is to be kept above all, it cannot be told. If nothing comes of
	// it, the model writes a summary all the same (NotByServer says why). Not every
	// server can: provider.Info.Compacts. New fails if Model speaks an API that has no
	// such thing. Lesson 102.
	CompactBy CompactBy
	// AutoCompact says when a session makes its conversation short by itself: Run
	// does so before it asks the model, and between two requests, once
	// ModelOverrides.AutoCompactTokenLimit tokens are there, 90% of the model's
	// window if that is not set. The feature auto_compaction, off, is
	// AutoCompact.Off. Lesson 96.
	//
	// The summary for that is written ahead, while the turn goes on, from AutoCompact.Ahead
	// percent of the window on, 0: compact.AheadPercent. The feature async_compaction, off,
	// has none written ahead. Lesson 104.
	//
	// With the feature idle_compaction, which is off, a session that nobody says anything to has one
	// written AutoCompact.Idle before the server may drop the conversation from its cache, 0:
	// compact.BeforeGone, if it is worth it (compact.Bet) and there are AutoCompact.IdleFrom
	// tokens. It is put in if the next turn starts after that. The program need not do anything,
	// but not to close the session: the next Run tells what was done meanwhile. Lesson 105.
	AutoCompact AutoCompact
	// OneTurn says that a session runs one turn, and is closed then: as that ends, no summary
	// is begun for the next, nor later. Lesson 104.
	OneTurn bool
	// ManagedInstructions, if not "", are those of whoever runs the program
	// for others: what holds whatever its users, a project or the
	// conversation say. A developer message of its own, last before the first
	// words of the user, 10,000 tokens at most, or New fails: half a rule may
	// say the opposite of the whole one. A session resumed or forked with
	// others, or none, is told. kcodex exec's are an administrator's
	// additional_developer_instructions, in requirements.toml, as Codex's
	// are. It is asked of the model, and no more: what a command must not do
	// is for the sandbox to stop. Lesson 82.
	ManagedInstructions string
	// ModelInstructions has each session start with a coding agent's
	// instructions, if Instructions is "": those the catalog has for the
	// model it starts on, else kcodex's own, which speak of the tools the
	// session has and no others (instructions.For). It is what kcodex exec
	// tells the model of its work. Once the session goes on to a model that
	// has others, that one is told them, and that they take the place of the
	// first; Instructions are for whatever model it is. Lessons 78 and 84.
	ModelInstructions bool
	// CacheKey says under which key the server is to keep the requests of
	// a session, by its id, in its prompt cache. A request finds there only
	// what came under its own key, whoever sent it; the rest is read, and
	// paid for, anew. nil: the session's id, as with Codex: what each
	// session was billed can be told from its own requests, and a session
	// that begins as another did begins at the full price. A program whose
	// sessions share a long beginning, for one user, returns one key for
	// them all; one that returns "" sends none, and all the sessions of the
	// account that send none share. Do not let users share who are not to
	// know what the others ask: whether a request was in the cache is in
	// its usage.
	//
	// It is asked once for each session, as it starts, is resumed or is
	// forked, and has to say the same each time: a session resumed under
	// another key pays for its history once more. Codex's PromptCacheKey
	// (SessionDerived, Custom, Omit), which "hosts must reapply on cold
	// resume". Lesson 77.
	CacheKey func(sessionID string) string
	// CacheTTL is how long the server is to keep, at least, what the
	// requests add to its cache: CacheTTL30m or CacheTTL12h. "": it is not
	// told, and keeps it 30 minutes from when it was last used. 12 hours
	// cost twice as much to keep, and as much to read: set it for sessions
	// that wait for a person longer than half an hour between turns, not
	// for those that go on by themselves. Codex's prompt_cache_ttl, which
	// its host gives with each turn. Lesson 77.
	CacheTTL string
	// Tools are what the model may call, in every session of the Agent.
	// They are shared: two sessions may call one tool at the same time,
	// even a tool that is not Parallel, for the gate that runs such a call
	// alone holds within one request only (Lesson 13). A tool that keeps
	// state must guard it.
	Tools []Tool
	// Ask, if set, puts a question of the model's to the user, and returns
	// what they said: the model then gets the tool request_user_input,
	// and the turn waits, where it is, while Ask runs. nil: the model
	// cannot ask, and is not told of a tool that would fail; a question
	// it has goes into its answer, and ends the turn. Lesson 61.
	//
	// Ask runs in a goroutine of its own; with several sessions, several
	// may run at once. It must return once ctx ends: the question is
	// closed then, by AskTimeout, by the turn being stopped, or by Steer,
	// for what the user says instead closes it; what Ask returns after
	// that goes nowhere. Answers may leave questions out, or be nil: the
	// user would not say, and the model is told so. An error, or an
	// answer to a question that was not asked, is taken for that too, and
	// is a Warning event.
	//
	// A turn that waits for the user holds its room (MaxTurns).
	Ask func(ctx context.Context, r AskRequest) (Answers, error)
	// AskTimeout is how long a question waits; past it the turn goes on,
	// and the model is told that nobody answered. ctx has the deadline. 0:
	// as long as it takes. Set it where the user may be away. Lesson 61.
	AskTimeout time.Duration
	// AskAsync lets the model ask without waiting, with
	// request_user_input_async, if its catalog entry lists the tool. Set
	// it if the program shows the questions of a QuestionsPosted event,
	// and brings the answers back: ReplyMessage makes them a message,
	// which goes to Steer while a Run is running, and to a Run of its own
	// when none is (Steer says ErrNoTurn). OpenQuestions are those left
	// from before, in a session about to be resumed.
	//
	// A model has one way to ask: with both this and Ask set, one that
	// may ask without waiting does so, and Ask gets the questions of the
	// others. Lesson 62.
	AskAsync bool
	// RunDynamicTool, if set, runs the tools a session was given as it
	// started (StartOptions.DynamicTools), all of them: c says which one
	// the model called, and in which session. nil: no session can be
	// given any. Lesson 66.
	//
	// It is for tools that are not Go functions in this program: they run
	// in a program at the other end of a pipe or a socket, which says as
	// it connects what it has. One that is a function here is simpler as
	// one of Tools.
	//
	// Each call runs in a goroutine of its own, the calls of one reply
	// side by side; the program decides which may. An error is what the
	// model reads of a tool that failed: "error: ", then its words.
	//
	// ctx ends once nobody waits for the call any more: the turn is
	// stopped, or DynamicToolTimeout is up. RunDynamicTool should return
	// then, but the turn waits for it in no case: the model is told that
	// the tool was called, and may have done what it was called for. What
	// is returned too late goes nowhere; while the Run is on, a Warning
	// event says so.
	//
	// What the tools do, they do with the rights of whoever runs them:
	// kcodex cannot hold them to anything. Whether one is called at all, Approve
	// is asked, if there is one (Lesson 110).
	RunDynamicTool func(ctx context.Context, c DynamicToolCall) (ToolResult, error)
	// DynamicToolTimeout is how long a call of RunDynamicTool may take,
	// ctx's deadline. 0: as long as it takes, as with Codex. Lesson 66.
	DynamicToolTimeout time.Duration
	// Clock is what CurrTime tells the time by, and Sleep waits by. nil: the
	// system's. A
	// program sets one if its sessions live in another time: a simulation
	// that plays a week in a minute, a test. Sessions may ask it at the
	// same time. If it fails, the model is told that the time cannot be
	// read, and the turn goes on. Lesson 68.
	Clock Clock
	// TimeReminder, if more than 0, tells the model the time by itself,
	// by Clock: before a request, unless the session was told less than
	// that long ago. It is a message of about 30 tokens, which stays in the
	// history: a time in the session's first message, changed as it
	// passes, would have the server read the whole session anew each time.
	// DefaultTimeReminder is what kcodex exec uses, once asked to. 0:
	// never; the model asks with CurrTime. Lesson 68.
	TimeReminder time.Duration
	// Environment, if not nil, tells the model where it works: the session's
	// working directory, the shell its commands run in, the system, what day
	// it is, by Clock, and the time zone. &Environment{} is this computer.
	// A model that is not told guesses, and does not say so. It is a message
	// before the user's first words, of some 70 tokens; what of it changes
	// later, the directory set, midnight gone by, is said before what the
	// user says next, or before the next request, in a message of its own.
	//
	// It names a directory of this computer, which as a rule has the name of
	// its user in it, and the time zone they are in: nil, the default, sends
	// none of it. kcodex exec does send it, as Codex does. Lesson 80.
	Environment *Environment
	// AgentsMD, if not nil, tells the model the rules that hold where the
	// session works, as the user and the project have written them down in
	// files called AGENTS.md: a message before the environment, and the user's
	// first words. &AgentsMD{} is the project's, from its root down to the
	// session's directory, up to 32 KiB; with Home, the user's own too. Once
	// they are others, all of them are said again, in place of those before:
	// the user's own as soon as the file changes; the project's when the
	// session works in another directory, or is resumed.
	//
	// nil, the default: no file is looked for. The rules of a project are
	// written by whoever works on it, and the model does as they say: a
	// program that serves many has to know whose files those are. kcodex exec
	// tells them, as Codex does. Lesson 81.
	//
	// AgentsMD.Session are the program's own rules for the session, which go
	// between the two; with NoProject, and without Home, they are all there
	// is. Too long, and New fails. Lesson 82.
	AgentsMD *AgentsMD
	// ToolChoice, if not nil, says which of Tools the model may call:
	// each turn sends it until a reply has calls in it, then drops one
	// that makes the model call (engine.Config.ToolChoice). nil: the
	// field is left out, and the server takes "auto", the only value
	// Codex sends. New refuses one the server would refuse with these
	// Tools. Lesson 49.
	ToolChoice *ToolChoice
	// NoParallelToolCalls, set, sends parallel_tool_calls false: each
	// reply holds one call at most, and the model makes the calls one
	// reply after another. Not set, the field is left out, and the server
	// takes true. It is the Agent's, for every session: changed between
	// requests, the server's cache of the conversation so far would not
	// serve. Lesson 49.
	NoParallelToolCalls bool
	// WebSearch lets the model search the web: how far (Mode), on which
	// sites, how much of what it finds the model reads. The zero
	// WebSearch: no search, where Codex's default is WebSearchCached.
	// OpenAI takes money for each search, and the tool adds thousands of
	// tokens to each request, used or not.
	//
	// There are two ways, and the model decides (Agent.ToolsFor). One
	// that is asked over Responses Lite, as most are, gets web.run, a tool
	// kcodex runs: a request of its own to Searcher, its result in the
	// history like any other (Lesson 64). The others get web_search, which
	// the server runs: the search and the answer come in one reply, and an
	// ItemReceived event has what was looked for (websearch.Describe).
	//
	// What a page says goes to the model, whoever wrote it. The model may
	// do as it says, with any of Tools: give a session that searches the
	// tools you would give a stranger's text.
	//
	// web_search is not to be had through Responses Lite: with no
	// Searcher, each model is asked the plain way, whatever its catalog
	// entry says (Model says so too). A Model whose API has no such tool,
	// Chat Completions, does not search. A program that knows its provider
	// sets a Mode it can do: provider.Info.SearchModes and
	// WebSearchMode.Within. Lesson 63.
	WebSearch WebSearch
	// Searcher is who searches for web.run: the *codexapi.Client of a
	// provider that has the service (provider.Info's
	// SupportsStandaloneWebSearch). The searches go there with its key,
	// and with them the user's last two messages and what the model said
	// between. nil: OpenAI's own API if the Agent asks it (Model nil and
	// BaseURL ""), else nobody. Lesson 64.
	Searcher Searcher
	// ImageGen is how the pictures are made that the model asks for with
	// the tool ImageGen, if Tools has it: how good, how big, how many in a
	// turn, and the directory they are saved in, which is not to be one the
	// user works in. The zero ImageGenConfig: of medium quality, 10 a turn,
	// not saved.
	//
	// The model gets the picture as a tool's result, a lighter copy: it is
	// in the history from there on. One that takes no pictures does not get
	// the tool. Lesson 69.
	ImageGen ImageGenConfig
	// Drawer is who makes the pictures: the *codexapi.Client of a provider
	// that has the Images API (provider.Info's SupportsImageGeneration).
	// The requests go there with its key, and are paid with it. nil:
	// OpenAI's own API if the Agent asks it (Model nil and BaseURL ""),
	// else New refuses a Tools that has ImageGen. Lesson 69.
	Drawer Drawer
	// ToolSearchFrom is how many bytes the descriptions of the Deferred
	// among Tools must take together for them to be left out of the
	// requests: the model then looks for the ones it needs with
	// tool_search. Fewer are in every request, as the other tools are. 0:
	// DefaultToolSearchFrom. 1: any at all. Negative: they are never left
	// out; say so if BaseURL is a server that does not know tool_search. A
	// model whose catalog entry does not say supports_search_tool, or a
	// Model whose API has no such thing, Chat Completions, gets them all in
	// any case. Lesson 65.
	ToolSearchFrom int
	// ToolMode is how the model gets its tools, if CodeMode is among Tools:
	// ToolModeCodeMode, exec beside the others; ToolModeCodeModeOnly, exec
	// alone, whose description tells of the others, and beside it only what
	// no script can call (DirectOnly); ToolModeDirect, without exec. The
	// first two without CodeMode are an error. "": as the catalog says of
	// the turn's model, exec alone for all of Codex's but gpt-5.5; beside
	// the others if it does not say. Lesson 71.
	ToolMode string
	// ScriptHost is the program that runs CodeMode's scripts, each in a
	// process of its own: one that calls ServeScripts first thing, as the
	// command kcodex does. New starts it once, for a few milliseconds, and
	// fails if it is none. "": this program, if it has called ServeScripts.
	// If not, the scripts run in this program, and there one line of a
	// script's can take its memory, or end it. Lesson 74.
	ScriptHost string
	// MaxRetries is how many times a request that failed for a reason that
	// may pass goes out again (Lesson 15). 0: DefaultMaxRetries. Negative:
	// never; then a server that cannot be reached ends the turn too.
	// Otherwise such a server is waited for, without counting, as Codex
	// does by default.
	MaxRetries int
	// NoRetries, set, sends no failed request again, whatever MaxRetries
	// says. Unlike a negative MaxRetries, a server that cannot be reached
	// is still waited for, if unbounded_connection_retries is on: Codex
	// does the same with a provider's stream_max_retries = 0. MaxRetries
	// cannot say it: its 0 is "the default". Lesson 26.
	NoRetries bool
	// MaxTurns is how many turns may run at once, over all the sessions of
	// the Agent. A turn over the limit waits for room, after TurnStarted
	// (Lesson 10); it can be interrupted while it waits. 0: no limit.
	MaxTurns int
	// Features turn feature flags on and off, by key: package features
	// lists them, with their defaults (features.All). A feature not in it
	// has its default; a key that is no feature's is an error. All of
	// them are the facade's: instant_interrupt, unbounded_connection_retries
	// (Lesson 19), cli_daybreak, api_key_cyber_access_programs (Lesson 37),
	// unified_exec_tty (Lesson 51), shell_snapshot (Lesson 54).
	Features map[string]bool
	// ProcessMode says when the items of a reply are taken up:
	// ProcessStreaming, or ProcessAfterCompleteResponse. "": streaming.
	// Lesson 19.
	ProcessMode string
	// InstallationID names this installation of the program, the same for
	// all its sessions, run after run: each request carries it, with the
	// session's id and the turn's. "": none. A program keeps it in a file
	// of its own, as kcodex does with config.InstallationID. Lesson 30.
	InstallationID string
	// Metadata is the program's own, sent with each request, in the
	// turn's metadata (model.Metadata.Extra), never to the model: at most
	// 16 entries, the keys short and not kcodex's own (model.CheckExtra).
	// kcodex's is responses_api_metadata in config.toml. Lesson 30.
	Metadata map[string]string
	// Provider is who the requests go to, by the id the config has for it,
	// "" for OpenAI: what a request costs is the provider's to say
	// (Session.Spent). Lesson 89.
	Provider string
	// NoCompaction says that the provider's server is not known to make conversations short
	// itself (provider.Info.Compacts). A session may have come to it from one that does, with
	// a part in it that only that server can read: this one is not sent it, for it may leave it
	// out and not say so. Lesson 103.
	NoCompaction bool
	// NotRead is what the provider's server does not read of a session that began with another
	// (provider.Info.NotRead): the requests have it written another way; the session, and its
	// file, keep it as it was. What the API of Model has no place for goes without saying, and
	// what the server says it does not know is learned on the way. Lesson 108.
	NotRead Unread
	// Limits, if set, is what is known of the limits of the account the
	// requests go out on. When one is nearly used up, Run says so with a
	// Warning, in the turn or at the start of the next one. Lesson 90.
	Limits *Limits
	// Prewarm, set, has each session get its model ready as it starts
	// (Session.Prewarm): over a WebSocket, the connection opened and the
	// first request sent ahead, with generate false, while the user is
	// still typing. Set it in a program where a person types the first
	// turn; a program that sends it right away gains nothing, and its
	// first turn waits for the warmup to end. Codex warms every thread up
	// as it starts. Lesson 33.
	Prewarm bool
	// PrewarmWait is how long a turn waits for a warmup on its way,
	// counted from the warmup's start: past it, the warmup is stopped and
	// the turn goes on without. 0: 15 seconds, Codex's default for a
	// provider's websocket_connect_timeout_ms, which it waits for. Lesson 33.
	PrewarmWait time.Duration
	// AccessProgram, if not "", is the access program each turn asks for
	// by name: which set of the server's safety rules it runs under,
	// "standard", "daybreak_blue" or "daybreak_red" (codexapi.Programs).
	// It comes before Daybreak. "": none asked for by name. Lesson 37.
	AccessProgram string
	// Daybreak is the saved Daybreak choice. With cli_daybreak on, each
	// turn without an AccessProgram works its program out from it and its
	// model's catalog entry: on, the Daybreak program the model takes (an
	// error if it takes none); off, standard, if the entry lists it. An
	// entry that lists no programs, as none of the built-in catalog does:
	// none, either way. Codex's config key daybreak. Lesson 37.
	Daybreak bool
	// NoAccessPrograms, set, says the provider takes no access programs
	// (provider.Info.SupportsCyberAccessPrograms): a program asked for is
	// left out of the requests, and Daybreak on is an error. Not set, the
	// requests may carry one, as to OpenAI's API. Lesson 37.
	NoAccessPrograms bool
	// RequiredAccessPrograms, if not empty, are the programs the program
	// requires of each request: a turn that would ask for none of them,
	// or for none at all, sends nothing; no warmup goes, as a warmup asks
	// for none. Codex's RequiredCyberAccessPrograms, which its host sets
	// on a thread. Lesson 37.
	RequiredAccessPrograms []string
	// SessionsDir, if not "", is where each session writes itself down as
	// it goes: a file of its own, below the folder of the day it started,
	// one JSON line for each item of its history and for each turn's
	// start, end and usage, written before anyone hears of it (package
	// rollout). The file is made as the first turn starts: a session that
	// runs none leaves nothing. Session.RolloutPath says where it is. "":
	// nothing is written. kcodex exec's is sessions in the kcodex home, as
	// Codex's is in its own. Lesson 38.
	//
	// A session that writes its file holds its writer lock, from the
	// moment it makes it to Close: another process that would write the
	// same session, resuming it, is refused (rollout.Lock). The locks are
	// in thread-writer-locks, beside SessionsDir. Lesson 39.
	SessionsDir string
	// Index, if set, is the index of the sessions in SessionsDir
	// (state.Open). Each session brings its row up to date as all it
	// wrote is in its file: as a turn starts, as it ends, as the session
	// closes (state.Index.Sync); a Sync that fails is let go, and the
	// next one reads what it did not. ResumeID finds the file through
	// it. nil: no index; ResumeID looks through the folders. Give the
	// index to each Agent that writes to the folder: what one without it
	// writes, the index learns only when it reads that file again, as
	// Codex's database does what a writer leaves out of it. Lesson 42.
	Index *state.Index
	// Store, if set, is where the sessions are kept, instead of the
	// files of SessionsDir: each session writes itself down through it,
	// and ResumeID opens one again from it. threadstore.NewMemory keeps
	// them in memory, for a program that keeps nothing on disk, or a
	// test. Give one or the other, Store or SessionsDir: SessionsDir is
	// threadstore.NewLocal's, with Index. Codex picks its store from its
	// config the same way, one per process (thread_store_builder.rs):
	// local, or in memory "for test and debug configurations". Lesson 43.
	Store threadstore.Store
	// SessionMeta is what the first line of each file says of where the
	// session comes from: the program, as its requests name it, its
	// version, how it was started ("exec", ...), the provider's id. The
	// rest is each session's own: its id, when it started, its working
	// directory (Cwd, else the process's). Lesson 38.
	SessionMeta SessionMeta
}

// Agent is what sessions share: the model, the tools, the instructions,
// the room for turns.
// Start opens a session on it; New is cheap, and an Agent is safe for use
// by many goroutines. Codex's ThreadManager holds what its threads share
// the same way, and keeps track of them besides: so does the Agent, of
// the sessions open on it, by id (Session, Sessions). Lesson 41.
//
// Every session of an Agent takes up the items of a reply as they come,
// running calls while the reply is still on its way (Lesson 13), and
// input steered into a turn stops the reply on its way (instant
// interrupt, Lesson 14): Codex's defaults, unless Config.ProcessMode and
// Config.Features say otherwise.
type Agent struct {
	cfg   session.Config
	specs []ToolSpec
	room  chan struct{} // a token per turn running; nil: no limit
	// maxRetries and noRetries are Config's: Session.Refresh sets the
	// retries again with them (setFeatures).
	maxRetries int
	noRetries  bool
	// model is what the Agent knows of its model (Model).
	model models.Info
	// newModel, if set, makes the model of each session the Agent
	// starts: a WebSocket, which is one session's (Lesson 32).
	newModel func() model.Model
	// prewarm is Config.Prewarm: Start warms each session up (Lesson 33).
	prewarm bool
	// noAccessPrograms is Config's: setFeatures reads it (Lesson 37).
	noAccessPrograms bool
	// sessionsDir and meta are Config's: Start gives each session a
	// rollout.Recorder with them (Lesson 38).
	sessionsDir string
	meta        SessionMeta
	// index is Config.Index (Lesson 42).
	index *state.Index
	// store is Config.Store, or the Local store of SessionsDir: Start
	// creates each session's writer in it, ResumeID resumes one from it.
	// nil: nothing is kept. Lesson 43.
	store threadstore.Store
	// snapshotDir is Config's: setFeatures reads it (Lesson 54).
	snapshotDir string
	// neverCompact is Config.AutoCompact.Off: setFeatures reads it. Lesson 96.
	neverCompact bool
	// readOnly is Config.ReadOnly, or readonly.Known. Lesson 111.
	readOnly *readonly.List
	// ahead is Config.AutoCompact.Ahead, or what that is if nobody says. Lesson 104.
	ahead int
	// idle is the same of Config.AutoCompact.Idle. Lesson 105.
	idle time.Duration
	// outputsDir is Config's: setFeatures reads it, and Delete (Lesson 92).
	outputsDir string
	// ask is Config.Ask: a Run calls it (Lesson 61).
	ask func(context.Context, AskRequest) (Answers, error)
	// approve is Config.Approve. Lesson 110.
	approve func(context.Context, ApprovalRequest) (ApprovalAnswer, error)
	// tools are the tools of every session, tool_search left out, and reg
	// the registry of them: a session with DynamicTools has one of its own
	// (Lesson 66). runDynamic is Config.RunDynamicTool: a Run calls it.
	tools      []Tool
	reg        *tools.Registry
	runDynamic func(context.Context, DynamicToolCall) (ToolResult, error)
	// modelInstructions is Config's: instruct reads it (Lesson 78).
	modelInstructions bool

	// mu guards sessions, the Agent's table: each session open on it,
	// under its id (Lesson 41).
	mu       sync.Mutex
	sessions map[string]*entry
	// beforeLoad, if not nil, is called by ResumeID once it holds the id
	// in the table, before it reads the file. Tests only
	// (TestResumeIDAtOnce).
	beforeLoad func(id string)
}

// setFeatures sets what the features decide in c: the facade's
// (Config.Features), the retries, which one of them decides in part,
// what the access programs may do (Lesson 37), whether the model gets
// terminals (Lesson 51), and whether the session takes shell snapshots
// (Lesson 54).
func (a *Agent) setFeatures(c *session.Config, on features.Set) {
	c.InstantInterrupt = on.Enabled(features.InstantInterrupt)
	c.NoTTY = !on.Enabled(features.UnifiedExecTTY)
	c.SnapshotDir = ""
	if on.Enabled(features.ShellSnapshot) {
		c.SnapshotDir = a.snapshotDir
	}
	c.OutputsDir = ""
	if on.Enabled(features.SavedOutputs) { // Lesson 92
		c.OutputsDir = a.outputsDir
	}
	c.WashOutputs = on.Enabled(features.WashedOutputs) // Lesson 93
	c.Screens = on.Enabled(features.TerminalScreens)   // Lesson 94
	c.ShortenOutputs = on.Enabled(features.ShortenedOutputs)
	c.FitOutputs = on.Enabled(features.FittedOutputs) // Lesson 106
	c.TellRemaining = on.Enabled(features.TokenBudget)
	c.ReadOnly = nil
	if on.Enabled(features.ReadOnlyCommands) { // Lesson 111
		c.ReadOnly = a.readOnly
	}
	c.AutoCompact.Off = a.neverCompact || !on.Enabled(features.AutoCompaction)
	c.AutoCompact.Ahead = 0
	if on.Enabled(features.AsyncCompaction) { // Lesson 104
		c.AutoCompact.Ahead = a.ahead
	}
	c.AutoCompact.Idle = 0
	if on.Enabled(features.IdleCompaction) { // Lesson 105
		c.AutoCompact.Idle = a.idle
	}
	c.Access.Auto = on.Enabled(features.CliDaybreak)
	c.UntrustedAsMessages = !on.Enabled(features.UntrustedAsToolOutput) // Lesson 82
	c.TellCommands = on.Enabled(features.CommandSessions)               // Lesson 83
	c.TellSources = on.Enabled(features.DeferredToolWorldState)         // Lesson 84
	c.IncrementalTools = on.Enabled(features.IncrementalTools)          // Lesson 85
	c.IncrementalExecTools = on.Enabled(features.IncrementalExecTools)  // Lesson 86
	switch {
	case a.noAccessPrograms:
		c.Access.Provider = session.ProgramsUnsupported
	case on.Enabled(features.APIKeyCyberAccessPrograms):
		c.Access.Provider = session.ProgramsEnabled
	default:
		c.Access.Provider = session.ProgramsDisabled
	}
	retry := engine.Retry{Max: DefaultMaxRetries}
	if on.Enabled(features.UnboundedConnectionRetries) {
		retry.Offline = engine.WaitForNetwork
	}
	switch {
	case a.noRetries:
		retry.Max = 0
	case a.maxRetries > 0:
		retry.Max = a.maxRetries
	case a.maxRetries < 0:
		retry = engine.Retry{}
	}
	c.Engine.Retry = retry
}

// New checks cfg and makes an Agent of it. It sends no request, and starts
// no process, but one to see that it can (Config.ScriptHost).
func New(cfg Config) (*Agent, error) {
	if cfg.ModelName == "" {
		return nil, errors.New("kcodex: Config.ModelName is empty")
	}
	if cfg.AskTimeout < 0 {
		return nil, fmt.Errorf("kcodex: Config.AskTimeout is %s", cfg.AskTimeout)
	}
	if cfg.DynamicToolTimeout < 0 {
		return nil, fmt.Errorf("kcodex: Config.DynamicToolTimeout is %s", cfg.DynamicToolTimeout)
	}
	if cfg.TimeReminder < 0 {
		return nil, fmt.Errorf("kcodex: Config.TimeReminder is %s", cfg.TimeReminder)
	}
	if cfg.MaxTurns < 0 {
		return nil, fmt.Errorf("kcodex: Config.MaxTurns is %d", cfg.MaxTurns)
	}
	catalog, origin := models.BundledCatalog(), models.Bundled
	if cfg.Catalog != nil {
		catalog, origin = *cfg.Catalog, models.ExplicitConfig
	}
	find := func(name string) models.Info { return catalog.Lookup(name, origin) }
	switch {
	case cfg.Models != nil && cfg.Catalog != nil:
		return nil, errors.New("kcodex: Config.Catalog and Config.Models: one or the other")
	case cfg.Models != nil:
		find = cfg.Models.Lookup
	}
	for key := range cfg.Features {
		if _, ok := features.All.Lookup(key); !ok {
			return nil, fmt.Errorf("kcodex: Config.Features: no feature is called %q", key)
		}
	}
	if err := model.CheckExtra(cfg.Metadata); err != nil {
		return nil, fmt.Errorf("kcodex: Config.Metadata: %w", err)
	}
	if ttl := cfg.CacheTTL; ttl != "" && ttl != CacheTTL30m && ttl != CacheTTL12h {
		return nil, fmt.Errorf("kcodex: Config.CacheTTL is %q: want %s or %s", ttl, CacheTTL30m, CacheTTL12h)
	}
	if p := cfg.AccessProgram; p != "" && !slices.Contains(codexapi.Programs, p) {
		return nil, fmt.Errorf("kcodex: Config.AccessProgram is %q: want one of %s", p, strings.Join(codexapi.Programs, ", "))
	}
	for _, p := range cfg.RequiredAccessPrograms {
		if !slices.Contains(codexapi.Programs, p) {
			return nil, fmt.Errorf("kcodex: Config.RequiredAccessPrograms: %q: want one of %s", p, strings.Join(codexapi.Programs, ", "))
		}
	}
	if x := cfg.Index; x != nil && (cfg.SessionsDir == "" || filepath.Clean(cfg.SessionsDir) != x.Dir()) {
		return nil, fmt.Errorf("kcodex: Config.Index is the index of %s, not of Config.SessionsDir %q", x.Dir(), cfg.SessionsDir)
	}
	if cfg.OutputsDir != "" { // Lesson 92: the paths go into the history, for whoever goes on elsewhere
		dir, err := filepath.Abs(cfg.OutputsDir)
		if err != nil {
			return nil, fmt.Errorf("kcodex: Config.OutputsDir: %w", err)
		}
		cfg.OutputsDir = dir
	}
	store := cfg.Store // Lesson 43
	switch {
	case store != nil && cfg.SessionsDir != "":
		return nil, errors.New("kcodex: Config.Store and Config.SessionsDir: one or the other")
	case cfg.SessionsDir != "":
		local, err := threadstore.NewLocal(cfg.SessionsDir, threadstore.LocalOptions{Index: cfg.Index, OutputsDir: cfg.OutputsDir})
		if err != nil {
			return nil, fmt.Errorf("kcodex: %w", err)
		}
		store = local
	}
	if err := fragment.CheckManaged(cfg.ManagedInstructions); err != nil { // Lesson 82
		return nil, fmt.Errorf("kcodex: Config.ManagedInstructions %w", err)
	}
	if cfg.AgentsMD != nil {
		if err := cfg.AgentsMD.Check(); err != nil {
			return nil, fmt.Errorf("kcodex: Config.AgentsMD: %w", err)
		}
	}
	on := features.All.Resolve(cfg.Features)
	process := engine.Streaming
	switch cfg.ProcessMode {
	case "", ProcessStreaming:
	case ProcessAfterCompleteResponse:
		process = engine.AfterComplete
	default:
		return nil, fmt.Errorf("kcodex: Config.ProcessMode is %q: want %q or %q", cfg.ProcessMode,
			ProcessStreaming, ProcessAfterCompleteResponse)
	}
	m := cfg.Model
	var newModel func() model.Model // Lesson 32
	if m == nil {
		if cfg.APIKey == "" {
			return nil, errors.New("kcodex: Config.APIKey is empty, and Config.Model is nil")
		}
		base := cfg.BaseURL
		if base == "" {
			base = codexapi.DefaultBaseURL
		}
		client := &codexapi.Client{BaseURL: base, APIKey: cfg.APIKey, HTTP: cfg.HTTPClient,
			RequestID: ids.NewV7} // Lesson 30
		m = model.Streaming{Client: client}
		if cfg.BaseURL == "" {
			// OpenAI's own API: over a WebSocket, as the built-in openai
			// provider, one per session, HTTP kept for when it fails
			// (Lesson 32).
			newModel = func() model.Model { return &model.WebSocket{Client: client, HTTP: m} }
			if cfg.Searcher == nil {
				cfg.Searcher = client // Lesson 64
			}
			if cfg.Drawer == nil {
				cfg.Drawer = client // Lesson 69
			}
		}
	}
	// What the model's API cannot carry, the session never asks for: the
	// entry says the model does not take it (Lesson 31).
	caps := model.CapabilitiesOf(m)
	look := lookup(find, cfg.ModelOverrides, caps)
	if err := cfg.WebSearch.Check(); err != nil { // Lesson 63
		return nil, fmt.Errorf("kcodex: Config.WebSearch: %w", err)
	}
	search := cfg.WebSearch
	switch {
	case !caps.WebSearch:
		search = WebSearch{}
	case search.On():
		if cfg.Searcher == nil {
			look = withoutLite(look)
		}
		search.AllowedDomains = slices.Clone(search.AllowedDomains)
	}
	info := look(cfg.ModelName)
	if cfg.Ask != nil { // Lesson 61
		cfg.Tools = append(slices.Clip(cfg.Tools), tools.RequestUserInput())
	}
	if cfg.AskAsync { // Lesson 62
		cfg.Tools = append(slices.Clip(cfg.Tools), tools.RequestUserInputAsync())
	}
	if search.On() && cfg.Searcher != nil { // Lesson 64: last, as web_search is
		cfg.Tools = append(slices.Clip(cfg.Tools), tools.WebRun())
	}
	reg, err := registry(cfg.Tools)
	if err != nil {
		return nil, fmt.Errorf("kcodex: %w", err)
	}
	if err := cfg.ImageGen.Check(); err != nil { // Lesson 69
		return nil, fmt.Errorf("kcodex: Config.ImageGen: %w", err)
	}
	if cfg.Drawer == nil && reg.Has(tools.ImageGenNamespace, tools.ImageGenName) {
		return nil, errors.New("kcodex: Config.Tools has ImageGen, and there is no Config.Drawer to make the pictures")
	}
	switch cfg.ToolMode { // Lesson 71
	case "", ToolModeDirect:
	case ToolModeCodeMode, ToolModeCodeModeOnly:
		if !tools.WritesScripts(reg.Specs()) {
			return nil, fmt.Errorf("kcodex: Config.ToolMode is %q, and Config.Tools has no CodeMode", cfg.ToolMode)
		}
	default:
		return nil, fmt.Errorf("kcodex: Config.ToolMode is %q: want %s, %s or %s", cfg.ToolMode, ToolModeDirect, ToolModeCodeMode, ToolModeCodeModeOnly)
	}
	host, unheld, err := scriptHost(cfg.ScriptHost, reg, cage.Bare) // Lesson 74
	if err != nil {
		return nil, fmt.Errorf("kcodex: a process for scripts: %w", err)
	}
	if err := cfg.ToolChoice.Check(reg.Specs()); err != nil { // Lesson 49
		return nil, fmt.Errorf("kcodex: Config.ToolChoice: %w", err)
	}
	var reasoning *codexapi.Reasoning
	if cfg.Effort != "" || cfg.Summary != "" {
		reasoning = &codexapi.Reasoning{Effort: cfg.Effort, Summary: cfg.Summary}
	}
	approval := cfg.Approval
	if approval == "" {
		approval = ApprovalOnRequest
	}
	first := Settings{Model: cfg.ModelName, Effort: cfg.Effort, Summary: cfg.Summary, ServiceTier: cfg.ServiceTier,
		Approval: approval, Cwd: cfg.Cwd}
	if err := first.Check(); err != nil {
		return nil, fmt.Errorf("kcodex: Config: %w", err)
	}
	if err := allowed(cfg.AllowedModels, nil)(first); err != nil {
		return nil, fmt.Errorf("kcodex: Config.ModelName: %w", err)
	}
	if err := allowed(nil, cfg.AllowedApprovals)(first); err != nil { // Lesson 110, as the next two
		return nil, fmt.Errorf("kcodex: Config.Approval: %w", err)
	}
	if cfg.BypassApprovals && cfg.AllowedApprovals != nil {
		return nil, errors.New("kcodex: Config.BypassApprovals and AllowedApprovals: with the one no policy holds, the other says which may")
	}
	if cfg.ApprovalTimeout < 0 {
		return nil, fmt.Errorf("kcodex: Config.ApprovalTimeout is %s", cfg.ApprovalTimeout)
	}
	permissions, err := checked(cfg.Permissions, cfg.Cwd) // Lesson 118
	if err != nil {
		return nil, err
	}
	approvals := session.ApprovalsNobody
	switch {
	case cfg.BypassApprovals:
		approvals = session.ApprovalsOff
	case cfg.Approve != nil:
		approvals = session.ApprovalsAsk
	}
	if err := cfg.CommandEnv.Policy.Check(); err != nil { // Lesson 53
		return nil, fmt.Errorf("kcodex: Config.CommandEnv: %w", err)
	}
	if err := cfg.AutoCompact.Check(); err != nil { // Lesson 96
		return nil, fmt.Errorf("kcodex: Config.AutoCompact: %w", err)
	}
	if err := cfg.CompactBy.Check(); err != nil { // Lesson 102
		return nil, fmt.Errorf("kcodex: Config.CompactBy: %w", err)
	}
	if cfg.CompactBy == ByServer && !caps.Compaction {
		return nil, fmt.Errorf("kcodex: Config.CompactBy: %q, and %s has no way to ask for it", cfg.CompactBy, caps.API)
	}
	var warnings []string
	if unheld != "" { // Lesson 120
		warnings = []string{unheld}
	}
	a := &Agent{
		cfg: session.Config{
			Warnings: warnings,
			Engine: engine.Config{
				Model:       m,
				ModelName:   cfg.ModelName,
				Reasoning:   reasoning,
				ServiceTier: cfg.ServiceTier,
				CacheTTL:    cfg.CacheTTL, // Lesson 77
				Process:     process,
				ToolChoice:  cloneChoice(cfg.ToolChoice), // Lesson 49
			},
			Instructions: cfg.Instructions,

			DeveloperInstructions: cfg.DeveloperInstructions, // Lesson 82
			CompactPrompt:         strings.TrimSpace(cfg.CompactPrompt),
			CompactBy:             cfg.CompactBy,   // Lesson 102
			AutoCompact:           cfg.AutoCompact, // Lesson 96
			ManagedInstructions:   cfg.ManagedInstructions,

			CacheKey:       cfg.CacheKey, // Lesson 77
			Approval:       approval,
			Cwd:            cfg.Cwd,
			CommandEnv:     cfg.CommandEnv.Clone(),
			Shell:          cfg.Shell,
			NoLoginShell:   cfg.NoLoginShell,
			Check:          allowed(slices.Clone(cfg.AllowedModels), slices.Clone(cfg.AllowedApprovals)),
			Lookup:         look,
			Verbosity:      cfg.Verbosity,
			InstallationID: cfg.InstallationID,
			Metadata:       maps.Clone(cfg.Metadata),
			Provider:       cfg.Provider, // Lesson 89
			NoCompaction:   cfg.NoCompaction,
			NotRead:        cfg.NotRead,
			Limits:         cfg.Limits,  // Lesson 90
			OneTurn:        cfg.OneTurn, // Lesson 104
			PrewarmWait:    cfg.PrewarmWait,
			AskTimeout:     cfg.AskTimeout, // Lesson 61

			Approvals:       approvals, // Lesson 110
			ApprovalTimeout: cfg.ApprovalTimeout,
			Rules:           cfg.Rules.Clone(), // Lesson 115
			Remember:        cfg.Remember,      // Lesson 116
			Keeps:           cfg.Rememberable,
			Permissions:     permissions,                    // Lesson 118
			PermissionsFor:  cfg.PermissionsFor,             // Lesson 119
			TellPermissions: !cfg.NoPermissionsInstructions, // Lesson 113

			Models: cfg.Models,
			Access: session.AccessPrograms{Program: cfg.AccessProgram, Daybreak: cfg.Daybreak,
				Required: slices.Clone(cfg.RequiredAccessPrograms)},
			WebSearch:      search,       // Lesson 63
			Searcher:       cfg.Searcher, // Lesson 64
			ImageGen:       cfg.ImageGen, // Lesson 69
			Drawer:         cfg.Drawer,
			ToolSearchFrom: cfg.ToolSearchFrom, // Lesson 65
			ToolMode:       cfg.ToolMode,       // Lesson 71
			ScriptHost:     host,               // Lesson 74

			DynamicToolTimeout: cfg.DynamicToolTimeout, // Lesson 66
			Clock:              cfg.Clock,              // Lesson 68
			TimeReminder:       cfg.TimeReminder,
			Environment:        cloneEnvironment(cfg.Environment), // Lesson 80
			AgentsMD:           cloneAgentsMD(cfg.AgentsMD),       // Lesson 81
			OutputLimits:       cfg.OutputLimits,                  // Lesson 92
		},
		specs:            slices.DeleteFunc(reg.Specs(), isToolSearch),
		maxRetries:       cfg.MaxRetries,
		noRetries:        cfg.NoRetries,
		model:            info,
		newModel:         newModel,
		prewarm:          cfg.Prewarm,
		noAccessPrograms: cfg.NoAccessPrograms,
		sessionsDir:      cfg.SessionsDir,
		meta:             cfg.SessionMeta,
		index:            cfg.Index,
		store:            store,
		snapshotDir:      cfg.SnapshotDir,
		outputsDir:       cfg.OutputsDir,
		neverCompact:     cfg.AutoCompact.Off,                                 // Lesson 96
		readOnly:         cmp.Or(cfg.ReadOnly, readonly.Known),                // Lesson 111
		ahead:            cmp.Or(cfg.AutoCompact.Ahead, compact.AheadPercent), // Lesson 104
		idle:             cmp.Or(cfg.AutoCompact.Idle, compact.BeforeGone),    // Lesson 105
		ask:              cfg.Ask,
		approve:          cfg.Approve,
		tools:            slices.Clone(cfg.Tools),
		reg:              reg,
		runDynamic:       cfg.RunDynamicTool,
		sessions:         make(map[string]*entry),

		modelInstructions: cfg.ModelInstructions, // Lesson 78
	}
	if a.store != nil {
		a.cfg.Reread = a.store.Load // Lesson 103: a fork's file has only what came after it
	}
	a.cfg.Engine.SetToolset(toolset(reg))
	if cfg.NoParallelToolCalls { // Lesson 49
		no := false
		a.cfg.Engine.ParallelToolCalls = &no
	}
	a.setFeatures(&a.cfg, on)
	if cfg.MaxTurns > 0 {
		a.room = make(chan struct{}, cfg.MaxTurns)
		a.cfg.Admit = a.admit
	}
	return a, nil
}

// registry is the tools ts, and after them tool_search, if the model may
// have to look for any of them (Lesson 65).
func registry(ts []Tool) (*tools.Registry, error) {
	reg, err := tools.NewRegistry(ts...)
	if err == nil && slices.ContainsFunc(reg.Specs(), codexapi.Tool.MayWait) {
		return tools.NewRegistry(append(slices.Clip(ts), tools.ToolSearch())...)
	}
	return reg, err
}

// toolset is the tools of reg, and reg to run them.
func toolset(reg *tools.Registry) engine.Toolset {
	return engine.Toolset{
		Tools:     reg.Specs(),
		RunTool:   reg.Run,
		RunCall:   reg.RunCall,   // Lesson 49: and says whether each succeeded
		RunOutput: reg.RunOutput, // Lesson 59: runs the calls, whatever is in their results
		Parallel:  reg.Parallel,
		Watch:     reg.Watch, // Lesson 56: what a call is about, while the model writes it
		// Lesson 49: a tool that finishes its calls itself when the turn is stopped
		FinishesOnCancel: reg.FinishesOnCancel,
		MakesCalls:       reg.MakesCalls, // Lesson 72: exec and wait; what they run takes the places
		Approval:         reg.Approval,   // Lesson 110: what somebody has to agree to first
	}
}

// admit waits for room for a turn, among the turns of all the sessions of
// the Agent, and returns what gives it back. A session asks it in the
// turn's own goroutine (Lesson 10): a turn that waits holds up neither the
// other sessions nor its own session's loop, and ends its wait once it is
// interrupted. Codex's host gate (TurnStartAdmission) does not wait: it
// refuses, for app-server uses it to drain before shutting down.
func (a *Agent) admit(ctx context.Context, _ string) (release func(), err error) {
	select {
	case a.room <- struct{}{}:
		return func() { <-a.room }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Model is what the Agent knows of the model it starts each session with,
// Config.ModelName: the catalog's entry for it, Config.ModelOverrides
// applied. Its Origin is models.Synthetic when no entry fits the model:
// then it runs with fallback metadata, which may not be its own, and the
// user should be told (models.FallbackWarning). Codex warns at the start
// of every turn (maybe_emit_model_warnings_for_turn); the program decides
// when. The slices in it are the Agent's: do not change them. Lesson 22.
//
// A session may change its model as it runs (Lesson 23): its own Model
// is the entry its next turn follows (Lesson 24).
func (a *Agent) Model() models.Info {
	return a.model
}

// ToolSpecs are the descriptions of the tools, as each tool gives its own,
// in the order of Config.Tools, and last request_user_input if there is a
// Config.Ask, then request_user_input_async if Config.AskAsync is set.
// What a model is sent is ToolsFor: web_search is there only, for it is
// the server's, and so is tool_search, which tells of the others.
func (a *Agent) ToolSpecs() []ToolSpec {
	return append([]ToolSpec(nil), a.specs...)
}

// ToolsFor are the tools as the requests of a turn with the named model
// describe them: those it gets, in the form it takes, with what its
// catalog entry adds to their descriptions. An error says that the entry
// asks for more than may be added: nothing is, then, and the tools are
// good. Lesson 58.
func (a *Agent) ToolsFor(name string) ([]ToolSpec, error) {
	return a.cfg.ToolsFor(a.cfg.Lookup(name))
}

// DeferredFor are the tools the requests of a turn with the named model do
// not describe: those it has to look for, with tool_search, which is then
// among ToolsFor's. nil: it is given them all. Lesson 65.
func (a *Agent) DeferredFor(name string) []ToolSpec {
	return a.cfg.DeferredFor(a.cfg.Lookup(name))
}

// ToolSources is what such a model is told in the conversation, before its first
// request: where the tools of DeferredFor come from. "": there are none to look
// for, or the feature deferred_tool_world_state is off, and tool_search says it.
// Lesson 84.
func (a *Agent) ToolSources(name string) string {
	if later := toolsearch.Sources(a.DeferredFor(name)); a.cfg.TellSources && len(later) > 0 {
		return fragment.Text(fragment.Tools, later.Say(nil))
	}
	return ""
}

func isToolSearch(t ToolSpec) bool { return t.Type == codexapi.ToolSearchTool }

// Session is one conversation: its own history, its own queues, its own
// turn ids. Its turns run one at a time (Run). Codex's CodexThread.
type Session struct {
	s *session.Session
	a *Agent
	// model, if not nil, is the session's own model, closed with it: a
	// WebSocket (Lesson 32).
	model io.Closer
	// rec writes the session down, if the Agent has a store (Lessons 38,
	// 43).
	rec threadstore.Thread
	// told is what it tells the model of its work (Instructions, Lesson 78).
	told *BaseInstructions

	// reader holds a token while a Run reads the session's events: one
	// reader at a time, or two would take each other's events.
	reader chan struct{}
	mu     sync.Mutex
	turnID string // the turn Run is reading, for Steer; "" if none
	// known is set while a Run starts its turn, and closed once Run has
	// noted the turn's id, or knows there is none: Steer waits for it.
	known chan struct{}

	// afterStartTurn, if not nil, is called by Run once StartTurn has
	// returned, before Run notes the turn's id. Tests only: they hold Run
	// there (TestSteerRightAfterStartTurn).
	afterStartTurn func()
	// hosted are the calls the program runs for the session. Lesson 72: they
	// may outlive the turn, and the Run, they came in.
	hosted hostCalls
	// approving are the questions the program has whether a call may run, as
	// hosted has the calls. Lesson 110.
	approving hostCalls
	// closing is set as Close begins: ResumeID lets the session close,
	// then opens it anew (Lesson 41).
	closing atomic.Bool
	// beforeShutdown, if not nil, is called by Close once closing is set,
	// before the session is told to shut down; beforeForget, once the
	// session is over, before the Agent's table lets go of it. Tests only
	// (TestResumeIDClosing, TestForgetOnlyItself).
	beforeShutdown, beforeForget func()
}

// Start opens a session. It lasts until Close, or until ctx ends: then a
// turn still running is stopped, as Close does. The Agent keeps track of
// it, under its id, while it lasts (Session). Lesson 41.
func (a *Agent) Start(ctx context.Context) *Session {
	cfg := a.cfg
	told := a.instruct(&cfg)
	cfg.Rollout = a.thread(&cfg, told, nil)
	s := a.start(ctx, cfg, told)
	a.add(s)
	return s
}

// instruct settles what the session about to start with cfg tells the model
// of its work: the instructions of Config, or else, with ModelInstructions,
// those for the model it starts on. nil: nothing. A session that goes on from
// another's history does not come here: its instructions are the first
// message there. Lesson 78.
func (a *Agent) instruct(cfg *session.Config) *BaseInstructions {
	switch {
	case cfg.Instructions != "":
		return &BaseInstructions{Text: cfg.Instructions, Provenance: rollout.Provenance{Type: rollout.ProvenanceCustom}}
	case !a.modelInstructions:
		return nil
	}
	cfg.Instructions = modelInstructions(cfg, cfg.Lookup(cfg.Engine.ModelName))
	return &BaseInstructions{Text: cfg.Instructions,
		Provenance: rollout.Provenance{Type: rollout.ProvenanceModel, Model: cfg.Engine.ModelName}}
}

// modelInstructions are the instructions for the model m in a session with
// the config cfg.
func modelInstructions(cfg *session.Config, m models.Info) string {
	offers := cfg.Offers(m)
	return instructions.For(m, func(name string) bool {
		if name == string(fragment.AgentsMD) { // Lesson 81
			return cfg.TellsProject()
		}
		return offers(name)
	})
}

// instructionsNow are the instructions of a session that began with told, as
// it goes on (session.Config.InstructionsNow): what Config.Instructions says,
// if anything, also where the session began with others; else what it began
// with. A model's go with the model. Those that somebody wrote do not: they
// wrote them for whichever model it is.
//
// The model reads the instructions it began with in the history, but not who
// wrote them: that is in the first line of the file, and does not change. If
// it is not, in a file of a kcodex before Lesson 78, they are left as they are:
// to take a user's own for a model's, and put others in their place, would be
// worse than to go on with a prompt that does not fit so well.
func (a *Agent) instructionsNow(told *BaseInstructions) func(*session.Config, models.Info) string {
	written := a.cfg.Instructions
	switch {
	case written != "":
	case told == nil:
		return nil
	case told.Provenance.Type == rollout.ProvenanceModel:
		return modelInstructions
	default:
		written = told.Text
	}
	return func(*session.Config, models.Info) string { return written }
}

// Instructions are what the session tells the model of its work: what it
// started with, whatever model it is on by now, and whatever the Agent it was
// resumed or forked on would have started it with. nil: nothing; or it was
// started by a kcodex that did not write them down. Lesson 78.
func (s *Session) Instructions() *BaseInstructions {
	if s.told == nil {
		return nil
	}
	told := *s.told
	return &told
}

// start starts a session with cfg, the Agent's, its file set: Start's,
// or Resume's. told is what it began by telling the model of its work.
func (a *Agent) start(ctx context.Context, cfg session.Config, told *BaseInstructions) *Session {
	cfg.InstructionsNow = a.instructionsNow(told) // Lesson 84
	var closer io.Closer
	if a.newModel != nil {
		m := a.newModel()
		cfg.Engine.Model = m
		closer, _ = m.(io.Closer)
	}
	s := &Session{s: session.Start(ctx, cfg), a: a, reader: make(chan struct{}, 1), model: closer, rec: cfg.Rollout, told: told}
	if a.prewarm {
		_ = s.Prewarm(ctx) // the session has just started: it takes it
	}
	return s
}

// thread is the writer of a session about to start with cfg, which gets its
// id here, with what it tells the model (instruct) and with ts, its
// DynamicTools: nil without a store. Lesson 38; the store's since Lesson 43,
// which Create asks for it.
func (a *Agent) thread(cfg *session.Config, told *BaseInstructions, ts []DynamicTool) threadstore.Thread {
	if a.store == nil {
		return nil
	}
	meta := a.newMeta(cfg)
	meta.BaseInstructions, meta.HandedOff = told, cfg.HandedOff
	if len(ts) > 0 { // Lesson 66
		meta.DynamicTools = &ts
	}
	t, err := a.store.Create(meta)
	if err != nil {
		// Local fails without a folder or an id, and has both; another
		// store may fail for its own reasons: the session runs, and
		// keeps nothing, as without a store.
		return nil
	}
	return t
}

// newMeta gives a session about to start with cfg its id, and is the first
// line of its file: the Agent's, with its id and where it runs.
func (a *Agent) newMeta(cfg *session.Config) SessionMeta {
	cfg.ID = ids.NewV7()
	meta := a.meta
	meta.ID, meta.SessionID, meta.Timestamp, meta.DynamicTools, meta.BaseInstructions = cfg.ID, "", "", nil, nil
	if meta.ToolOutputs = nil; cfg.OutputsDir != "" { // Lesson 92
		meta.AddToolOutputs(filepath.Join(cfg.OutputsDir, cfg.ID))
	}
	meta.Cwd = cfg.Cwd
	if meta.Cwd == "" {
		meta.Cwd, _ = os.Getwd() // where the session's commands run
	}
	return meta
}

// written is what a session's Recorder calls once all it wrote is in its
// file (rollout.Options.Written): the index reads it, if there is one. A
// Sync that fails is let go: the session goes on, its file is whole, and
// the next Sync reads what this one did not. Codex only logs a failed
// write of what its database reads from a file, so that "a corrupted
// optional state DB does not make JSONL transcript durability look
// broken" (thread-store's local/update_thread_metadata.rs). Lesson 42.
func (a *Agent) written() func(string) {
	if a.index == nil {
		return nil
	}
	return func(path string) { _ = a.index.Sync(path) }
}

// RolloutPath is where the session writes itself down: its file, made as
// the first turn starts. "" if it writes nothing (Config.SessionsDir),
// or its store keeps no file (threadstore.Thread.Path, Lesson 43).
// Lesson 38.
func (s *Session) RolloutPath() string {
	if s.rec == nil {
		return ""
	}
	return s.rec.Path()
}

// AgentsMD are the files the session's rules are from (Config.AgentsMD), as of
// its last request, in the order the model reads them in: which, and how much
// of each. nil: it has none. Lesson 81.
func (s *Session) AgentsMD() []RuleFile { return s.s.AgentsMD() }

// Prewarm gets the session's model ready for the next turn, while the
// user is still typing: over a WebSocket, the connection is opened, or
// opened again if the server has closed it since, and the next turn's
// request sent ahead, with generate false and without the user's words.
// The next turn carries on from it, and sends what is new. A model that
// is no WebSocket fetches its token, if it has a provider's command for
// one. Call it as a session starts (Config.Prewarm does) and when it has
// been idle a while; a turn running, a warmup on its way, it does nothing.
// It does not wait: the next turn waits for the warmup, for
// Config.PrewarmWait at most. A warmup that fails is not reported: the
// turn does what it would have done without. Prewarm returns an error
// only if the session is closed. Codex's CodexThread::prewarm. Lesson 33.
func (s *Session) Prewarm(ctx context.Context) error {
	_, err := s.s.Submit(ctx, session.Prewarm{}) // ErrClosed: session's own
	return err
}

// BackgroundTerminals lists the commands the model started (ExecCommand)
// that the session keeps: the ones still running, and the ones that
// exited but whose end no call has collected yet. Stopping a turn, by
// its ctx, leaves them running. Lesson 50.
func (s *Session) BackgroundTerminals() []BackgroundTerminal { return s.s.BackgroundTerminals() }

// RunningScripts are the cell IDs of the model's scripts that run, those that
// run on when their turn is over among them (CodeModeWait), the oldest first.
// Lesson 72.
func (s *Session) RunningScripts() []int { return s.s.RunningScripts() }

// CleanBackgroundTerminals stops every command the model started that
// still runs, and all they started, and returns once they exited; and every
// script of its that runs (RunningScripts, Lesson 72). A turn
// running goes on. Close stops them too. Codex's TUI does this with
// /stop. Lesson 50.
func (s *Session) CleanBackgroundTerminals(ctx context.Context) error {
	return s.s.CleanBackgroundTerminalsAndWait(ctx)
}

// ContextSize is about how many tokens the next request would have, and how many
// its model takes: what the last reply counted, and a guess at what came after
// it. What the next turn puts in first is not in it: the words it is given, and,
// before the first turn, all that kcodex tells the model. Each request says how
// big it is as it goes (RequestSent.Context). ErrClosed once the session is
// closed. Lesson 88.
func (s *Session) ContextSize(ctx context.Context) (ContextSize, error) {
	return s.s.ContextSize(ctx)
}

// Spent is what the session has used so far, all its requests, those of the
// files it goes on from too: how many, how many tokens of each kind by model,
// and how many the server gave no counts of. It holds no prices: Prices.Bill
// says what it comes to. A turn that just ended is in it. Lesson 89.
func (s *Session) Spent() Account { return s.s.Spent() }

// SpentHere is what of Spent was used since the session was started, resumed
// or forked here: not what its files had already. Lesson 89.
func (s *Session) SpentHere() Account { return s.s.SpentHere() }

// ID is the session's id: a UUID that begins with the time it started.
// Each of its requests carries it. Lesson 30.
func (s *Session) ID() string { return s.s.ID() }

// Close ends the session. A turn still running is stopped: it gets the
// session's 100ms to stop on its own (Lesson 11). Close waits for the
// session's goroutine to stop; closing it again does nothing. Codex's
// shutdown_and_wait. The error, if any, says the session's file is
// missing its last lines: they could not be written (Lesson 38). Once it
// returns, the Agent no longer has the session (Lesson 41).
func (s *Session) Close() error {
	s.closing.Store(true)
	if s.beforeShutdown != nil {
		s.beforeShutdown()
	}
	err := s.s.ShutdownAndWait(context.Background())
	if s.model != nil {
		_ = s.model.Close() // its WebSocket (Lesson 32)
	}
	if s.beforeForget != nil {
		s.beforeForget()
	}
	s.a.forget(s)
	return err
}
