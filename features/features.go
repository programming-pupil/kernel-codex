// Package features is kcodex's feature flags: the behaviors that can be
// turned on and off by name, how far along each one is, and which are on.
// Lesson 19 adds it.
//
// One list says it all: a key, a stage, a default for each feature. The
// config turns them on and off in its [features] table, which merges
// through the layers as any table does: a profile, a project, -c may set
// it. Codex keeps its flags in a crate of their own, codex-features: the
// list is FEATURES, the stages Stage (features/src/lib.rs).
package features

import (
	"fmt"
	"sort"
	"strings"
)

// Stage is how far along a feature is.
type Stage int

const (
	// UnderDevelopment: not done, not for users. Turning one on says so.
	UnderDevelopment Stage = iota
	// Experimental: done enough to try, at one's own risk; it may change
	// or go.
	Experimental
	// Stable: done. The flag stays, to turn the feature off if need be.
	Stable
	// Deprecated: still works, but should not be used anymore. Setting it
	// says what to use instead.
	Deprecated
	// Removed: does nothing anymore. Its key is still taken, so that a
	// config that sets it still loads.
	Removed
)

func (s Stage) String() string {
	switch s {
	case UnderDevelopment:
		return "under development"
	case Experimental:
		return "experimental"
	case Stable:
		return "stable"
	case Deprecated:
		return "deprecated"
	case Removed:
		return "removed"
	}
	return fmt.Sprintf("Stage(%d)", int(s))
}

// Spec is one feature.
type Spec struct {
	// Key is its name, in [features] and for -enable, -disable.
	Key string
	// Stage is how far along it is.
	Stage Stage
	// Default is whether it is on when the config does not say.
	Default bool
	// Doc says what it does, in one line.
	Doc string
	// Instead says, for a deprecated feature, what to use instead.
	Instead string
}

// Registry is a list of features. All is kcodex's; a test may make one of
// its own.
type Registry []Spec

