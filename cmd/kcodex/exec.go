package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/ids"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/quota"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/state"
	"github.com/programming-pupil/kernel-codex/turndiff"
	"github.com/programming-pupil/kernel-codex/usershell"
	// Named kc here: the tests of package main have a func kcodex.
	kc "github.com/programming-pupil/kernel-codex/kcodex"
)

// Lesson 8: kcodex exec, the first command made for people rather than for
// looking inside kcodex. It runs one turn, as debug turn does, but shows
// it the way a user wants it: the steps on stderr, as they happen, and the
// answer, alone, on stdout, so that `> answer.md` or `$(…)` gets the
// answer and nothing else. Codex's counterpart is codex exec
// (exec/src/lib.rs).
//
// Lesson 9: exec no longer calls the engine. It starts a session, submits
// the prompt, and reads events until its turn is complete; the engine runs
// in the session's goroutine. What it prints is the same.
//
// Lesson 11: Ctrl+C stops the turn, not the session: it is submitted as
// Interrupt, and the turn ends with TurnAborted.
//
// Lesson 18: exec reads its settings from the config layers (config.go):
// the model, the reasoning effort and where requests go. -c key=value sets
// any key for this run; -m and -e stand for model and
// model_reasoning_effort, and win over -c. The config of a project the user
// has not trusted is not used: exec asks nobody, it says so on stderr, and
// -trust records that the user trusts the project, as codex exec --trust.
//
// Lesson 19: -p NAME layers the profile NAME.config.toml on top of the
// user's config.toml. -enable NAME, -disable NAME turn a feature on or off
// for this run. The features in force and [responses] process_mode go to
// the facade: instant_interrupt, unbounded_connection_retries (and, from
// Lesson 37, cli_daybreak, api_key_cyber_access_programs), and when
// the items of a reply are taken up, were exec's own settings so far. A
// key kcodex does not read is let through with a warning, or stops exec
// with -strict-config, as codex exec --strict-config.
//
// Lesson 16: exec is one more program that embeds kcodex: it goes through
// package kcodex alone, as any other would. Its defaults are the ones exec
// set by hand (calls run as they come in, Lesson 13; retries, Lesson 15),
// and Ctrl+C ends Run's context, which interrupts the turn and waits for it
// to stop. Codex's exec, too, talks to the engine the way other clients do,
// through app-server, in its own process.
//
// Lesson 28: -oss runs the turn on a model server on this machine (oss.go).
//
// Lesson 33: with "-", and a terminal for stdin, the user types the prompt
// once exec has started: meanwhile, the session gets the model ready
// (kcodex.Config.Prewarm), so the answer starts sooner. A prompt in the
// arguments or piped in is there at once: a warmup would only hold the
// turn up, and exec sends none.
//
// Lesson 38: each run is written down as it goes, in the sessions folder of
// the kcodex home (kcodex.Config.SessionsDir), unless -ephemeral, as with
// codex exec --ephemeral. The header gives the session's id, which the
// file's name ends with; a warning says when the file cannot be written.
//
// Lesson 39: kcodex exec resume goes on with a session (exec_resume.go).
//
// Lesson 42: an index of the sessions, kept up as they are written, finds
// them (exec_resume.go's openIndex).
//
// Lesson 45: kcodex exec fork starts a new session from one written down
// before (exec_fork.go).
//
// Lesson 110: at a terminal the model has a shell without -yolo, for the user is
// asked about each command (exec_approve.go). Anywhere else, it has none.
//
// Lesson 111: a command that only looks runs without a question, there and anywhere.

