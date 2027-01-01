package kcodex

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/ask"
	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/plan"
	"github.com/programming-pupil/kernel-codex/promptcache"
	"github.com/programming-pupil/kernel-codex/quota"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/turndiff"
	"github.com/programming-pupil/kernel-codex/userinput"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// What a program needs from the packages below, under this package's
// name, so that it imports this one alone. They are aliases: the same
// types, not copies, so a type switch on kcodex.ToolStarted matches the
// engine's ToolStarted. Codex's codex-core-api is such a list too, of pub
// use lines.
type (
	// Model is who answers a prompt (model.Model).
	Model = model.Model

	// Tool is one tool the model may call (tools.Tool).
	Tool = tools.Tool
	// ToolSpec is what the model sees of a tool (codexapi.Tool).
	ToolSpec = codexapi.Tool
	// ToolResult is what a tool gives the model: Text, or Parts
	// (codexapi.Result), each a ContentPart. Lesson 59.
	ToolResult  = codexapi.Result
	ContentPart = codexapi.ContentPart
	// AutoCompact is when a session makes its conversation short by itself
	// (compact.When). Lesson 96.
	AutoCompact = compact.When
	// CompactBy is who makes a conversation short (compact.By): ByModel or ByServer.
	// Lesson 102.
	CompactBy = compact.By
	// Item is one item of the conversation: a message, a call, its output
	// (codexapi.Item).
	Item = codexapi.Item
	// Response is a reply of the model, whole (codexapi.Response).
	Response = codexapi.Response

	// Compacted and NoSummary are what Compact reports. Lesson 95. Compacting is what
	// a turn reports before it does that by itself; NoRoomError is why one stopped that
	// it did not help. Lesson 96. SummaryCut is what the request for the summary went
	// without, for want of room, and LeftOut how much that was. Lesson 97. Handover is why
	// the model before writes the summary, and HandedOn that it could not. Lesson 98.
	Compacting  = engine.Compacting
	Compacted   = engine.Compacted
	Shortened   = engine.Shortened // Lesson 101
	Going       = engine.Going     // Lesson 99
	Still       = engine.Still     // Lesson 100
	SummaryCut  = engine.SummaryCut
	Handover    = engine.Handover
	HandedOn    = engine.HandedOn
	LeftOut     = compact.LeftOut
	NoSummary   = engine.NoSummary
	SealedFor   = engine.SealedFor   // Lesson 102
	NotByServer = engine.NotByServer // Lesson 102
	// NewWindow is what Compacted says of a new context window: who wanted it, and what is not in
	// it. Lesson 107.
	NewWindow = engine.NewWindow
	// CompactingAhead is what a turn reports as a summary is begun while it goes on, Ahead what
	// Compacted says of one that was put in, and AheadDropped that nothing came of it. Lesson 104.
	CompactingAhead = engine.CompactingAhead
	Ahead           = engine.Ahead
	AheadDropped    = engine.AheadDropped
	// IdleLook is what a session saw that looked, while nobody was there, whether to have a
	// summary written, and AheadReady that the one it began is there. The next Run hands them on,
	// before what the turn does. Lesson 105.
	IdleLook   = engine.IdleLook
	Unwritten  = engine.Unwritten
	AheadReady = engine.AheadReady
	// Unopened is what the server made of the conversation and the model cannot open,
	// Source what a summary is written of then; UnopenedError is why a turn stopped that
	// nobody could help. ThoughtsLeftOut: the same with what a model thought. Lesson 103.
	Unopened        = engine.Unopened
	Source          = engine.Source
	UnopenedError   = session.UnopenedError
	ThoughtsLeftOut = engine.ThoughtsLeftOut
	NoRoomError     = session.NoRoomError
	// Moved is what a turn reports first that goes to another provider than the one that answered
	// last, and NotRead that this one's server does not know a kind of thing in the session.
	// Lesson 108.
	Moved   = engine.Moved
	NotRead = engine.NotRead
	// Event is what a turn reports while it runs (engine.Event); Run hands
	// each one to its caller. These are its kinds.
	Event          = engine.Event
	RequestSent    = engine.RequestSent
	ReplyReceived  = engine.ReplyReceived
	ItemReceived   = engine.ItemReceived
	ToolWriting    = engine.ToolWriting
	ToolStarted    = engine.ToolStarted
	ToolDone       = engine.ToolDone
	OutputCut      = engine.OutputCut // Lesson 91
	InputRecorded  = engine.InputRecorded
	Preempted      = engine.Preempted
	Retrying       = engine.Retrying
	RetryPreempted = engine.RetryPreempted
	// Rerouted, SafetyBuffering and VerificationRecommended: Lesson 36.
	Rerouted                = engine.Rerouted
	SafetyBuffering         = engine.SafetyBuffering
	VerificationRecommended = engine.VerificationRecommended
	// Warning: Lesson 38.
	Warning = engine.Warning
	// TurnDiff: Lesson 57. ChangedFile is a file in it (turndiff.File).
	TurnDiff    = engine.TurnDiff
	ChangedFile = turndiff.File
	// PlanUpdate: Lesson 58. PlanStep is a step of it (plan.Step).
	PlanUpdate = engine.PlanUpdate
	PlanStep   = plan.Step
	// QuestionsPosted: Lesson 62. PostedQuestion is a question in it
	// (ask.Posted), QuestionReply what the user says to one (ask.Reply).
	QuestionsPosted = engine.QuestionsPosted
	PostedQuestion  = ask.Posted
	QuestionReply   = ask.Reply

	// WebSearch is how the model may search the web (websearch.Config).
	// Lesson 63.
	WebSearch         = websearch.Config
	WebSearchMode     = websearch.Mode
	WebSearchLocation = websearch.Location
	// Searcher searches for the tool web.run (session.Searcher): a
	// *codexapi.Client. Lesson 64.
	Searcher = session.Searcher
	// ImageGenConfig is how pictures are made (imagegen.Config). Drawer
	// makes them (session.Drawer): a *codexapi.Client, or a program's own
	// that answers an ImageRequest with an ImageReply. ImageDrawn says that
	// one was made. Lesson 69.
	ImageGenConfig = imagegen.Config
	Drawer         = session.Drawer
	ImageRequest   = codexapi.ImageRequest
	ImageReply     = codexapi.ImageReply
	ImageDrawn     = engine.ImageDrawn

	// Account is what a session has used (spend.Account): Session.Spent.
	// Prices say what it comes to (spend.Prices). Lesson 89.
	Account = spend.Account
	Prices  = spend.Prices

	// Limits is what is known of the limits of the account (quota.Keeper):
	// Config.Limits. Have the clients that send the requests tell it:
	// client.Heard = limits.Heard. Lesson 90.
	Limits = quota.Keeper

	// ContextSize is about how many tokens a request has, and how many fit
	// (tokencount.Size): Session.ContextSize, RequestSent.Context. Lesson 88.
	ContextSize = tokencount.Size

	// Clock is what time comes from (clock.Clock): Config.Clock. Lesson 68.
	Clock = clock.Clock

	// ExternalSchema is the schema of a tool someone else wrote, made
	// ready to send (tools.ExternalSchema). Lesson 48.
	ExternalSchema = tools.ExternalSchema

	// DynamicTool is a tool, or a namespace of them, that the program
	// describes and runs itself (dynamic.Tool): StartOptions. Lesson 66.
	DynamicTool = dynamic.Tool

	// ToolChoice says which tools the model may call
	// (codexapi.ToolChoice): Config.ToolChoice. Lesson 49.
	ToolChoice = codexapi.ToolChoice

	// ToolFormat is the grammar of a custom tool's input
	// (codexapi.ToolFormat). Lesson 56.
	ToolFormat = codexapi.ToolFormat

	// CommandEnv is where the environment of the commands comes from
	// (shellenv.Env): Config.CommandEnv. EnvPolicy says what of it they
	// see (shellenv.Policy). Lesson 53.
	CommandEnv = shellenv.Env
	EnvPolicy  = shellenv.Policy

	// Shell is a shell the commands run in (usershell.Shell):
	// Config.Shell. UserShell makes one of $SHELL. Lesson 54.
	Shell = usershell.Shell

	// OutputLimits are how much is saved of the outputs that are too long for
	// the model. Lesson 92.
	OutputLimits = spill.Limits
)