// The keys of kcodex's features.
const (
	// InstantInterrupt: input steered into a turn stops the reply on its
	// way, and the next request carries it at once (Lesson 14).
	InstantInterrupt = "instant_interrupt"
	// UnboundedConnectionRetries: a server that cannot be reached is
	// waited for, without counting the tries (Lesson 15).
	UnboundedConnectionRetries = "unbounded_connection_retries"
	// CliDaybreak: each turn's access program is worked out from the
	// saved Daybreak choice and what the model's catalog entry offers;
	// off, a request carries only a program asked for by name (Lesson 37).
	CliDaybreak = "cli_daybreak"
	// APIKeyCyberAccessPrograms: a program asked for goes along with a
	// request made with an API key; off, asking for one is an error
	// (Lesson 37).
	APIKeyCyberAccessPrograms = "api_key_cyber_access_programs"
	// LocalThreadStoreCompression: as it starts, kcodex compresses, in
	// the background, the session files not written to for a week
	// (Lesson 43). Off by default, as in Codex: a kcodex from before it
	// that shares the kcodex home cannot read a compressed file.
	LocalThreadStoreCompression = "local_thread_store_compression"
	// UnifiedExecTTY: exec_command has a tty parameter, which gives a
	// command a terminal; off, the model is not offered it, and a call
	// that asks for one all the same is refused (Lesson 51).
	UnifiedExecTTY = "unified_exec_tty"
	// ShellSnapshot: a session runs the startup files of the user's shell
	// once, and its commands source what they set up; off, each command
	// runs in a login shell (Lesson 54).
	ShellSnapshot = "shell_snapshot"
	// ViewImage: kcodex exec gives the model view_image, which shows it an
	// image file (Lesson 59). It says whether the tool is there, not
	// whether the model takes pictures: one that does not is told so when
	// it calls, as in Codex.
	ViewImage = "view_image"
	// SleepTool: kcodex exec gives a model with a shell clock.sleep, which
	// waits without a process, until something comes in (Lesson 68).
	SleepTool = "sleep_tool"
	// CurrentTimeReminder: kcodex exec tells the model the time by itself,
	// once a minute at most (Lesson 68). Off by default, as in Codex: a
	// message each time, most of them for nothing.
	CurrentTimeReminder = "current_time_reminder"
	// UntrustedAsToolOutput: what a program brings with a turn and does not
	// vouch for (package hostcontext) is told as the output of a tool, not as
	// a message of the user's between marks. Codex's of the same key. Lesson
	// 82.
	UntrustedAsToolOutput = "untrusted_as_tool_output"
	// CommandSessions: before each request, the model is told which of the
	// commands it started run on, and which exited, if that has changed
	// (Lesson 83).
	CommandSessions = "command_sessions_world_state"
	// DeferredToolWorldState: where the tools come from that the model has to
	// look for is told in the conversation, and again when it is another, not
	// in the description of tool_search (Lesson 84).
	DeferredToolWorldState = "deferred_tool_world_state"
	// IncrementalTools: a new session has its tools in the conversation, and
	// says there what changes, if its model takes it (Lesson 85).
	IncrementalTools = "incremental_tools"
	// IncrementalExecTools: where the model has exec alone, and is told of its
	// tools in the conversation, it is told which of those in exec changed; off:
	// it is given exec anew, and with it all of them (Lesson 86).
	IncrementalExecTools = "incremental_exec_tools"
	// ImageGeneration: kcodex exec gives the model image_gen.imagegen, which
	// has another model make a picture, or change one (Lesson 69). Codex's
	// is on by default, and is only for who has signed in with ChatGPT,
	// where it uses up the plan. Here each picture is paid with the API
	// key: off, until the user says so.
	ImageGeneration = "image_generation"
	// CodeMode: kcodex exec gives the model exec, which runs scripts that
	// call its other tools (Lesson 70). Off by default, as in Codex. There
	// the catalog turns it on all the same, for the models trained on it.
	// Here it stays off until the user says so. Up to Lesson 74 a script that
	// ran wild could take kcodex with it. Now it has a process of its own;
	// whether models do better with exec at what kcodex exec is for, nobody
	// has measured here. On, the catalog says whether the model gets exec
	// alone or beside its tools (Lesson 71).
	CodeMode = "code_mode"
	// CodeModeOnly: exec alone, whatever the catalog says, and CodeMode
	// with it; set to false: exec beside the other tools, whatever the
	// catalog says. Codex's has no such false: its catalog goes before the
	// config. Lesson 71.
	CodeModeOnly = "code_mode_only"
	// SavedOutputs: an output that is too long for the model is saved whole, in
	// a file, and the model is told where. kcodex's own flag: Codex saves only
	// what hooks put out, and has none for that. Lesson 92.
	SavedOutputs = "saved_outputs"
	// WashedOutputs: the model reads what a command wrote the way a person would
	// have seen it in the end: without the progress that was drawn over, without
	// colors, and lines that are the same once. kcodex's own flag: Codex hands the
	// model the bytes. Lesson 93.
	WashedOutputs = "washed_outputs"
	// TerminalScreens: of a program that fills the screen of its terminal, an editor or
	// a menu, the model reads what is on it when a call ends, not what was written to
	// draw it; and the terminal is said to be one that can be drawn on. kcodex's own
	// flag: Codex hands the model the bytes, of a terminal it calls dumb. Lesson 94.
	TerminalScreens = "terminal_screens"
	// AutoCompaction: a conversation that gets too long for the model is made short
	// without being told to. kcodex's own flag: in Codex a user can move the line, but
	// not do without it. Lesson 96.
	AutoCompaction = "auto_compaction"
	// AsyncCompaction: the summary that is to take the place of a conversation is written while
	// the turn goes on, so that nobody waits for it. Codex's, which has it for what the server
	// makes only, and off. Lesson 104.
	AsyncCompaction = "async_compaction"
	// IdleCompaction: shortly before the server may drop a conversation from its cache, while
	// nobody is there, a summary is written, for whoever comes back later than that. kcodex's own
	// flag. Off: it costs something each time, and saves only if they do come back late, and then
	// little more than what is done without it (ShortenedOutputs). Lesson 105.
	IdleCompaction = "idle_compaction"
	// ShortenedOutputs: what tools returned long ago gives way to a few lines and the
	// path of a file with all of it, once that is cheaper than to go on sending it. kcodex's
	// own flag: Codex keeps all of it till the conversation is compacted. Lesson 101.
	ShortenedOutputs = "shortened_outputs"
	// FittedOutputs: of what a tool returns the model gets no more than there is room for
	// before the conversation is made short, where that is less than it gets as a rule. kcodex's
	// own flag: Codex cuts at the same length however little room there is; Gemini CLI has it
	// follow the room. Off: with a window as large as they are, and AsyncCompaction, it never
	// comes to that; in a small one it helped with one task, and was in the way of another.
	// Lesson 106.
	FittedOutputs = "fitted_outputs"
	// TokenBudget: the model may ask how much more goes into the conversation, with the tool
	// get_context_remaining, and is told once when there is little left. Off, as in Codex:
	// told or not, gpt-6-luna did the same, and it never asked. Lesson 106. And it may leave what
	// was done behind, and go on in a new context window, with the tool new_context. It did if the
	// user said so, and by itself never. Lesson 107. Codex's flag, which does more there: a
	// conversation that gets too long is left behind too, and not summed up.
	TokenBudget = "token_budget"
	// ReadOnlyCommands: a command that is known to change nothing runs without the user being
	// asked. kcodex's own flag, for who wants to be asked about all of them, or an admin who
	// does: Codex had a list like it, with no flag, and took it out in August of 2026, for its
	// sandbox holds what it lets run. Lesson 111.
	ReadOnlyCommands = "read_only_commands"
	// UIPlugins: the programs of the config's [ui_plugins] may write a line
	// into kcodex's screen. kcodex's own flag: Codex's plugin host has none,
	// for nothing starts it yet. Lesson 75.
	UIPlugins = "ui_plugins"
)

