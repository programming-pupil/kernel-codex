package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/provider"
)

// DefaultSystemFile is the machine's config file, for every user on it.
// Codex's is /etc/codex/config.toml.
const DefaultSystemFile = "/etc/kcodex/config.toml"

// FileName is the name of a config file, in the kcodex home and in a
// project's .kcodex folder.
const FileName = "config.toml"

// Home finds the kcodex home, where the user's config.toml lives. env is
// $KCODEX_HOME, which the program reads (a library reads no environment):
// if set, it must be a folder that is there, and Home returns its real
// path, links resolved; if not, the home is ~/.kcodex, there or not.
// Codex's CODEX_HOME follows the same rules (find_codex_home,
// utils/home-dir/src/lib.rs). kcodex has a home of its own, apart from
// Codex's ~/.codex: the two do not read the same keys.
func Home(env string) (string, error) {
	if env == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot find the home folder: %w", err)
		}
		return filepath.Join(h, ".kcodex"), nil
	}
	fi, err := os.Stat(env)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("KCODEX_HOME points to %q, but that path does not exist", env)
	case err != nil:
		return "", fmt.Errorf("KCODEX_HOME %q: %w", env, err)
	case !fi.IsDir():
		return "", fmt.Errorf("KCODEX_HOME points to %q, but that path is not a folder", env)
	}
	return realPath(env)
}

// realPath is path made absolute, its links resolved.
func realPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// Options says what Load reads.
type Options struct {
	// Home is the kcodex home (Home finds it): the user layer is its
	// config.toml.
	Home string
	// SystemFile is the system layer's file. "": DefaultSystemFile.
	SystemFile string
	// RequirementsFile is the admin's requirements. "": requirements.toml
	// in the system file's folder, /etc/kcodex/requirements.toml. Lesson
	// 20.
	RequirementsFile string
	// ManagedFile is the admin's managed config, the highest layer. "":
	// managed_config.toml in the system file's folder. Lesson 20.
	ManagedFile string
	// Fetch gets the bundle of the config server the requirements name.
	// nil: FetchBundle, which waits FetchTimeout at most. Lesson 20.
	Fetch func(baseURL string) (*Bundle, error)
	// Profile is the profile picked on the command line (-p): its file,
	// ProfileFile, is a layer on top of the user's, so it holds only what
	// differs. "": none. Lesson 19.
	Profile string
	// Cwd is the working directory: the project layers are those of the
	// project it is in. "": no project layers.
	Cwd string
	// Overrides are what the command line sets, the highest layer.
	Overrides []Override
	// Strict makes a key kcodex does not read an error, not a warning:
	// in a file read, but for a project's the user does not trust, and on
	// the command line. Codex's --strict-config. Lesson 19.
	Strict bool
}