// UserShell is the shell of a user whose $SHELL is path
// (usershell.User). Lesson 54.
func UserShell(path string) Shell { return usershell.User(path) }

// The modes of a WebSearch (websearch.Disabled and the rest). Lesson 63.
const (
	WebSearchDisabled = websearch.Disabled
	WebSearchCached   = websearch.Cached
	WebSearchIndexed  = websearch.Indexed
	WebSearchLive     = websearch.Live
)

// How long the server keeps what it adds to its cache, at least
// (Config.CacheTTL). Lesson 77.
const (
	CacheTTL30m = promptcache.TTL30m
	CacheTTL12h = promptcache.TTL12h
)

// The modes of a ToolChoice (codexapi.ToolChoiceAuto and the rest).
const (
	ToolChoiceAuto     = codexapi.ToolChoiceAuto
	ToolChoiceNone     = codexapi.ToolChoiceNone
	ToolChoiceRequired = codexapi.ToolChoiceRequired
)

// cloneChoice is a copy of c that the caller's later changes do not reach.
func cloneChoice(c *ToolChoice) *ToolChoice {
	if c == nil {
		return nil
	}
	cc := *c
	cc.Allowed = slices.Clone(c.Allowed)
	return &cc
}

// SessionMeta is what the first line of a session's file says of it
// (rollout.SessionMeta): Config.SessionMeta. Lesson 38.
type SessionMeta = rollout.SessionMeta