// All is kcodex's features. Their stages and defaults are Codex's, but
// for SavedOutputs, WashedOutputs, TerminalScreens, AutoCompaction, IdleCompaction, ShortenedOutputs,
// FittedOutputs, ReadOnlyCommands and UIPlugins, which Codex does not have, and the defaults of ImageGeneration, of AsyncCompaction,
// which Codex has off, and of CommandSessions
// and IncrementalExecTools, which Codex turned on after v0.172 (PRs 65746 and
// 68665): its instant_interrupt is under development, yet on by default.
var All = Registry{
	{
		Key: InstantInterrupt, Stage: UnderDevelopment, Default: true,
		Doc: "input steered into a turn stops the reply on its way",
	},
	{
		Key: UnboundedConnectionRetries, Stage: Stable, Default: true,
		Doc: "wait for a server that cannot be reached, without counting the tries",
	},
	{
		Key: CliDaybreak, Stage: Stable, Default: true,
		Doc: "pick each turn's access program from the saved Daybreak choice and the model's catalog entry",
	},
	{
		Key: APIKeyCyberAccessPrograms, Stage: Stable, Default: true,
		Doc: "send an access program asked for with an API key",
	},
	{
		Key: LocalThreadStoreCompression, Stage: UnderDevelopment, Default: false,
		Doc: "compress the session files not written to for a week, in the background",
	},
	{
		Key: UnifiedExecTTY, Stage: Stable, Default: true,
		Doc: "let the model ask for a terminal for a command it runs",
	},
	{
		Key: ShellSnapshot, Stage: Stable, Default: true,
		Doc: "run the shell's startup files once per session, for all its commands",
	},
	{
		Key: ViewImage, Stage: Stable, Default: true,
		Doc: "let the model look at an image file",
	},
	{
		Key: SleepTool, Stage: Stable, Default: true,
		Doc: "let the model wait without holding a process, until something comes in",
	},
	{
		Key: CurrentTimeReminder, Stage: UnderDevelopment, Default: false,
		Doc: "tell the model the time, once a minute at most",
	},
	{
		Key: UntrustedAsToolOutput, Stage: Stable, Default: true,
		Doc: "tell what the program brings from elsewhere as a tool's output, not as the user's words",
	},
	{
		Key: CommandSessions, Stage: UnderDevelopment, Default: true,
		Doc: "tell the model when a command it left running has exited, or is gone",
	},
	{
		Key: DeferredToolWorldState, Stage: Stable, Default: true,
		Doc: "tell the model in the conversation, not in tool_search, where the tools it can look for come from",
	},
	{
		Key: IncrementalTools, Stage: Stable, Default: true,
		Doc: "tell the model of its tools in the conversation, and then only what changes",
	},
	{
		Key: IncrementalExecTools, Stage: UnderDevelopment, Default: true,
		Doc: "of the tools in exec, tell the model only what changes, not all of exec again",
	},
	{
		Key: SavedOutputs, Stage: Stable, Default: true,
		Doc: "save the outputs that are too long for the model, and tell it where to find all of it",
	},
	{
		Key: WashedOutputs, Stage: Stable, Default: true,
		Doc: "of what commands write, give the model what is to be seen in the end, and lines that are the same once",
	},
	{
		Key: TerminalScreens, Stage: Stable, Default: true,
		Doc: "of a program that fills the screen of its terminal, give the model what is on it",
	},
	{
		Key: AutoCompaction, Stage: Stable, Default: true,
		Doc: "make a conversation short once it is getting too long for the model",
	},
	{
		Key: AsyncCompaction, Stage: UnderDevelopment, Default: true,
		Doc: "write the summary for that ahead, while the turn goes on",
	},
	{
		Key: IdleCompaction, Stage: UnderDevelopment, Default: false,
		Doc: "while nobody is there, write the summary before the server drops the conversation from its cache",
	},
	{
		Key: ShortenedOutputs, Stage: Stable, Default: true,
		Doc: "send what tools returned long ago as a few lines and the path of a file, once that is cheaper",
	},
	{
		Key: FittedOutputs, Stage: Stable, Default: false,
		Doc: "with little room left in the conversation, give the model less of an output than usual, and the rest in a file",
	},
	{
		Key: TokenBudget, Stage: UnderDevelopment, Default: false,
		Doc: "let the model ask how much more goes into the conversation, tell it once when there is little left, and let it go on in a new context window, without a summary",
	},
	{
		Key: ImageGeneration, Stage: Stable, Default: false,
		Doc: "let the model have pictures made, each of them paid with the provider's key",
	},
	{
		Key: CodeMode, Stage: UnderDevelopment, Default: false,
		Doc: "let the model write scripts that call its tools",
	},
	{
		Key: CodeModeOnly, Stage: UnderDevelopment, Default: false,
		Doc: "give the model its tools in scripts alone; not set, the model catalog says",
	},
	{
		Key: ReadOnlyCommands, Stage: Stable, Default: true,
		Doc: "run a command that only looks without asking",
	},
	{
		Key: UIPlugins, Stage: Experimental, Default: false,
		Doc: "let the programs of [ui_plugins] write a line into kcodex's screen",
	},
}