// Load reads the layers, lowest first: the defaults, the system file, the
// config fragments of the admin's config server if the requirements name
// one, the user file, the profile's file if one is picked, the project's
// files, the command line, and the admin's managed file if there is one. A
// file that is not there is an empty layer, but for the profile's: one
// asked for by name must be there; and for the managed file, which has no
// layer then. A file that is not TOML is an error, which says where, unless
// it is in a project the user does not trust; with o.Strict, so is a key
// kcodex does not read.
//
// Load reads the admin's requirements too, which are not layers: Enforce
// applies them on top of the layers (Lesson 20). No requirements file:
// nothing is required. If they name a config server, its requirements
// fragments go on top of them; and if it cannot be reached, Load fails.
func Load(o Options) (*Stack, error) {
	sysFile := o.SystemFile
	if sysFile == "" {
		sysFile = DefaultSystemFile
	}
	reqFile := o.RequirementsFile
	if reqFile == "" {
		reqFile = filepath.Join(filepath.Dir(sysFile), RequirementsName)
	}
	managedFile := o.ManagedFile
	if managedFile == "" {
		managedFile = filepath.Join(filepath.Dir(sysFile), ManagedName)
	}
	managed, err := readLayer(Managed, managedFile, o.Strict)
	if err != nil {
		return nil, err
	}
	// The managed layer is on top of all the others. Codex's is there
	// only if its file is (load_config_layers_state).
	var top []Layer
	if !managed.Missing {
		top = append(top, managed)
	}
	// The requirements are not checked as a config file is: their keys
	// are not a config's. Rules says what is wrong with them.
	sysReq, err := readLayer(System, reqFile, false)
	if err != nil {
		return nil, err
	}
	req := Requirements{Layers: []Layer{sysReq}}
	cloud, warnings, err := loadCloud(o, &req, reqFile)
	if err != nil {
		return nil, err
	}
	system, err := readLayer(System, sysFile, o.Strict)
	if err != nil {
		return nil, err
	}
	userFile := filepath.Join(o.Home, FileName)
	user, err := readLayer(User, userFile, o.Strict)
	if err != nil {
		return nil, err
	}
	flags := FlagsLayer(o.Overrides)
	flagsDir := o.Cwd
	if flagsDir == "" {
		flagsDir = o.Home
	}
	if o.Strict {
		if err := checkStrictFlags(flags); err != nil {
			return nil, err
		}
	}
	s := &Stack{Layers: []Layer{DefaultsLayer(), system}, Requirements: req, Warnings: warnings, flagsDir: flagsDir}
	s.Layers = append(append(s.Layers, cloud...), user)
	if o.Profile != "" {
		profile, err := readProfile(o.Home, o.Profile, o.Strict)
		if err != nil {
			return nil, err
		}
		s.Layers = append(s.Layers, profile)
	}
	if o.Cwd != "" {
		// Every layer but the project's own decides what the project
		// is and whether to trust it: the command line too, and the
		// admin's managed file, on top, as in Codex
		// (merge_managed_config_for_discovery): an admin may trust a
		// project, or not, for everyone.
		outside := &Stack{Layers: append(append(slices.Clone(s.Layers), flags), top...)}
		v, err := outside.Values()
		if err != nil {
			return nil, err
		}
		project, layers, warnings, err := loadProject(o.Cwd, o.Home, userFile, v, outside.Origins(), o.Strict)
		if err != nil {
			return nil, err
		}
		s.Project = project
		s.Warnings = append(s.Warnings, warnings...)
		s.Layers = append(s.Layers, layers...)
	}
	s.Layers = append(append(s.Layers, flags), top...)
	return s, s.checkSandboxMode()
}

// ProfileSuffix ends the name of a profile's file: work.config.toml, in
// the kcodex home, is the profile work. Codex's suffix is the same.
const ProfileSuffix = ".config.toml"

// profileName is what a profile may be called: letters, digits, _ and -.
var profileName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// CheckProfile says whether name may be a profile's: a plain name, with no
// / and no .., so that the profile's file is in the kcodex home and nowhere
// else. Codex checks its --profile the same way, as it reads the command
// line (ProfileV2Name).
func CheckProfile(name string) error {
	if !profileName.MatchString(name) {
		return fmt.Errorf("invalid profile name %q: use a plain name, such as work", name)
	}
	return nil
}

// ProfileFile is the file of the profile name, in the kcodex home.
func ProfileFile(home, name string) (string, error) {
	if err := CheckProfile(name); err != nil {
		return "", err
	}
	return filepath.Join(home, name+ProfileSuffix), nil
}

// readProfile reads the profile name as a layer. Its file must be there:
// the user asked for it by name, and a name mistyped must not pass for a
// profile that sets nothing. Codex takes a missing file for an empty
// layer: its TUI writes the settings changed under a profile into that
// file, and makes it then.
func readProfile(home, name string, strict bool) (Layer, error) {
	file, err := ProfileFile(home, name)
	if err != nil {
		return Layer{}, err
	}
	l, err := readLayer(Profile, file, strict)
	if err == nil && l.Missing {
		err = fmt.Errorf("profile %s: there is no %s", name, file)
	}
	return l, err
}