// BaseInstructions are what a session tells the model of its work, and who
// wrote them (Session.Instructions). Lesson 78.
type BaseInstructions = rollout.BaseInstructions

// Functions cannot be aliased, so these call through. A generic one could
// not even be put in a variable: tools.New has no value until A is known.

// NewTool makes a Tool of a description and a function that gets the
// arguments decoded into A (tools.New).
func NewTool[A any](spec ToolSpec, run func(ctx context.Context, args A) (string, error)) Tool {
	return tools.New(spec, run)
}

// FunctionTool describes a function tool; parameters is its JSON schema
// (codexapi.FunctionTool).
func FunctionTool(name, description string, parameters json.RawMessage) ToolSpec {
	return codexapi.FunctionTool(name, description, parameters)
}

// NewPartsTool is NewTool for a tool whose results are not text alone
// (tools.NewParts): run returns a Result, with pictures in its Parts. They
// are made ready to be sent as they go into the conversation: big ones
// are made smaller, and one that cannot be sent becomes a line that says
// why. Lesson 59.
func NewPartsTool[A any](spec ToolSpec, run func(ctx context.Context, args A) (ToolResult, error)) Tool {
	return tools.NewParts(spec, run)
}

// TextPart is a piece of text in a ToolResult.
func TextPart(text string) ContentPart { return codexapi.TextPart(text) }

// ImagePart is a picture in a ToolResult: the bytes of a PNG, JPEG or GIF
// file.
func ImagePart(file []byte) ContentPart { return codexapi.ImagePart(images.FileURL(file)) }

// Input is what the user says, when it is more than a string: text and
// pictures, in the order the model is to read them (userinput.Input).
// Pictures first, then what is said of them, as Codex has it. Lesson 60.
type Input = userinput.Input

// InputText is text in an Input.
func InputText(text string) userinput.Part { return userinput.Text(text) }