const execUsage = `Usage: kcodex exec [-m model] [-e effort] [-p profile] [-c key=value]... [-enable NAME]... [-disable NAME]... [-permission-profile NAME] [-strict-config] [-trust] [-oss [-local-provider ollama|lmstudio]] [-cyber-access-program PROGRAM] [-color auto|always|never] [-ephemeral] [-diff FILE] [-dangerously-bypass-approvals-and-sandbox] [-ask-wait DURATION] [-i FILE]... [PROMPT | - | -from DRAFT]
       kcodex exec resume [those flags, but -ephemeral] [-last [-all] | [-all] NAME | SESSION_ID] [PROMPT | -]
       kcodex exec fork [those flags] [-copy] [-through TURN | -before TURN] (NAME | SESSION_ID) [PROMPT | -]
       kcodex exec compact [the flags of resume] [-no-summary] [-last [-all] | [-all] NAME | SESSION_ID] [WHAT TO KEEP | -]
       kcodex exec handoff [the flags of resume] [-o DRAFT] [-last [-all] | [-all] NAME | SESSION_ID] (WHAT IS NEXT | -)

Run one turn: kcodex sends the prompt, runs the tools the model calls
(read_file, list_dir, view_image, below the working directory), and goes
on until the model is done. Each step goes to stderr, colored if it is a terminal;
the answer goes to stdout.

At a terminal the model has exec_command and write_stdin too: it runs shell
commands in the working directory, with your rights. kcodex has no sandbox
yet, so it asks you about each one, before it runs, and you see all of it: y
runs it; a runs it, and that same command again, in that directory, until
kcodex ends, unless a script file it runs has changed; n does not, and what
you write behind the n the model reads; q does not either, and stops the turn.
If you do not answer within -ask-wait (2m; 0: as long as it takes), it does
not run, and the model goes on without. What the model types at a program
that runs is asked about in the same way.

It does not ask about a command line that, as far as kcodex can tell, only
looks: cat, rg, ls, sed -n and some more, with options it knows, on files below
the working directory, none of them one for keys (.env). Of any other it says
which command in it you are asked about, and why. kcodex debug asked COMMAND
tells beforehand. -disable read_only_commands has it ask about those too.

You can say for some commands, once and for all, whether they run without a question,
are asked about each time, or never run: in $KCODEX_HOME/rules/*.rules, in the
language of Codex's rules files, a line for each:
  prefix_rule(["make", "test"])
  prefix_rule(["git", "push"], "forbidden", justification = "I push myself")
A rule goes by the words that a command begins with. A project you trust may have
some in .kcodex/rules; of all that are about a command the strictest counts. What is
forbidden does not run with -yolo either. That is about how a command is written: it
keeps no program from doing what it does.

Where a command is one of those that do one thing (make test, git commit, go build and
some more), you can say so as you are asked: p runs it, and from now on, in this
project, whatever begins with the words you are shown. They are in a file of
kcodex's own, in $KCODEX_HOME/rules/saved: kcodex execpolicy list has them, with the
day, and kcodex execpolicy remove takes one back. You are still asked about a file it
names elsewhere, and about an option kcodex does not know (go test -exec): that may
make another thing of it. Of a command that deletes, that sends something somewhere, or
that runs what stands behind it (rm, curl, python3 -c), there is no p, nor where you
never said some of it yourself.

If the model had read a command somewhere, in a README, say, and you never
said it, you are told so, and where it was. That it is not told means
nothing: the model may put in its own words what it read. What it says the
command is for are its own words too.

It has apply_patch there as well, which changes files with a patch: any file
you may change, not only those below the working directory. You are asked
about each patch; a is for all that changes no other files than these. The
commands it runs find an apply_patch in their PATH, which is kcodex itself
under another name.

What the model may read and write with its tools is a table, a permission
profile: default_permissions names it in config.toml, or -permission-profile
here. kcodex has three: :workspace, which holds if you say nothing, lets it
read everything, and write in the working directory and the folders for what is
temporary; :read-only lets it write nowhere, unless you say yes to it;
:danger-full-access holds nothing back. One of your own begins with one of them:
  default_permissions = "mine"
  [permissions.mine]
  extends = ":workspace"
  [permissions.mine.filesystem.":workspace_roots"]
  "config" = "deny"
  "config/app.yaml" = "read"
What is denied stays so, whatever you say yes to. A project you trust may have
such a table too, and so may an admin: each only takes away. A session you go on
with goes by the profile it went by. kcodex debug access shows what holds here,
and whose line it is. A command you say yes to can still open what it likes:
kcodex looks at what a command names, and has no cage for it yet.

With stdin or stderr anywhere else (a pipe, a file, a CI job) nobody can say
yes. What only looks runs there as well. Nothing else does, and there is no
apply_patch: the model tells you what to run, and what to change.
approval_policy = "never" in config.toml, or as -c approval_policy=never, has
it so at a terminal too.

-dangerously-bypass-approvals-and-sandbox, or -yolo, gives the model those
tools anywhere, and asks nobody: use it only where anything may run (a
container, a throwaway checkout). No key in a config file does the same. It is as
if you had said yes to everything: what a project's table denies stays so, and
what it only keeps from being written is written.

A command still running when its call is done runs on, and the model polls
it; when kcodex exec ends, it stops them all. A command sees every variable
of kcodex's environment, keys included, unless [shell_environment_policy] in
config.toml says otherwise: kcodex debug env shows which it sees.

At a terminal the model can ask you in the middle of the turn, too, as a rule
before it deletes or overwrites what your prompt did not name: answer with
the number of an option, or in your own words. Anywhere else it cannot ask.
[tools.experimental_request_user_input] enabled = false in config.toml takes
this away.

A model whose catalog entry says so (gpt-6 and later) goes on meanwhile
with what does not depend on the answer: type it when you like. Once the
turn is over, kcodex waits for it, up to -ask-wait (2m; 0: as long as it
takes), and runs another turn for it. If you do not answer, kcodex ends;
kcodex exec resume SESSION_ID, with no prompt, asks again. With
another model the turn waits, as long, then goes on and tells the model
nobody answered.

-i FILE attaches a picture to the prompt, PNG, JPEG or GIF; give it once
for each. The model has them in its first request, and is told each one's
path. A file that is none of these is an error, and nothing is sent: name
a text file in the prompt instead, or pipe it in, and have a PDF turned
into text or pictures. So is a picture for a model that takes none
(kcodex debug models says which do: input).

view_image shows the model an image file, PNG, JPEG or GIF: with a shell,
any you may read, not only those below the working directory. A picture
takes 1.2 tokens for every 32 by 32 pixels, in this request and in each
one after it. [features] view_image = false takes the tool away.

gpt-6 and later can ask what time it is (clock.curr_time, in UTC). With a
shell they can wait too, for up to 12 hours (clock.sleep), for a CI run,
say: no process is held, and your answer to a question ends the wait, as
does Ctrl+C. [features] sleep_tool = false takes that away. With
current_time_reminder = true the model is told the time by itself, once a
minute at most: some 30 tokens each time, which stay in the session.

When the turn ends, kcodex says what it changed: the files, and
the diff, if it is short. It is what the turn did, not what git diff
says: your own changes from before the turn are not in it, new files are,
and no repository is needed. -diff FILE writes the whole of it to FILE,
empty if nothing changed; in the root of the repository, git apply -R
FILE takes the turn back and leaves your changes. What a command changed
is in it if the command names the file (sed -i … api.py) or a patch
changed it too, and it is text and in the repository; what go generate
writes, or sed with *.py, is not: kcodex says how many commands ran. A
command that does nothing but apply a patch (apply_patch <<'EOF', maybe
after cd DIR &&) counts as a patch: kcodex applies it, not the shell.

[tools.update_plan] enabled = true in config.toml gives the model
update_plan: it says the steps it is going to take, and how far it is;
kcodex shows the list each time. It costs tokens, and may cost a request
a time.

Commands run in your shell, $SHELL, with what its startup files (~/.zshrc,
~/.bashrc) set up: kcodex runs those once per session, in the background,
and writes what they set up to shell_snapshots in the kcodex home, which
only you can read, until the session ends. [features] shell_snapshot =
false has each command run in a login shell instead; allow_login_shell =
false, in one that reads neither.

Settings come from config files, lowest precedence first: kcodex's
defaults, /etc/kcodex/config.toml, config.toml in the kcodex home
($KCODEX_HOME, else ~/.kcodex), with -p work the profile work.config.toml
next to it, the .kcodex/config.toml files of the project you are in, from
its root (the folder with .git) down, then the
command line: -c key=value (the value is TOML; -c model_reasoning_effort=high),
and -m, -e, which win. kcodex debug config shows them all. Features are
turned on and off in the [features] table, or with -enable, -disable;
kcodex features list shows them. A key kcodex does not read is ignored,
with a warning; with -strict-config, it is an error.

Requests go to the provider model_provider names: openai, the default, at
openai_base_url ($OPENAI_BASE_URL is not read), with the key in
$OPENAI_API_KEY; ollama and lmstudio, on
this machine, with no key; or one of yours, [model_providers.<id>] in
config.toml: its base_url, the variable its key is in (env_key), the
headers and query parameters it wants, how often to try again. kcodex
debug providers lists them.

The run is written down as it goes, in sessions in the kcodex home: a
file of its own, in the folder of the day, named with the time and the
session id the header gives (sessions/2026/12/23/rollout-…-<id>.jsonl),
one JSON line for each message, call and output, and for the turn's start,
end and usage. Each is in the file before it shows here: killed halfway,
kcodex leaves a file with all it showed. A file that cannot be written
gets a warning, and the turn goes on. -ephemeral writes nothing.

An output that is too long for the model it gets the start and the end of; all
of it goes into a file, and the model is told where: tool_outputs in the
kcodex home, a folder for each session, readable by you alone. The run says so
below the output. 64 MiB of an output are saved at most, 256 MiB of a
session's; if nothing can be written, the turn goes on without. The files hold
what the commands printed, whatever it was, and go when the session is deleted
(kcodex sessions delete); those of an ephemeral run, as it ends. The feature
saved_outputs, off, saves none.

What a command writes, the model reads the way you would have seen it in the
end: a progress bar as it was last drawn, no colors, and where a line comes fifty
times and more in a row, or a few that do so together, once, with a line that says
how often. You get what the command wrote, and so do the saved outputs. The
feature washed_outputs, off, has the model read the bytes.

A program that fills the screen of its terminal, an editor, a menu or top, does not
write one line after the other. Of such a program the model reads what is on the
screen at the end of each call: 24 rows of 80 columns, what is highlighted, and where
the cursor is. The feature terminal_screens, off, has it read the bytes, of a terminal
that is said to be a dumb one, where most of these programs do not start.

What tools returned long ago, a file that was read, a test that was run, goes along
with every request after it. Once that has cost as much as it does to have the
server read anew what comes after it, or that is read anew in any case (half an hour
has gone by, another model), it is made short: for each, the model has the lines
that speak of something wrong, and the path of a file in tool_outputs that has all
of it. What the last three replies asked for stays, and so do your answers. The
session's file keeps all that was said. The feature shortened_outputs, off, leaves
the conversation as it is.

An index of the sessions, state_1.json in the kcodex home, is read from
their files as they are written: exec resume finds a session by it, and
-last reads only the files it needs to, not all of them. Each file it
answers with is checked first; where the index is wrong, the file wins.
Lost, it is built again from the files; damaged, it is moved into
db-backups in the kcodex home, with a warning, and built again.

kcodex exec resume SESSION_ID goes on with that session: the model reads
all that was said, the turn runs where the session last ran, and its
lines go on in the same file. -last picks the session that ran here
last, of the provider this run asks (-all: wherever it ran); if there is
none, a new session starts. A NAME is what a session was named
(kcodex sessions rename): of those named that, the one written to last that ran here
(-all: wherever it ran). The model, the effort, the provider are this
run's; the service tier and the reasoning summary, the session's last;
daybreak, off unless -c daybreak= sets it. A tool the session was killed
in the middle of is told "aborted": the model knows it may not have run.
A session another kcodex is running cannot be resumed until it is done.

kcodex exec fork SESSION_ID starts a new session from that one: the model
reads all that was said in it, and the new session goes on apart, under
an id of its own, which the header gives; the other one is left as it
was. -through TURN takes it up to the end of that turn, -before TURN up
to its start (a turn's number, as its file numbers it). A turn it is in
the middle of, another kcodex running it, is taken as far as it got, and
the new session says it was stopped there. NAME finds a session by its
name, wherever it ran. The new session runs here, with this run's
settings, daybreak off unless -c daybreak= sets it. Its file points at
the other's for the history, which then cannot be deleted while the new
one is there; -copy copies the history into it instead. With no prompt,
exec only forks: it writes the new session's id on stdout. -ephemeral
writes nothing, and needs a prompt.

kcodex exec compact SESSION_ID makes that session's conversation short: the
model reads all of it once more, and writes down what whoever goes on needs to
know. That summary then takes its place, with the latest messages of yours,
word for word, up to 20,000 tokens. Each request carries the whole conversation,
and costs by its length; what the summary leaves out, the model does not know any
more. So read it: it is what goes to stdout. Say after the session what is to be
kept above all ("the port numbers"). With no summary, whatever the reason, the
session stays as it was. Give the flags the session runs with (-m, -yolo), at a
terminal if it runs at one: with other tools the model reads all of it at the full price. compact_prompt in config.toml
asks for the summary in your words instead of kcodex's. Nothing is deleted: the file
keeps every line, and kcodex sessions rollback SESSION_ID, right after, brings
the long conversation back.

-no-summary has nothing written down: the model goes on from what you said and the
answers you got, word for word, and what it finds on the disk. That is as good if what
comes next has little to do with what was done, or if all of that is in files; it costs
no request. Commands that run go on, and the rollback brings it all back here, too. With
-enable token_budget the model may do the same by itself, in the middle of a turn, with a
tool, new_context: it takes a note along that it writes for itself. exec says so when it does.

A conversation that gets long is made short like that by itself: before a turn,
with what you say in it counted in, and between two requests of one, which then
goes on. The line is at 90% of the model's window, or at
model_auto_compact_token_limit, if that is less (kcodex debug models MODEL says
where). model_auto_compact_token_limit_scope = "body_after_prefix" counts only what
came since the last time; model_post_turn_compact_threshold_percent = 70 looks once
more when a turn is done, at 70% of what the window has for the input, so that the
next need not wait. If the conversation is still too long for the window, or too
long again after each reply, the turn stops, and says what takes the room. If no
summary comes of it, nothing is lost, and the turn stops as well. The feature
auto_compaction, off, leaves all this to you.

You need not wait for that summary, most of the time: it is begun at 80% of the window,
or at model_async_compact_threshold_percent, and written while the turn goes on. Once it
is there, it takes the place of what it is written of, and what came since stays as it
is, after it. One that is not used is paid for as well. The feature async_compaction,
off, has none written ahead.

kcodex exec handoff SESSION_ID "what is next" is for the next job, when little of what
was said in that session matters for it. The model reads all of it once more, picks what
you said there that still holds, and writes down what it tried in vain, what it found, and
where to look first. That makes a draft, on stdout or in the file of -o: under each heading
is one voice, what you want, what you said before, word for word, the model's notes, what
kcodex knows itself. Read it, and change it. Then kcodex exec -from DRAFT starts a new
session, in this directory, with the job of the draft as your first words; -from - reads the
draft from stdin. The session it is from stays as it was, and can go on, hand off again, or
be deleted: the new one has what it needs in its own file. kcodex sessions list -from
SESSION_ID says which sessions were opened from it.

compact_with = "server" in config.toml has the server make the conversation short
instead, asked with the request that would come next anyway. What it makes only it can
read, for the same model and those of its kind: there is nothing to print, and no way
to see what is missing. It costs about as much. The model still writes a summary if you
say what is to be kept above all, if the conversation does not fit the window, if one of
another kind goes on, and if nothing comes of it: exec says which. The default is
"model".

The request for the summary has the whole conversation in it. If that does not fit
the window, it goes without the middle of long tool outputs, then without pictures,
then without the oldest steps, and says so, to the model and to you; the session's
file keeps all of it. If the server finds a request too long all the same, kcodex
makes the conversation short and goes on, asks for a summary three times at most,
with less each time, and from then on takes the window for no larger than that. It
does not know the window of a model of your own server: model_context_window says it.

If you go on with another model (-m), and the conversation is over that one's line,
the model that answered last sums it up first, if it takes more: it has read all of it,
and most of the request is in the server's cache for it alone. That goes for exec compact,
too. If it is not there any more, is not allowed, or is too busy, the new one does, from
as much as fits; asked once each. -m of a model that takes as much changes nothing but
the price: the server reads all of it anew.

Asked to quit in the middle of a turn (SIGTERM), as a service manager or
a container's stop asks, kcodex suspends it: the turn stops where it is,
written down as it was, with no end, and kcodex exits with 75. kcodex
exec resume SESSION_ID, with no prompt, goes on with it, under the access
program it started with; with a prompt, a new turn starts instead, and
the suspended one stays unfinished. Ctrl+C stops the turn: it is over.

-oss runs on a model server on this machine: Ollama, or LM Studio. Which
one: -local-provider, else oss_provider in config.toml. Which model: -m,
else gpt-oss, as each names it (gpt-oss:20b, openai/gpt-oss-20b); the
model of config.toml is left aside. Before the turn, kcodex checks that
the server runs, that an Ollama is new enough (0.13.4) and that it has
the model; if not, Ollama pulls it, or LM Studio's lms downloads it. No
key is sent. If the requirements set model_provider, -oss is an error.

-cyber-access-program asks the server to run the turn under an access
program, one set of its safety rules: standard, daybreak_blue or
daybreak_red. Only openai's requests carry one, or a provider's whose
[model_providers.<id>.capabilities] say cyber_access_programs = true.
Without it, daybreak = true in config.toml asks for the Daybreak program
the model's catalog entry offers, and is an error if it offers none;
daybreak off asks for standard if the entry lists it. An entry that lists
no programs, as none of the built-in catalog does: nothing is asked for,
and the server treats the turn as it would anyway. A program the account
may not use is the server's error, and the turn ends. The feature
cli_daybreak off leaves daybreak aside; api_key_cyber_access_programs
off makes any program asked for an error.

The model does not search the web unless web_search says so, in
config.toml or as -c web_search=live: "cached" searches what the server
has kept of the web, "indexed" and "live" fetch pages as they are now,
"indexed" only those the server knows of. [tools.web_search] says on which
sites (allowed_domains), how much of what is found the model reads
(context_size), and where you are (location). The server does the search,
and OpenAI takes money for each one, besides the tokens; the header says
if the model may, and each search shows as it is done. What a page says
goes to the model, whoever wrote it. With "live", you are asked before
web.run opens an address that the model made up itself, for its site gets
to read that; not if allowed_domains says which sites there are. Most
models search with web.run: a request of kcodex's own, with your last two
messages in it, and what it finds stays in the session. The others have
the server's web_search, whose finds only that reply sees; so do all of a
provider of yours, unless it says supports_standalone_web_search = true.
Ollama and LM Studio get no search, nor does a provider whose capabilities
say web_search = false; with external_web_access = false, "live" and
"indexed" become "cached".

The model has no pictures made unless the feature image_generation is on
(-enable image_generation). Then it has image_gen.imagegen, which asks
another model for a picture, or for a change to one: by its path, or the
last ones of the session. Each is a request of its own, paid with the
provider's key; [tools.image_gen] says which model draws, how well
(quality, medium if not set), how big (size), and how many times a turn may
ask (max_per_turn, 10). The files go to generated_images in kcodex's home,
a directory for each session, and stay there when the session is deleted.
Not every provider makes pictures: OpenAI does, at its own address, and one
of yours that says supports_image_generation = true.

With the feature code_mode on (-enable code_mode), the model may write a
script for a job of many calls: it has exec, which runs JavaScript, and in
it the model's other tools are functions. It goes through a list, filters,
adds up, and only what the script shows goes into the session. A script can
do what the model's tools can, and nothing else: it has no files, no network
and no environment of its own. Each call it makes is printed below it. One
that computes for more than 5 seconds, without the time its calls take, is
stopped, and so is one that asks for more than 500 calls, or takes more than
256 MB. Each script has a process of its own (ps shows it with the argument
kcodex-script-host): one that breaks its engine ends that, not kcodex. One
that is not over after 10 seconds, or as long as it asks for, hands back what
it has shown, and runs on; with wait the model looks in again, or stops it.
Ctrl+C stops every script; so does the end of kcodex exec, which says so.
What one script stores, a later one can load, for as long as kcodex exec
runs: a session resumed has none of it. What a script has to say while the
model does not wait for it is printed as the model gets it ("script 1 says:").

Programs of yours can write a line of their own between the steps, with the
feature ui_plugins on: which branch this is, what it has cost so far. Each is
a table in config.toml, [ui_plugins.<name>], with command, an absolute path,
and args. kcodex starts it once, tells it the directory, the model, the
requests and tokens so far, none of what is said, and prints its answer if it
is a new one. The line is for you: the model does not see it. One that hangs,
dies or talks nonsense is ended, with all it started, and that is printed. It
runs with your rights, outside any sandbox: it can do what you can.

A project's files are used only if you trust it: -trust adds it to your
config.toml as trusted, for this run and the next ones. Even then, a
project cannot set where requests go (openai_base_url, model_provider,
model_providers), programs to run ([ui_plugins]) and a few other keys.
What its AGENTS.md says, the model is told unless you said that you do not
trust it (trust_level = "untrusted"): the header names the files.

An admin's /etc/kcodex/requirements.toml has the last word: the models
one may use (allowed_models), where requests go (openai_base_url,
model_provider, [model_providers.<id>], each one whole), how far the
model may search (allowed_web_search_modes), when you are to be asked
(allowed_approval_policies: with it, there is no -yolo), which permission
profiles there are to choose from (allowed_permission_profiles, and
default_permissions for who chose another), what nobody may read
([permissions.filesystem] deny_read), which features are on or off
([features]). A value of yours it replaces gets a
warning; kcodex debug config shows the requirements and where each comes
from. It may name a config server ([config_server] base_url): kcodex
fetches its fragments as it starts, defaults below your config.toml and
requirements on top of the file's, and does not start if it cannot. An
admin's /etc/kcodex/managed_config.toml, if there is one, is a layer above
all the others, the command line too.

The prompt is the argument. Without one, or with "-", it is read from
stdin; with one, anything piped into stdin is added below it, in a <stdin>
block: git diff | kcodex exec "review this change". With "-" at a
terminal, type the prompt and end it with Ctrl+D: meanwhile, kcodex gets
the model ready, so the answer starts sooner.

Exit status: 0 the turn ended, its answer (if any) on stdout; 1 it
failed or was interrupted (Ctrl+C); 2 the command line or prompt was
wrong; 75 the turn was suspended (SIGTERM), for exec resume to go on with.
`