// Lookup finds the feature key.
func (r Registry) Lookup(key string) (Spec, bool) {
	for _, s := range r {
		if s.Key == key {
			return s, true
		}
	}
	return Spec{}, false
}

// Set is which features are on: a key it does not have is off.
type Set map[string]bool

// Enabled reports whether the feature key is on.
func (s Set) Enabled(key string) bool { return s[key] }

// Resolve says which features are on: each at its default, unless table
// (the [features] table of the config in force) says otherwise. A removed
// feature stays as it is: setting it does nothing. A key the registry does
// not have is not a feature: Resolve leaves it to the config's checks.
// Codex's Features::from_sources and apply_map.
func (r Registry) Resolve(table map[string]bool) Set {
	set := Set{}
	for _, s := range r {
		on, ok := table[s.Key]
		if !ok || s.Stage == Removed {
			on = s.Default
		}
		set[s.Key] = on
	}
	return set
}

// Notices are what the user should know about table: each deprecated
// feature it sets, and, all in one, the features under development it
// turns on, unless quiet. A feature on by default says nothing: only the
// ones the config turns on count. Codex says the same
// (unstable_features_warning_event, legacy_usage_notice).
func (r Registry) Notices(table map[string]bool, quiet bool) []string {
	var out, dev []string
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s, ok := r.Lookup(k)
		switch {
		case !ok:
		case s.Stage == Deprecated:
			out = append(out, fmt.Sprintf("[features].%s is deprecated. %s", k, s.Instead))
		case s.Stage == UnderDevelopment && table[k]:
			dev = append(dev, k)
		}
	}
	if len(dev) > 0 && !quiet {
		out = append(out, "under-development features enabled: "+strings.Join(dev, ", ")+
			". They are incomplete and may behave unpredictably. To stop this warning, set "+
			"suppress_unstable_features_warning = true in your config.toml.")
	}
	return out
}