// InputFile is the picture in the file at path, a PNG, JPEG or GIF. The
// model is told the path, and may name the file to its tools: give one
// that holds in Config.Cwd.
func InputFile(path string) userinput.Part { return userinput.File(path) }

// InputImage is a picture the program has in memory, one the user pasted
// say: the bytes of a PNG, JPEG or GIF file.
func InputImage(file []byte) userinput.Part { return userinput.Image(file) }

// Context is something the program brings with what the user says: the file
// open in the editor, what a page says. The model is told of it before the
// user's words, and again only once it is another; see its fields for what
// the program has to say of it. Lesson 82.
type Context = hostcontext.Context

// ContextRemaining is about how much more goes into a conversation, and what is done once nothing
// does: RequestSent.Remaining. Lesson 106.
type ContextRemaining = compact.Remaining

// Unread is what a server does not read of a conversation: a set of dialect.Namespaces and the
// other kinds there. Lesson 108.
type Unread = dialect.Set

// ContextLimit is how much of a Context's Text the model is told, in tokens:
// of a longer one the start and the end, and a Warning says so.
const ContextLimit = hostcontext.Limit

// InputContext puts c in an Input. It is not in the user's message, but before
// it, and in none of its words: not in the session's title, nor found by a
// search. A turn may be started with nothing else; to steer into one, there
// has to be something said.
func InputContext(c Context) userinput.Part { return userinput.Context(c) }

// NewFreeform makes a Tool of a custom tool's description (CustomTool) and
// a function that gets the text the model wrote, as it wrote it
// (tools.Freeform). Lesson 56.
func NewFreeform(spec ToolSpec, run func(ctx context.Context, input string) (string, error)) Tool {
	return tools.Freeform(spec, run)
}

// CustomTool describes a custom tool, whose input is text that keeps to
// format, or any text if format is nil (codexapi.CustomTool). Lesson 56.
func CustomTool(name, description string, format *ToolFormat) ToolSpec {
	return codexapi.CustomTool(name, description, format)
}

// NamespaceTool describes a namespace of functions (codexapi.NamespaceTool).
// Lesson 47.
func NamespaceTool(name, description string, fns ...ToolSpec) ToolSpec {
	return codexapi.NamespaceTool(name, description, fns...)
}

// PrepareSchema makes the schema of a tool someone else wrote ready to
// send: normalized, cut down to budget bytes, 0 for the default
// (tools.PrepareSchema). Lesson 48.
func PrepareSchema(schema json.RawMessage, budget int) (ExternalSchema, error) {
	return tools.PrepareSchema(schema, budget)
}

// Namespaced puts ts in a namespace: the model calls them as
// namespace.name (tools.Namespaced). Lesson 47.
func Namespaced(namespace, description string, ts ...Tool) []Tool {
	return tools.Namespaced(namespace, description, ts...)
}

// Deferred says of ts that the model may have to look for them before it
// sees them (tools.Deferred, Config.ToolSearchFrom): for tools that come in
// numbers, most of which most sessions do not need. Lesson 65.
func Deferred(ts ...Tool) []Tool { return tools.Deferred(ts...) }

// DirectOnly says of ts that the model calls them itself, and no script
// does (tools.DirectOnly): for tools that wait for a person, and those that
// do what someone should look at one by one. Lesson 71.
func DirectOnly(ts ...Tool) []Tool { return tools.DirectOnly(ts...) }

// How a model gets its tools (Config.ToolMode), if CodeMode is among them.
// Lesson 71.
const (
	ToolModeDirect       = models.ToolModeDirect       // each by itself, and no scripts
	ToolModeCodeMode     = models.ToolModeCodeMode     // each by itself, and exec, which runs scripts, beside them
	ToolModeCodeModeOnly = models.ToolModeCodeModeOnly // exec, and the others in it
)