// ReadLayer reads a config file as a layer of kind.
func ReadLayer(kind Kind, file string) (Layer, error) {
	return readLayer(kind, file, false)
}

// readLayer is ReadLayer; with strict, a key kcodex does not read is an
// error.
func readLayer(kind Kind, file string, strict bool) (Layer, error) {
	l := Layer{Kind: kind, Path: file, Values: map[string]any{}}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		l.Missing = true
		return l, nil
	}
	if err != nil {
		return Layer{}, err
	}
	if l.Values, err = parseFile(file, b); err != nil {
		return Layer{}, err
	}
	l.raw = b
	if strict {
		if err := checkStrict(file, b, l.Values); err != nil {
			return Layer{}, err
		}
	}
	return l, nil
}

// parseFile reads a config file's TOML; an error says the file, the line
// and the column.
func parseFile(file string, b []byte) (map[string]any, error) {
	var v map[string]any
	if err := toml.Unmarshal(b, &v); err != nil {
		var de *toml.DecodeError
		if errors.As(err, &de) {
			row, col := de.Position()
			if file == "" { // text that is no file's (Lesson 21)
				return nil, fmt.Errorf("line %d, column %d: %s", row, col, strings.TrimPrefix(err.Error(), "toml: "))
			}
			return nil, fmt.Errorf("%s:%d:%d: %s", file, row, col, strings.TrimPrefix(err.Error(), "toml: "))
		}
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if v == nil {
		v = map[string]any{}
	}
	return v, nil
}

// Name says which layer l is: its kind, and its file or folder if any.
func (l *Layer) Name() string {
	if l.Path == "" {
		return l.Kind.String()
	}
	return l.Kind.String() + " " + l.Path
}

// Values are the settings kcodex reads, out of the configuration in force.
// Keys are Codex's where they mean the same. Its fields are the list of
// the keys there are: a key that is not one of them is let through, with
// a warning, or is an error with Options.Strict (check.go).
type Values struct {
	// Model is the model to ask for.
	Model string `toml:"model"`
	// ReasoningEffort is how hard the model thinks: "low", "medium",
	// "high". Not set: the model's default (Lesson 24).
	ReasoningEffort string `toml:"model_reasoning_effort"`
	// ReasoningSummary asks for a summary of the reasoning: "auto",
	// "concise", "detailed", "none". Not set: the model's default.
	// Lesson 24.
	ReasoningSummary string `toml:"model_reasoning_summary" enum:"auto,concise,detailed,none"`
	// Verbosity is how much the model writes: "low", "medium", "high".
	// Not set: the model's default. Lesson 24.
	Verbosity string `toml:"model_verbosity" enum:"low,medium,high"`
	// ServiceTier is the tier to ask for: "fast" (priority), "flex",
	// "default". Lesson 24.
	ServiceTier string `toml:"service_tier"`
	// HideAgentReasoning keeps exec from printing the reasoning summaries.
	// Lesson 24.
	HideAgentReasoning bool `toml:"hide_agent_reasoning"`
	// Daybreak is the saved Daybreak choice: on, each turn asks for the
	// Daybreak access program its model takes; off, standard, if the
	// model's catalog entry lists it (Lesson 37). Codex's daybreak,
	// "Default Daybreak preference for new threads and non-interactive
	// turns"; not set, off.
	Daybreak bool `toml:"daybreak"`
	// OpenAIBaseURL is where requests go, if $OPENAI_BASE_URL is not set.
	OpenAIBaseURL string `toml:"openai_base_url"`
	// ModelProvider is the provider the requests go to, by id: one built
	// into kcodex (openai, ollama, lmstudio) or one of ModelProviders.
	// "": openai. A project may not set it. Lesson 26.
	ModelProvider string `toml:"model_provider"`
	// ModelProviders are the config's own providers, by id: where each
	// one's requests go, and how (package provider). An id may not be a
	// built-in one's. A project may not set them. Lesson 26.
	ModelProviders map[string]provider.Info `toml:"model_providers"`
	// OSSProvider is the server on this machine exec -oss runs on when
	// -local-provider does not say: "ollama" or "lmstudio". Lesson 28.
	OSSProvider string `toml:"oss_provider" enum:"lmstudio,ollama"`
	// ProjectRootMarkers are the names whose presence in a folder marks
	// it as a project's root.
	ProjectRootMarkers []string `toml:"project_root_markers"`
	// ProjectDocMaxBytes is how much of a project's AGENTS.md files the model
	// is told, all of them together, in bytes: not set, 32 KiB
	// (agentsmd.DefaultMaxBytes); 0, none is read. The user's own, in the
	// kcodex home, is read all the same. Lesson 81.
	ProjectDocMaxBytes *int `toml:"project_doc_max_bytes"`
	// ProjectDocFallbackFilenames are the names a folder's rules may have if
	// it has no AGENTS.md, in the order to try them: ["CLAUDE.md"], say.
	// Lesson 81.
	ProjectDocFallbackFilenames []string `toml:"project_doc_fallback_filenames"`
	// Projects say, per project folder, whether the user trusts it.
	Projects map[string]ProjectConfig `toml:"projects"`
	// Features turn features on and off, by key (package features): what
	// is not set has its default. Lesson 19.
	Features map[string]bool `toml:"features" keys:"features"`
	// SuppressUnstableFeaturesWarning keeps exec from warning about the
	// features under development the config turns on.
	SuppressUnstableFeaturesWarning bool `toml:"suppress_unstable_features_warning"`
	// Responses says how replies are taken up.
	Responses ResponsesConfig `toml:"responses"`

	// ModelContextWindow, if more than 0, is the model's context window,
	// in tokens, in place of its catalog entry's; at most the entry's
	// max_context_window. Lesson 22.
	ModelContextWindow int64 `toml:"model_context_window"`
	// ModelAutoCompactTokenLimit, if more than 0, is when the history is
	// compacted, in tokens; at most 90% of the window all the same.
	ModelAutoCompactTokenLimit int64 `toml:"model_auto_compact_token_limit"`
	// ModelAutoCompactTokenLimitScope is what the limit counts: all of a
	// request (total, the default), or what came since the history was last
	// compacted (body_after_prefix); then it may be anything the window holds.
	// Lesson 96.
	ModelAutoCompactTokenLimitScope string `toml:"model_auto_compact_token_limit_scope" enum:"total,body_after_prefix"`
	// ModelPostTurnCompactThresholdPercent, if more than 0, has the history
	// compacted at the end of a turn too, from so many percent of the usable
	// window on. 0 to 100. Lesson 96.
	ModelPostTurnCompactThresholdPercent int `toml:"model_post_turn_compact_threshold_percent"`
	// ModelAsyncCompactThresholdPercent, if more than 0, is from how many percent of the window
	// on the summary is written ahead, while the turn goes on (the feature async_compaction).
	// 1 to 89: at 90 the conversation is made short, and the user waits. Codex has it in
	// [features.async_compaction]. Lesson 104.
	ModelAsyncCompactThresholdPercent int `toml:"model_async_compact_threshold_percent"`
	// ModelIdleCompactLeadMinutes, if more than 0, is how many minutes before the server may drop
	// the conversation from its cache a summary is written, while nobody is there (the feature
	// idle_compaction). 1 to 29. Codex has no such thing. Lesson 105.
	ModelIdleCompactLeadMinutes int `toml:"model_idle_compact_lead_minutes"`
	// ModelIdleCompactMinTokens, if more than 0, is how many tokens the conversation has to have
	// for that. Fewer than it takes for the summary to be worth it change nothing. Lesson 105.
	ModelIdleCompactMinTokens int64 `toml:"model_idle_compact_min_tokens"`
	// ModelContextReminderTokens, if more than 0, is with how many tokens left before the
	// conversation is made short the model is told that there is little left (the feature
	// token_budget). 0: the model's entry says, or it is some 6,000. Codex has it in
	// [features.token_budget], reminder_threshold_tokens. Lesson 106.
	ModelContextReminderTokens int64 `toml:"model_context_reminder_tokens"`
	// ToolOutputTokenLimit, if more than 0, is how much of a tool's output
	// is kept, in tokens: 4 bytes a token, for a model whose catalog entry
	// counts bytes.
	ToolOutputTokenLimit int64 `toml:"tool_output_token_limit"`
	// ModelCatalogJSON, if not "", is a file with a model catalog to use in
	// place of the one built in: all of it, none of the built-in one is
	// left. A relative path is relative to the folder of the file that
	// sets it (paths.go).
	ModelCatalogJSON string `toml:"model_catalog_json" path:"file"`
	// ModelInstructionsFile, if not "", is a file whose text new sessions
	// start with, in place of the system prompt kcodex or the catalog has
	// for the model, all of it: no line of that is left, not even what it
	// says of asking before something is deleted. To add to the prompt is
	// for DeveloperInstructions. A relative path is relative to the folder
	// of the file that sets it. A project the user trusts may set it, as in
	// Codex. Lesson 78.
	ModelInstructionsFile string `toml:"model_instructions_file" path:"file"`
	// Instructions, if not "", is that text itself, for one short enough to
	// stand in the config; ModelInstructionsFile goes before it. Codex reads
	// it the same way (core/src/config/mod.rs), though its documentation has
	// "Reserved for future use" for it. Lesson 82.
	Instructions string `toml:"instructions"`
	// DeveloperInstructions, if not "", are added to the system prompt, none
	// of which they replace: a developer message right after it. The model
	// puts it above what the user says in the chat, this user's own words
	// too: AGENTS.md is for what those may overrule. Lesson 82.
	DeveloperInstructions string `toml:"developer_instructions"`
	// CompactPrompt, if not "", is what the model is asked for a summary of a
	// long conversation with, in the place of kcodex's own prompt, all of it.
	// A project the user trusts may set it, as in Codex. Lesson 95.
	CompactPrompt string `toml:"compact_prompt"`
	// CompactWith is who makes a long conversation short: "model", which writes a
	// summary, or "server", which makes something only models of the same family
	// can read. Not set: the model. Codex has no such key: it is the server
	// wherever the provider can. Lesson 102.
	CompactWith string `toml:"compact_with" enum:"model,server"`
	// IncludeEnvironmentContext, if false, keeps from the model where it
	// works: the directory, the shell, the system, the day, the time zone.
	// IncludeEnvironmentContextTime, if false, keeps the last two. Not set:
	// true, as in Codex. Lesson 80.
	IncludeEnvironmentContext     *bool `toml:"include_environment_context"`
	IncludeEnvironmentContextTime *bool `toml:"include_environment_context_time"`
	// IncludePermissionsInstructions, if false, keeps from the model what runs at once, what
	// the user is asked about, and what they agreed to already. It changes nothing of what
	// runs. Not set: true, as in Codex. Lesson 113.
	IncludePermissionsInstructions *bool `toml:"include_permissions_instructions"`
	// ResponsesAPIMetadata is the user's own metadata: it goes with each
	// request, in the turn's metadata, for whoever reads the requests on
	// the way or at the server; the model never sees it. A project may
	// not set it (denied). Values checks it (model.CheckExtra). Lesson 30.
	ResponsesAPIMetadata map[string]string `toml:"responses_api_metadata"`

	// ShellEnvironmentPolicy says which of the program's variables the
	// commands kcodex runs see (shell_environment.go). Lesson 53.
	ShellEnvironmentPolicy ShellEnvironmentPolicy `toml:"shell_environment_policy"`
	// AllowLoginShell, if false, keeps the model's commands from login
	// shells: a call that asks for one is refused. Not set: true. The
	// commands the user types run in one either way. Lesson 54.
	AllowLoginShell *bool `toml:"allow_login_shell"`
	// ApprovalPolicy says whether somebody has to agree to a command, a patch or
	// what is typed at a program, before it runs: "on-request" and "untrusted" ask
	// about each, as long as there is no sandbox (package session says how they
	// differ), and "never" asks about none, and runs none. Not set: on-request, as
	// in Codex. There is no value for "runs, and nobody is asked": that is a flag,
	// -yolo, for one run at a time, and no file can say it, a project's least of
	// all. Lesson 110.
	ApprovalPolicy string `toml:"approval_policy" enum:"untrusted,on-request,never"`

	// DefaultPermissions is the profile that says what the model may read and write: one of kcodex's own,
	// :read-only, :workspace, :danger-full-access, or one of Permissions. Not set: :workspace. Who else has a
	// say in it, Stack.Profiles puts together. Lesson 119.
	DefaultPermissions string `toml:"default_permissions"`
	// Permissions are the profiles, by name. A project may have some, and choose one: it takes away from the
	// user's. Lesson 119.
	Permissions map[string]PermissionProfile `toml:"permissions"`

	// WebSearch is how far the model may search the web, with the tool the
	// server runs (package websearch): "disabled", "cached", "indexed" or
	// "live". Not set: disabled, where Codex's is cached. Lesson 63.
	WebSearch string `toml:"web_search" enum:"disabled,cached,indexed,live"`

	// Tools says which tools the model gets that it does not get anyway,
	// and which it does not get after all. Lessons 58 and 61.
	Tools ToolsConfig `toml:"tools"`

	// UIPlugins are the programs that may write a line into kcodex's
	// screen, by name (ui_plugins.go), if the feature ui_plugins is on. A
	// project may not set them (denied). Lesson 75.
	UIPlugins map[string]UIPlugin `toml:"ui_plugins"`
}

// ToolsConfig is the [tools] table.
type ToolsConfig struct {
	// UpdatePlan gives the model update_plan, the tool to say its plan
	// with. Not set: it does not get it, as in Codex.
	UpdatePlan ToolConfig `toml:"update_plan"`
	// RequestUserInput lets the model ask the user, where there is one to
	// ask (AskUser). Codex's key, and its default. Lesson 61.
	RequestUserInput struct {
		Enabled *bool `toml:"enabled"`
	} `toml:"experimental_request_user_input"`
	// WebSearch is how to search; whether to is web_search. Lesson 63.
	WebSearch WebSearchConfig `toml:"web_search"`
	// ImageGen is how pictures are made; whether they are is the feature
	// image_generation. Lesson 69.
	ImageGen ImageGenConfig `toml:"image_gen"`
}

// AskUser says whether the model may ask the user: not set, it may.
// Lesson 61.
func (c ToolsConfig) AskUser() bool {
	return c.RequestUserInput.Enabled == nil || *c.RequestUserInput.Enabled
}

// ToolConfig is the table of one tool.
type ToolConfig struct {
	Enabled bool `toml:"enabled"`
}

// ResponsesConfig is the [responses] table.
type ResponsesConfig struct {
	// ProcessMode is when the items of a reply are taken up: "streaming",
	// as they come in, or "after_complete_response", once it is whole.
	// "": streaming. Codex's [responses] process_mode.
	ProcessMode string `toml:"process_mode" enum:"streaming,after_complete_response"`
}

// ProjectConfig is what the user's config says of one project.
type ProjectConfig struct {
	// TrustLevel is "trusted", "untrusted", or "" (not said).
	TrustLevel string `toml:"trust_level" enum:"trusted,untrusted"`
}

// Values reads the configuration in force into Values. A value of the
// wrong type, or not one of those its key takes (an enum tag), is an
// error that says which layer set it.
func (s *Stack) Values() (Values, error) {
	var v Values
	if err := s.checkShellEnvironment(); err != nil {
		return v, err
	}
	b, err := toml.Marshal(s.Effective())
	if err != nil {
		return v, fmt.Errorf("config: %w", err)
	}
	if err := toml.Unmarshal(b, &v); err != nil {
		return v, s.blame(err)
	}
	if err := s.checkEnums(reflect.ValueOf(v), nil); err != nil {
		return v, err
	}
	if err := s.resolvePaths(&v); err != nil {
		return v, err
	}
	if err := s.checkMetadata(v.ResponsesAPIMetadata); err != nil {
		return v, err
	}
	if err := s.checkImageGen(v); err != nil {
		return v, err
	}
	if err := s.checkUIPlugins(v); err != nil {
		return v, err
	}
	if err := s.checkWebSearch(v); err != nil {
		return v, err
	}
	if n := v.ProjectDocMaxBytes; n != nil && *n < 0 {
		const key = "project_doc_max_bytes"
		return v, fmt.Errorf("config: %s = %d%s: want 0 or more", key, *n, s.from(key))
	}
	if n := v.ModelPostTurnCompactThresholdPercent; n < 0 || n > 100 { // Lesson 96
		const key = "model_post_turn_compact_threshold_percent"
		return v, fmt.Errorf("config: %s = %d%s: want 0 to 100", key, n, s.from(key))
	}
	if n := v.ModelAsyncCompactThresholdPercent; n < 0 || n > compact.MostAhead { // Lesson 104
		const key = "model_async_compact_threshold_percent"
		return v, fmt.Errorf("config: %s = %d%s: want 1 to %d, for at 90%% of the window the conversation is made short; the feature async_compaction, off, does without", key, n, s.from(key), compact.MostAhead)
	}
	if n := v.ModelIdleCompactLeadMinutes; n < 0 || time.Duration(n)*time.Minute >= compact.MostBeforeGone { // Lesson 105
		const key = "model_idle_compact_lead_minutes"
		return v, fmt.Errorf("config: %s = %d%s: want 1 to %d, for the server may drop the conversation half an hour after it had it last; the feature idle_compaction, off, has none written", key, n, s.from(key), int(compact.MostBeforeGone.Minutes())-1)
	}
	if n := v.ModelIdleCompactMinTokens; n < 0 {
		const key = "model_idle_compact_min_tokens"
		return v, fmt.Errorf("config: %s = %d%s: want 0 or more", key, n, s.from(key))
	}
	if n := v.ModelContextReminderTokens; n < 0 { // Lesson 106
		const key = "model_context_reminder_tokens"
		return v, fmt.Errorf("config: %s = %d%s: want 0 or more; the feature token_budget, off, has the model told nothing", key, n, s.from(key))
	}
	return v, s.resolveAuthDirs(v.ModelProviders)
}

// checkMetadata checks responses_api_metadata (model.CheckExtra), and
// says which layer set the entry at fault. Lesson 30.
func (s *Stack) checkMetadata(extra map[string]string) error {
	err := model.CheckExtra(extra)
	var xe *model.ExtraError
	if !errors.As(err, &xe) {
		return err
	}
	if xe.Key == "" {
		return fmt.Errorf("config: responses_api_metadata: %s", xe.Problem)
	}
	key := KeyPath([]string{"responses_api_metadata", xe.Key})
	return fmt.Errorf("config: %s = %s%s: %s", key, Format(extra[xe.Key]), s.from(key), xe.Problem)
}

// blame turns a decoding error into one that says the key, its value and
// the layer that set it.
func (s *Stack) blame(err error) error {
	var de *toml.DecodeError
	if !errors.As(err, &de) || len(de.Key()) == 0 {
		return fmt.Errorf("config: %w", err)
	}
	key := KeyPath(de.Key())
	val, _ := lookup(s.Effective(), de.Key())
	return fmt.Errorf("config: %s = %s%s: %s", key, Format(val), s.from(key), strings.TrimPrefix(err.Error(), "toml: "))
}

// from says which layer set key, for an error message.
func (s *Stack) from(key string) string {
	if l := s.Origins()[key]; l != nil {
		return " (" + l.Name() + ")"
	}
	return ""
}