// runExec runs "kcodex exec".
func runExec(args []string, stdout, stderr io.Writer) int {
	compact := len(args) > 0 && args[0] == "compact"        // Lesson 95: exec_compact.go
	handing := len(args) > 0 && args[0] == "handoff"        // Lesson 109: exec_handoff.go
	apart := compact || handing                             // the turn is no part of the conversation
	resume := len(args) > 0 && args[0] == "resume" || apart // Lesson 39: exec_resume.go
	fork := len(args) > 0 && args[0] == "fork"              // Lesson 45: exec_fork.go
	cmd := "exec resume"
	if apart {
		cmd = "exec " + args[0]
	}
	if resume || fork {
		args = args[1:]
	}
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, execUsage) }
	fs.String("m", "", "model (config key: model)")
	fs.String("e", "", "reasoning effort (config key: model_reasoning_effort)")
	var c configFlags
	c.add(fs)
	trust := fs.Bool("trust", false, "trust this project: record it in your config.toml")
	var local ossFlags
	local.add(fs)
	program := fs.String("cyber-access-program", "", "ask for an access program for this turn: "+strings.Join(codexapi.Programs, ", "))
	colorMode := fs.String("color", "auto", "color the steps: auto (on a terminal), always or never")
	diffFile := fs.String("diff", "", "write the diff of what the turn changed to this file")
	ephemeral := fs.Bool("ephemeral", false, "write no file of the session in the kcodex home")
	// Lesson 50: the shell, for a model in a sandbox of the user's own.
	yolo := fs.Bool("dangerously-bypass-approvals-and-sandbox", false,
		"give the model a shell, and ask nobody: commands run with your rights, no sandbox, no approval")
	fs.BoolVar(yolo, "yolo", false, "same as -dangerously-bypass-approvals-and-sandbox")
	wait := fs.Duration("ask-wait", askWait, "how long kcodex waits for your answer, to a question of the model's or whether a command may run; 0: as long as it takes")
	var files imageFlags // Lesson 60
	fs.Var(&files, "i", "attach a picture to the prompt: a PNG, JPEG or GIF file")
	fs.Var(&files, "image", "same as -i")
	var last, all bool
	if resume {
		fs.BoolVar(&last, "last", false, "go on with the session that ran here last")
		fs.BoolVar(&all, "all", false, "with -last: the session that ran last, wherever it ran")
	}
	var fp kc.ForkParams
	if fork {
		fs.BoolVar(&fp.Copy, "copy", false, "copy the history into the new session's file, instead of pointing at the other's")
		fs.StringVar(&fp.Through, "through", "", "take the session up to the end of this turn")
		fs.StringVar(&fp.Before, "before", "", "take the session up to the start of this turn")
	}
	var noSummary bool // Lesson 107
	if compact {
		fs.BoolVar(&noSummary, "no-summary", false, "ask for none: the model goes on from what was said, and nothing of the work")
	}
	var draftFile, from string // Lesson 109: where exec handoff writes the draft, and where exec has one
	if handing {
		fs.StringVar(&draftFile, "o", "", "write the draft to this file, not to stdout")
	} else if !resume && !fork {
		fs.StringVar(&from, "from", "", "start with what this draft of exec handoff says; -: from stdin")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	words, resumeID := fs.Args(), "" // the prompt's words; the id of the session to go on with
	var forkFrom string              // the session exec fork forks: its id or its name
	if fork {
		if len(words) == 0 {
			fmt.Fprintf(stderr, "kcodex: exec fork: give the session's id, or its name\n\n%s", execUsage)
			return 2
		}
		if fp.Through != "" && fp.Before != "" {
			fmt.Fprintln(stderr, "kcodex: exec fork: -through or -before, not both")
			return 2
		}
		forkFrom, words = words[0], words[1:]
	}
	if resume {
		switch {
		case *ephemeral:
			fmt.Fprintf(stderr, "kcodex: %s: -ephemeral: a session resumed goes on in its file\n", cmd)
			return 2
		case all && !last && (len(words) == 0 || ids.Valid(words[0])):
			fmt.Fprintf(stderr, "kcodex: %s: -all goes with -last, or a session's name\n", cmd)
			return 2
		case !last && len(words) == 0:
			fmt.Fprintf(stderr, "kcodex: %s: give the session's id, or -last\n\n%s", cmd, execUsage)
			return 2
		case !last:
			resumeID, words = words[0], words[1:]
		}
	}
	if apart && len(files) > 0 {
		fmt.Fprintf(stderr, "kcodex: %s: -i: a picture goes with a prompt, and this is none\n", cmd)
		return 2
	}
	if handing && draftFile != "" { // before anything is paid for
		if err := freeFor(draftFile); err != nil {
			fmt.Fprintln(stderr, "kcodex: exec handoff: -o:", err)
			return 2
		}
	}
	if handing && len(words) == 0 {
		fmt.Fprintf(stderr, "kcodex: exec handoff: say what is to be done next: what is needed for it is picked out\n\n%s", execUsage)
		return 2
	}
	var brief *kc.Brief // Lesson 109
	if from != "" {
		if len(words) > 0 {
			fmt.Fprintln(stderr, "kcodex: -from: what is to be done is in the draft: write it there")
			return 2
		}
		var err error
		if brief, err = readBrief(from, stdin); err != nil {
			fmt.Fprintln(stderr, "kcodex: -from:", err)
			return 2
		}
	}
	if noSummary && len(words) > 0 {
		fmt.Fprintln(stderr, "kcodex: exec compact: -no-summary: there is none for this to be in")
		return 2
	}
	if *program != "" && !slices.Contains(codexapi.Programs, *program) {
		fmt.Fprintf(stderr, "kcodex: -cyber-access-program %s: want one of %s\n", *program, strings.Join(codexapi.Programs, ", "))
		return 2
	}
	if *wait < 0 {
		fmt.Fprintf(stderr, "kcodex: -ask-wait %s: want a time, or 0 for as long as it takes\n", *wait)
		return 2
	}
	color, err := wantColor(*colorMode, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	c.overrides = append(c.overrides, flagOverrides(fs, map[string]string{"m": "model", "e": "model_reasoning_effort"})...)
	var ossID string // the server on this machine -oss runs on
	switch {
	case local.on:
		if ossID, err = ossProvider(local.provider, c); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		c.overrides = append(c.overrides, ossOverrides(ossID, c)...)
	case local.provider != "":
		fmt.Fprintln(stderr, "kcodex: -local-provider goes with -oss")
		return 2
	}
	stack, cfg, rules, err := execConfig(c, *trust, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if *yolo { // Lesson 110
		if err := yoloAllowed(rules, stack.Requirements.Source); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
	}
	said, err := commandRules(stack, stderr) // Lesson 115
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	may := handsFor(*yolo, cfg, said, stderr) // Lesson 110
	if ossID != "" && cfg.Daybreak && features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.CliDaybreak) {
		// Daybreak is OpenAI's: a model server on this machine has none.
		// Codex stops here, in its words (Lesson 37).
		fmt.Fprintln(stderr, "kcodex: Daybreak requires the OpenAI model provider")
		return 1
	}
	pictures, err := attach(files, images.Original) // before stdin, which may keep kcodex waiting
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 2
	}
	arg := strings.Join(words, " ")
	// typed: the user types the prompt now, at the terminal (Lesson 33).
	typed := arg == "-" && isTerminal(stdin) && !apart
	var prompt string
	var noPrompt error // exec resume with none: it may go on with a turn suspended (Lesson 40)
	switch {
	case typed:
	case brief != nil:
		prompt = brief.Job
	case apart && arg != "-": // what to keep, if anything: a pipe that is there anyway is not asked
		prompt = arg
	default:
		if prompt, err = readPrompt(arg, stdin, stderr); err != nil {
			none := errors.Is(err, errNoPrompt) || errors.Is(err, errEmptyStdin)
			if !resume && !fork || !none {
				fmt.Fprintf(stderr, "kcodex: %v\n\n%s", err, execUsage)
				return 2
			}
			noPrompt = err
		}
	}
	if len(files) > 0 && noPrompt != nil {
		fmt.Fprintln(stderr, "kcodex: -i: a picture goes with a prompt: say what to do with it")
		return 2
	}
	providerID, prov, err := selectProvider(cfg, rules.OpenAIBaseURL != "", stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if ossID != "" && providerID != ossID {
		// The admin's model_provider won over -oss's. Codex goes on: it
		// checks the server on this machine, and sends the turn to the
		// admin's provider. kcodex stops: who asks for a model on this
		// machine does not expect the prompt to leave it.
		fmt.Fprintf(stderr, "kcodex: -oss: the requirements set model_provider = %s: the turn would not run on %s on this machine\n",
			config.Format(providerID), ossID)
		return 1
	}
	// The session to go on with, read back, held: before anything is
	// sent anywhere (Lesson 39).
	var saved *rollout.Saved
	var goOn string // the turn suspended to go on with (Lesson 40)
	// The index of the sessions, unless -ephemeral (Lesson 42).
	var index *state.Index
	if !*ephemeral {
		if home, err := config.Home(os.Getenv("KCODEX_HOME")); err == nil {
			index = openIndex(filepath.Join(home, rollout.SubDir), stderr)
		}
	}
	if resume {
		home, err := config.Home(os.Getenv("KCODEX_HOME"))
		if err == nil {
			saved, err = openSession(cmd, home, index, resumeID, last, all, providerID)
		}
		if err == nil && apart {
			err = nothingOpen(cmd, filepath.Join(home, rollout.SubDir), saved)
		}
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		if saved != nil {
			defer saved.Release() // if no session took it over
			resumeConfig(&cfg, saved, c.overrides)
			// The note of a turn suspended, taken holding the lock: no
			// other kcodex goes on with it.
			if !apart {
				goOn = suspendedTurn(filepath.Join(home, rollout.SubDir), saved, noPrompt == nil, stderr)
			}
		}
	}
	var src *forkSource // the session exec fork forks (Lesson 45)
	if fork {
		if noPrompt != nil && *ephemeral {
			// Codex's words: a fork kept nowhere, with no turn, is nothing.
			fmt.Fprintln(stderr, "kcodex: exec fork: Ephemeral forks require a prompt")
			return 2
		}
		home, err := config.Home(os.Getenv("KCODEX_HOME"))
		if err == nil {
			src, err = findForkSource(filepath.Join(home, rollout.SubDir), index, forkFrom, providerID, *ephemeral)
		}
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		forkConfig(&cfg, c.overrides)
	}
	ran := saved // the session it goes on from, for what it went by (Lesson 119)
	if src != nil {
		if ran, err = src.ran(); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
	}
	// The questions of the model's not answered yet: with no prompt, exec
	// resume asks them again (Lesson 62).
	var open []kc.PostedQuestion
	if saved != nil && noPrompt != nil {
		if open = kc.OpenQuestions(saved); len(open) > 0 && goOn == "" && !canAsk(cfg.Tools, may.shell, stderr) {
			fmt.Fprintf(stderr, "kcodex: exec resume: the session has %s not answered: at a terminal, kcodex asks again; or give a prompt\n", plural(len(open), "question"))
			return 2
		}
	}
	if noPrompt != nil && goOn == "" && !fork && len(open) == 0 {
		fmt.Fprintf(stderr, "kcodex: %v\n\n%s", noPrompt, execUsage)
		return 2
	}
	if goOn != "" && *program != "" {
		fmt.Fprintf(stderr, "kcodex: warning: -cyber-access-program: turn %s goes on with the program it started with\n", goOn)
	}
	m, err := dial(prov, os.LookupEnv)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if c, ok := m.(io.Closer); ok {
		defer c.Close() // the WebSocket, with a close frame (Lesson 32)
	}
	limits, err := openLimits(prov) // Lesson 90
	if err != nil {
		limits = quota.NewKeeper()
	}
	listen(m, limits)
	cwd := "." // the tools work below the working directory
	if saved != nil {
		cwd = cmp.Or(saved.Cwd(), cwd) // where the session last ran (Lesson 39)
		if pictures, err = seenFrom(pictures); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer root.Close()

	// Ctrl+C stops the turn instead of killing kcodex on the spot, so it
	// can say so and exit with 1. A second Ctrl+C, once the first has
	// been seen, kills it as usual.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop)

	if ossID != "" {
		stopLoad, err := ossReady(ctx, ossID, prov, cfg.Model, stderr)
		if err != nil {
			if ctx.Err() != nil {
				err = errors.New("interrupted")
			}
			fmt.Fprintln(stderr, "kcodex: -oss:", err)
			return 1
		}
		defer stopLoad()
	}

	ac := agentConfig(cfg)
	if saved != nil {
		ac.Cwd = cwd // the session's commands run there
	}
	if ac.InstallationID, err = installationID(); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if err := setCatalog(ctx, &ac, cfg, prov, models.OnlineIfUncached, stderr); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	ac.Model, ac.Tools = m, execTools(root, may, cfg.Tools, cfg.Features)
	if err := sayAsExec(&ac, stack, cfg); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if no := giveImageGen(&ac, cfg, providerID, prov, root, may); no != "" { // Lesson 69
		fmt.Fprintln(stderr, "kcodex: warning:", no)
	}
	giveCodeMode(&ac, cfg) // Lesson 70
	if ac.Drawer != nil {
		// Also of an ephemeral session: the pictures are paid for.
		home, err := config.Home(os.Getenv("KCODEX_HOME"))
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		ac.ImageGen.Dir = filepath.Join(home, picturesDir)
	}
	var asker *execAsker // Lesson 61
	if ask := canAsk(cfg.Tools, may.shell, stderr); ask || may.asks {
		asker = &execAsker{term: newTerminal(stdin)}
		if ask {
			ac.Ask, ac.AskTimeout = asker.ask, *wait
			ac.AskAsync = true // Lesson 62: for a model that may go on meanwhile
		}
		if may.asks { // Lesson 110
			ac.Approve, ac.ApprovalTimeout = asker.approve, *wait
		}
	}
	ac.BypassApprovals, ac.AllowedApprovals = *yolo, rules.AllowedApprovalPolicies
	ac.Rules = said.Policy                                                // Lesson 115
	remembers(&ac, said)                                                  // Lesson 116
	if err := holdBack(&ac, stack, cfg, ran, *yolo, stderr); err != nil { // Lessons 118 and 119
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	ac.AllowedModels = rules.AllowedModels // what a change of settings may pick (Lesson 23)
	// How often to try again is the provider's (Lesson 26). Its 0 is no
	// retries; the facade's 0 is its default, so 0 goes as NoRetries.
	ac.MaxRetries = prov.StreamRetries()
	ac.NoRetries = ac.MaxRetries == 0
	// While the user types, the session gets the model ready; the turn
	// waits for it as long as for a handshake (Lesson 33).
	ac.Prewarm, ac.PrewarmWait = typed, prov.ConnectTimeout()
	ac.Provider = providerID // Lesson 89
	ac.NoCompaction = !prov.Compacts(providerID)
	ac.NotRead = prov.NotRead(providerID) // Lesson 108
	ac.Limits = limits                    // Lesson 90
	prices, err := pricesOf(cfg)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	// The access program asked for by name; the provider says whether
	// the requests may carry one (Lesson 37).
	ac.AccessProgram = *program
	ac.NoAccessPrograms = !prov.SupportsCyberAccessPrograms(providerID)
	var less string // Lesson 63
	if ac.WebSearch, less = webSearch(cfg, rules, providerID, prov); less != "" {
		fmt.Fprintln(stderr, "kcodex: warning:", less)
	}
	if ac.CompactBy, less = compactBy(kc.CompactBy(cfg.CompactWith), providerID, prov); less != "" { // Lesson 102
		fmt.Fprintln(stderr, "kcodex: warning:", less)
	}
	ac.Searcher = searcher(m, prov) // Lesson 64

	if may.shell || may.looks || may.ruled { // the model runs commands: run the startup files once (Lesson 54)
		home, err := config.Home(os.Getenv("KCODEX_HOME"))
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		ac.SnapshotDir = filepath.Join(home, usershell.SubDir)
		if may.shell {
			// apply_patch, for the commands (Lesson 55). They do without if
			// it is not to be had.
			exe, err := os.Executable()
			if err == nil {
				ac.CommandEnv.PathFirst, err = linkCommands(home, exe)
			}
			if err != nil {
				fmt.Fprintln(stderr, "kcodex: warning: the commands have no apply_patch:", err)
			}
		}
	}
	// The outputs too long for the model (Lesson 92).
	outputs, tidy, err := outputsDir(*ephemeral)
	if err != nil { // the model then has the start and the end, as before
		fmt.Fprintln(stderr, "kcodex: warning: long outputs are not saved:", err)
	}
	defer tidy()
	ac.OutputsDir = outputs
	if !*ephemeral { // the session writes itself down (Lesson 38)
		home, err := config.Home(os.Getenv("KCODEX_HOME"))
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		ac.SessionsDir = filepath.Join(home, rollout.SubDir)
		ac.Index = index
		ac.SessionMeta = kc.SessionMeta{Originator: originator, CLIVersion: version, Source: "exec",
			ModelProvider: providerID}
		if features.All.Resolve(knownFeatures(cfg.Features)).Enabled(features.LocalThreadStoreCompression) {
			// The cold sessions compressed meanwhile (Lesson 43).
			defer startCompression(ac.SessionsDir, stderr)()
		}
	} else if src != nil {
		// An ephemeral fork: its history in a store in memory, forked
		// there, and nothing written (Lesson 45).
		if ac.Store, err = src.memory(); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		fp.SameCache = true // one question on the side: the history is in the server's cache (Lesson 77)
	}
	agent, err := kc.New(ac)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	info := agent.Model()
	if info.Origin == models.Synthetic {
		fmt.Fprintln(stderr, "kcodex: warning:", models.FallbackWarning(info.Slug))
	}
	if len(pictures) > 0 && !info.TakesImages() {
		// Codex's TUI does not let such a message go either; its exec
		// does, and the model is told there was a picture.
		fmt.Fprintf(stderr, "kcodex: -i: model %s does not support image inputs: leave the pictures out, or switch models (-m)\n", info.Slug)
		return 2
	}
	// What the requests send, by the model's entry (Lesson 24): the
	// header says that, not what the config left to the model.
	asked := models.Requested{Effort: cfg.ReasoningEffort, Summary: cfg.ReasoningSummary,
		Verbosity: cfg.Verbosity, ServiceTier: cfg.ServiceTier}
	for _, w := range info.Warnings(asked) {
		fmt.Fprintln(stderr, "kcodex: warning:", w)
	}
	// What the model's API does not carry: the requests leave it out,
	// and the user hears so once (Lesson 31).
	for _, w := range model.CapabilitiesOf(m).Warnings(asked) {
		fmt.Fprintln(stderr, "kcodex: warning:", w)
	}
	// The session lasts until exec is done: Ctrl+C stops only the turn.
	var sess *kc.Session
	if saved != nil {
		if saved.Skipped > 0 {
			// Codex only logs them (load_rollout_items).
			fmt.Fprintf(stderr, "kcodex: warning: skipped %d line(s) of the session's file that could not be read\n", saved.Skipped)
		}
		if sess, err = agent.Resume(context.Background(), saved); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
	} else if src != nil {
		if sess, err = agent.Fork(context.Background(), src.id, fp); err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 1
		}
		if noPrompt != nil { // only the fork: Codex's ForkOnly
			if err := sess.Close(); err != nil {
				fmt.Fprintln(stderr, "kcodex:", err)
				return 1
			}
			fmt.Fprintf(stderr, "kcodex: forked session %s into %s: kcodex exec resume %s goes on with it\n", src.id, sess.ID(), sess.ID())
			fmt.Fprintln(stdout, sess.ID())
			return 0
		}
	} else if sess, err = agent.StartWith(context.Background(), kc.StartOptions{From: brief}); err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	defer func() { _ = sess.Close() }()
	if ac.Models != nil {
		// The session fit its settings to the server's entry as it
		// started (Lesson 34): an effort the model does not list came
		// down to one it does. The header says what goes out.
		st := sess.Settings()
		asked.Effort, asked.ServiceTier = st.Effort, st.ServiceTier
	}
	params := info.Params(asked)
	// A plugin says what it has to say whenever it is ready, also while kcodex
	// itself is printing: from here on, one line at a time (Lesson 75).
	screen := &serial{w: stderr}
	p := &execPrinter{w: screen, color: color, model: info, params: params, provider: providerID,
		hideReasoning: cfg.HideAgentReasoning, session: sess.ID(), used: sess.SpentHere, search: ac.WebSearch, imageGen: ac.ImageGen}
	p.approvals, p.yolo = may.words(), *yolo                      // Lesson 110
	p.permissions = permissionsHeader(ac.Permissions, cwd, *yolo) // Lesson 119
	p.rules = projectRules(ac.AgentsMD, cwd)                      // Lesson 114
	p.commandRules = rulesHeader(said, cwd)                       // Lesson 115
	if saved != nil {
		p.workdir = cwd
	}
	plugins := uiPlugins(cfg, screen) // Lesson 75
	p.pluginNames = pluginNames(plugins)
	on := p.print
	if asker != nil {
		asker.p, asker.posted.steer, on = p, sess.Steer, asker.watch
	}
	if typed {
		if prompt, err = readTyped(ctx, stdin); err != nil {
			if ctx.Err() != nil {
				fmt.Fprintln(screen, "kcodex: interrupted")
				return 1
			}
			fmt.Fprintf(screen, "kcodex: %v\n\n%s", err, execUsage)
			return 2
		}
	}
	p.goOn, p.attached, p.open, p.compact, p.anew, p.ephemeral = goOn, attached(pictures), len(open), compact, noSummary, *ephemeral
	p.handing, p.from = handing, sess.OpenedFrom() // Lesson 109
	given, _ := agent.ToolsFor(cfg.Model)          // what is wrong with the entry's words, the turn says
	p.header(cfg.Model, cmp.Or(params.Effort, "none"), given, prompt)
	p.startPlugins(plugins, cwd, cfg.Model, params.Effort)
	defer p.closePlugins()
	// SIGTERM suspends the turn, for exec resume to go on with (Lesson 40).
	suspended := suspendOnTerm(sess, stop)
	var res kc.Result
	var diffErr error
	var draft string // Lesson 109
	turns := 0
	run := func(turn func() (kc.Result, error)) {
		p.diff = turndiff.Diff{}
		p.turnOver(false)
		res, err = turn()
		if asker != nil {
			asker.settle()
		}
		// Failed or stopped, the turn may have changed files all the same.
		p.changes(*diffFile) // Lesson 57
		if err := writeDiff(*diffFile, p.diff, turns > 0); err != nil {
			fmt.Fprintln(screen, "kcodex:", err)
			diffErr = err
		}
		if !errors.Is(err, kc.ErrSuspended) { // then somebody waits for kcodex to be gone
			p.turnOver(true)
		}
		turns++
	}
	switch {
	case noSummary: // Lesson 107
		run(func() (kc.Result, error) {
			_, err := sess.NewWindow(ctx, on)
			return kc.Result{}, err
		})
	case compact:
		run(func() (kc.Result, error) {
			c, err := sess.Compact(ctx, prompt, on)
			return kc.Result{LastMessage: c.Summary}, err
		})
	case handing: // Lesson 109
		run(func() (kc.Result, error) {
			var window int64
			b, err := sess.Handoff(ctx, prompt, func(ev kc.Event) {
				if h, ok := ev.(kc.HandingOff); ok {
					window = h.Size.Window
				}
				on(ev)
			})
			if err == nil {
				draft = b.Markdown()
				p.handedOff(b, draftFile, window)
			}
			return kc.Result{}, err
		})
	case goOn != "":
		if asker != nil {
			asker.post(open)
		}
		run(func() (kc.Result, error) { return sess.Recover(ctx, goOn, on) })
	case len(open) > 0:
		asker.settle() // no turn is running
		asker.post(open)
	default:
		run(func() (kc.Result, error) {
			return sess.RunInput(ctx, append(pictures, kc.InputText(prompt)), kc.SettingsUpdate{}, on)
		})
	}
	// The answers that come once the turn is over: a turn for them, and as
	// long as the model asks more, another (Lesson 62).
	for asker != nil && err == nil {
		said := asker.rest(ctx, *wait)
		if said == "" {
			break
		}
		run(func() (kc.Result, error) { return sess.Run(ctx, said, on) })
	}
	if asker != nil {
		p.leftOpen(asker.close(), !*ephemeral)
	}
	if err == nil {
		p.leftRunning(sess.RunningScripts()) // Lesson 72
	}
	turn, serr := suspended()
	if serr != nil {
		fmt.Fprintln(screen, "kcodex: warning: SIGTERM: the turn could not be suspended:", serr)
	}
	if errors.Is(err, kc.ErrSuspended) {
		p.spent(sess.SpentHere(), sess.Spent(), prices)
		if err := saveSuspended(ac.SessionsDir, sess.ID(), turn); err != nil {
			fmt.Fprintln(screen, "kcodex:", err)
			return 1
		}
		p.suspended(turn)
		return exitSuspended
	}
	if err != nil {
		if errors.Is(err, kc.ErrInterrupted) || errors.Is(err, context.Canceled) {
			p.interrupted()
		} else {
			if !apart && res.Requests > 0 { // the first says itself what it did not do; the second did not come to one
				err = fmt.Errorf("request %d: %w", res.Requests, err)
			}
			p.failed(err, limits.Explain(err, placeOf(providerID, prov), time.Now()))
		}
	}
	p.spent(sess.SpentHere(), sess.Spent(), prices)
	if err != nil {
		return 1
	}
	// The answer is on stderr already, the last of the steps. stdout gets
	// it again, alone, for whoever reads stdout: a file, a pipe, a script.
	// When both go to the same terminal, it would only show twice.
	sameTerminal := isTerminal(stdout) && isTerminal(stderr)
	if res.LastMessage != "" && !sameTerminal {
		fmt.Fprintln(stdout, res.LastMessage)
	}
	if draft != "" { // Lesson 109
		if draftFile == "" {
			fmt.Fprint(stdout, draft)
		} else if err := writeDraft(draftFile, draft); err != nil {
			fmt.Fprintln(stderr, "kcodex: exec handoff: -o: here it is instead:", err)
			fmt.Fprint(stdout, draft) // it is paid for
			return 1
		}
	}
	if diffErr != nil {
		return 1
	}
	return 0
}

// readTyped reads the prompt the user types at the terminal, in, as
// readPrompt reads it for "-". Ctrl+C, which ends ctx, stops the wait: the
// read itself cannot be stopped, and is left to end with exec.
func readTyped(ctx context.Context, in io.Reader) (string, error) {
	type read struct {
		prompt string
		err    error
	}
	got := make(chan read, 1)
	go func() {
		prompt, err := readStdin(in)
		got <- read{prompt, err}
	}()
	select {
	case r := <-got:
		return r.prompt, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// agentConfig is what of the config goes to the facade: the model, what
// changes its catalog entry, the effort, the features, when a reply's
// items are taken up, which variables the commands see. The catalog
// model_catalog_json names is a file to read: modelCatalog.
func agentConfig(cfg config.Values) kc.Config {
	return kc.Config{
		ModelName:      cfg.Model,
		ModelOverrides: modelOverrides(cfg),
		Effort:         cfg.ReasoningEffort,
		Summary:        cfg.ReasoningSummary,
		Verbosity:      cfg.Verbosity,
		ServiceTier:    cfg.ServiceTier,
		Approval:       cfg.ApprovalPolicy, // Lesson 110
		Features:       knownFeatures(cfg.Features),
		ProcessMode:    cfg.Responses.ProcessMode,
		Metadata:       cfg.ResponsesAPIMetadata,
		Daybreak:       cfg.Daybreak,
		CommandEnv:     kc.CommandEnv{Policy: cfg.ShellEnvironmentPolicy.Policy()}, // Lesson 53
		Shell:          kc.UserShell(os.Getenv("SHELL")),                           // Lesson 54
		NoLoginShell:   cfg.AllowLoginShell != nil && !*cfg.AllowLoginShell,
	}
}

// isTerminal reports whether w is a terminal, the way a shell window is:
// a character device. A file, a pipe or a test's buffer is not; nor is
// /dev/null, a character device too: `2>/dev/null` hides the steps, and the
// answer must still go to stdout. Tests swap it to play a terminal.
var isTerminal = func(w any) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}