// DynamicFunction describes a tool of the program's own for one session
// (dynamic.Function); schema is the JSON Schema of its arguments, made
// ready to send as PrepareSchema does. Lesson 66.
func DynamicFunction(name, description, schema string) DynamicTool {
	return dynamic.Function(name, description, schema)
}

// DynamicNamespace puts such tools in a namespace (dynamic.Namespace).
// Lesson 66.
func DynamicNamespace(name, description string, fns ...DynamicTool) DynamicTool {
	return dynamic.Namespace(name, description, fns...)
}

// CheckOutput says how output, what t returned, does not fit the output
// schema t declares (tools.CheckOutput). Lesson 47.
func CheckOutput(t Tool, output string) error { return tools.CheckOutput(t, output) }

// Parallel says t's calls may run alongside other calls (tools.Parallel).
func Parallel(t Tool) Tool { return tools.Parallel(t) }

// FinishOnCancel says t finishes its calls itself when the turn is
// stopped: the turn waits for its result (tools.FinishOnCancel). Lesson 49.
func FinishOnCancel(t Tool) Tool { return tools.FinishOnCancel(t) }

// ReadFile is the read_file tool, below root (tools.ReadFile).
func ReadFile(root *os.Root) Tool { return tools.ReadFile(root) }

// ListDir is the list_dir tool, below root (tools.ListDir).
func ListDir(root *os.Root) Tool { return tools.ListDir(root) }

// ExecCommand is the exec_command tool (tools.ExecCommand): it runs shell
// commands, in Config.Cwd, with the program's own rights: kcodex has no
// sandbox. Each command has to be agreed to (Config.Approve, Lesson 110), and
// that is all that stands between the model and the machine. A command still
// running when its call is done
// runs on, in the session (Session.BackgroundTerminals). Lesson 50. With
// tty, the command gets a terminal, on macOS and Linux. Lesson 51.
func ExecCommand() Tool { return tools.ExecCommand() }

// WriteStdin is the write_stdin tool, which polls the commands
// ExecCommand left running, and types at the ones on a terminal
// (tools.WriteStdin). Lessons 50 and 51.
func WriteStdin() Tool { return tools.WriteStdin() }

// ApplyPatch is the apply_patch tool (tools.ApplyPatch): it changes files
// with a patch, relative paths taken from Config.Cwd. Like ExecCommand's
// commands, it may change any file the program may, and has to be agreed to
// each time (Config.Approve). Lesson 55.
func ApplyPatch() Tool { return tools.ApplyPatch() }

// UpdatePlan is the update_plan tool (tools.UpdatePlan): the model says
// which steps it takes and how far it is, and each time it does a
// PlanUpdate event comes. It changes nothing. Lesson 58.
func UpdatePlan() Tool { return tools.UpdatePlan() }

// BackgroundTerminal is a command the model started that the session
// keeps (unifiedexec.Info). Lesson 50.
type BackgroundTerminal = unifiedexec.Info

// ViewImage is the view_image tool (tools.ViewImage): it shows the model a
// PNG, JPEG or GIF file. Below root, as ReadFile; with nil, any file the
// program may read, for a model that has ExecCommand. Lesson 59.
func ViewImage(root *os.Root) Tool { return tools.ViewImage(root) }

// ImageGen is the image_gen.imagegen tool (tools.ImageGen): it has a
// picture made, or changed, by another model, and shows it to the model
// that called. Each picture costs money, apart from the conversation:
// Config.ImageGen says how good they are, how many, and where they are
// saved; Config.Drawer who makes them. A picture to be changed is read
// below root, or among those made in the session; with a nil root,
// anywhere. Lesson 69.
func ImageGen(root *os.Root) Tool { return tools.ImageGen(root) }

// CodeMode is the tool exec (tools.CodeMode): it runs a script of the
// model's, in JavaScript, that calls the other tools of the turn, twenty in
// one call of the model's, say, which reads only what the script shows. A
// script can do what those tools do, and nothing else: it has no file, no
// network, no environment. Its calls go the way of the model's own, and the
// events have them (ToolStarted.Parent). Lesson 70.
//
// A script that runs wild, or breaks its engine, is stopped, and no harm
// done, if it has a process of its own: call ServeScripts first thing in
// main, or set Config.ScriptHost. Lesson 74.
func CodeMode() Tool { return tools.CodeMode() }

// CodeModeWait is the tool wait (tools.CodeModeWait), for beside CodeMode: a
// script that takes longer than ten seconds, or than it asks for, hands back
// what it has shown so far, and runs on; with wait the model looks in again,
// or stops it. The same when the user says something meanwhile (Steer).
//
// Such a script is the session's. It may run on when its turn is over, but
// starts a call only while a turn runs: the Run that reads that turn has the
// call's events, under the turn before's call (ToolStarted.Parent).
// Interrupting a turn stops the scripts of all turns, CleanBackgroundTerminals
// stops them too, and so does Close. Lesson 72.
//
// What such a script says with notify(), while no call waits for it, goes to
// the model with its next request; no turn is started for it. The events have
// it as InputRecorded, and Item.Notice reads it. What a script keeps for
// later ones with store() is memory of the session's, 16 MB at most, and is
// not there any more when the session is resumed, or forked. Lesson 73.
func CodeModeWait() Tool { return tools.CodeModeWait() }

// GetContextRemaining is the tool get_context_remaining (tools.GetContextRemaining): the model asks
// how much more goes into the conversation. The feature token_budget, which is off, has kcodex
// exec give it one; a program puts it in Config.Tools. Lesson 106.
func GetContextRemaining() Tool { return tools.GetContextRemaining() }

// NewContext is the tool new_context (tools.NewContext): the model leaves what was done so far
// behind, and goes on in a new context window with what was said and a note of its own. The turn's
// Compacted says so, with New. The user has not agreed to it: Agent.Rollback brings back what was
// before. The feature token_budget, which is off, has kcodex exec give the model this one; a program
// puts it in Config.Tools. Not with Config.AutoCompact.Off: then the model is refused. Lesson 107.
func NewContext() Tool { return tools.NewContext() }

// CurrTime is the tool clock.curr_time (tools.CurrTime): the time, in UTC,
// by Config.Clock. A model whose catalog entry does not list clock is not
// given it. Lesson 68.
func CurrTime() Tool { return tools.CurrTime() }

// Sleep is the tool clock.sleep (tools.Sleep): the turn waits as long as the
// model says, 12 hours at most, or until something comes in: what Steer
// brings, an answer to a question the model did not wait for. It waits by
// Config.Clock. The turn holds its room meanwhile (Config.MaxTurns), and
// may end hours after it began. A model whose catalog entry does not list
// clock is not given it. Lesson 68.
func Sleep() Tool { return tools.Sleep() }

// DefaultTimeReminder is a Config.TimeReminder of a minute: a turn of fifty
// quick requests in five minutes is told the time five times. Codex's
// default is a second, which is before nearly every request. Lesson 68.
const DefaultTimeReminder = time.Minute

// Environment says how the model is told where it works
// (Config.Environment). Lesson 80.
type Environment = environment.Config

func cloneEnvironment(e *Environment) *Environment {
	if e == nil {
		return nil
	}
	c := *e
	return &c
}

// AgentsMD says which rules the model is told, and where they are
// (Config.AgentsMD). Lesson 81.
type AgentsMD = agentsmd.Config

func cloneAgentsMD(a *AgentsMD) *AgentsMD {
	if a == nil {
		return nil
	}
	c := *a
	c.Fallbacks, c.RootMarkers = slices.Clone(a.Fallbacks), slices.Clone(a.RootMarkers)
	return &c
}

// RuleFile is one of the files a session's rules are from (Session.AgentsMD).
type RuleFile = agentsmd.Source
