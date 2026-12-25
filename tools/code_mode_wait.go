package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// Lesson 72: a script that takes long hands back what it has, and runs on.

// CodeModeWaitName is the name of the tool that asks after a script. Codex's
// (WAIT_TOOL_NAME).
const CodeModeWaitName = "wait"

// CodeModeWait is wait: it waits for a script that exec started and that
// was not over in time, and returns what it has shown since; or stops it.
// Give it beside CodeMode. Without it exec waits for the end of each script,
// however long that takes: a script nobody can ask after must not run on.
//
// Like exec it runs alone among the calls of a reply, and is itself no call
// that others wait for: those are the script's (MakesCalls).
func CodeModeWait() Tool { return FinishOnCancel(codeModeWait{}) }

type codeModeWait struct{}

func (codeModeWait) MakesCalls() bool { return true }

const codeModeWaitDescription = `Waits for a script of exec that runs on ("Script running with cell ID 3"), and gives you what it has shown since you last looked, or how it ended. It returns early if the user says something: the script runs on. Between turns a script makes no calls: if your answer needs what it does, wait for its end before you answer.`

var codeModeWaitSpec = codexapi.Tool{
	Type: "function", Name: CodeModeWaitName, Strict: false, Description: codeModeWaitDescription,
	Parameters: json.RawMessage(`{"type":"object","properties":{` +
		`"cell_id":{"type":"string","description":"The script's cell ID."},` +
		`"yield_time_ms":{"type":"number","description":"How long to wait at most, if it is not over. Defaults to 10000 ms; effective range is 5000-300000 ms."},` +
		`"max_tokens":{"type":"number","description":"How much of what it has shown to read. Defaults to 10000 tokens."},` +
		`"terminate":{"type":"boolean","description":"true stops the script. What it has done stays done."}` +
		`},"required":["cell_id"],"additionalProperties":false}`),
}

func (codeModeWait) Spec() codexapi.Tool { return codeModeWaitSpec }

// isWait says whether t is wait, and ours.
func isWait(t codexapi.Tool) bool {
	return t.Name == CodeModeWaitName && strings.Contains(t.Description, codeModeWaitDescription)
}

// howYields is what a script's writer has to know if there is wait, beside
// howScripts.
const howYields = `- A script that takes more than 10 seconds hands back what it has shown so far, with a cell ID, and runs on: see the tool wait. If you know that it takes longer, and there is nothing else to do meanwhile, say how long to wait in its first line: // @exec: {"yield_time_ms": 120000}. "max_output_tokens" there is how much of what it shows to read.
- yield_control() hands back what was shown so far right away; the script runs on.
- notify(value) tells you something right away while the script runs on, even if you are not waiting for it: the first one found, half of it done. If you leave a script running, let its last line be a notify: nothing else tells you that it is over.`

func (t codeModeWait) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.String(), err
}

// HandleParts implements PartsTool.
func (codeModeWait) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	var args struct {
		CellID      string  `json:"cell_id"`
		YieldTimeMS *uint64 `json:"yield_time_ms"`
		MaxTokens   *uint   `json:"max_tokens"`
		Terminate   bool    `json:"terminate"`
	}
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return codexapi.Result{}, err
	}
	id, err := strconv.Atoi(args.CellID)
	if err != nil {
		return codexapi.Result{}, fmt.Errorf("cell_id is a number, as in \"%s3\"; not %q", runningCell, args.CellID)
	}
	if call.Turn.Cells == nil {
		return codexapi.Result{}, fmt.Errorf("there is no script %d", id)
	}
	c, err := call.Turn.Cells.find(id)
	if err != nil {
		return codexapi.Result{}, err
	}
	if args.Terminate {
		c.Stop(errTerminated)
		<-c.Over()
	}
	return call.Turn.look(ctx, c, waitFor(args.YieldTimeMS, minPoll), args.MaxTokens)
}

// look waits for c, d at most, and returns what the model is to read: what
// is new, and either that the script runs on or how it ended. If something
// comes in for the model's next request, it returns then; a script gets a
// quarter of a second all the same, for many are over by then, and that
// spares a request. If ctx ends, the script is stopped, and says how far it
// got.
func (turn Turn) look(ctx context.Context, c *cell, d time.Duration, maxTokens *uint) (codexapi.Result, error) {
	start := time.Now()
	var came <-chan struct{}
	if turn.Came != nil {
		came = turn.Came()
	}
	c.Wait(ctx, d, came)
	if rest := minYield - time.Since(start); rest > 0 && closed(came) {
		c.Wait(ctx, rest, nil)
	}
	if ctx.Err() != nil {
		c.Stop(context.Cause(ctx))
		<-c.Over()
	}
	out, over := c.Take()
	policy := atMost(turn.Truncation, maxTokens)
	if !over {
		return runsOn(c.id, out, time.Since(start), policy, turn.Cells.kept(out)), nil
	}
	turn.Cells.tell(c)
	r := told(out, time.Since(start), policy, c.note, turn.Cells.kept(out))
	if out.Err != nil && !errors.Is(out.Err, errTerminated) {
		return codexapi.Result{}, &Failure{r}
	}
	return r, nil
}

// yields says whether the script of a call may run on when the call is
// over: whether there is a table to find it in, and the model can ask.
func (turn Turn) yields() bool {
	return turn.Cells != nil && turn.Outlive != nil && slices.ContainsFunc(turn.Scriptable, isWait)
}

// runsOn is what the model reads of a script that is not over: what it has
// shown since the model last looked, and, for that is often nothing, what it
// has done and does. The first line is Codex's; Codex says no more.
func runsOn(id int, out codemode.Outcome, took time.Duration, policy models.TruncationPolicy, kept string) codexapi.Result {
	r := newReport(fmt.Sprintf("%s%d", runningCell, id), took)
	r.show(out, policy)
	if len(out.Shown) == 0 {
		r.say("(Nothing new is shown.)")
	}
	if made := calls(out.Calls); made != "" {
		r.say("Calls it has made so far: " + made)
	}
	running := slices.DeleteFunc(slices.Clone(out.Calls), func(c codemode.Called) bool { return !c.Running })
	if now := calls(running); now != "" {
		r.say("Of those, not over yet: " + now)
	}
	r.say(kept)
	return r.result()
}

// runningCell starts the answer of a script that is not over; its ID is
// next.
const runningCell = "Script running with cell ID "

// StillRuns is the cell ID in output, what a call of exec or wait gave, if
// the script was not over then.
func StillRuns(output string) (id int, ok bool) {
	_, err := fmt.Sscanf(output, runningCell+"%d", &id)
	return id, err == nil
}

// LastCell is the highest cell ID that items, a history, tell of; 0 if none
// does (NewCells).
func LastCell(items []codexapi.Item) int {
	last := 0
	for _, it := range items {
		if it.IsToolOutput() {
			id, _ := StillRuns(it.Result().String())
			said, _, _ := it.Notice() // Lesson 73
			last = max(last, id, said)
		}
	}
	return last
}

// atMost is policy, or maxTokens, whichever is less.
func atMost(policy models.TruncationPolicy, maxTokens *uint) models.TruncationPolicy {
	if maxTokens == nil {
		return policy
	}
	return unifiedexec.Budget(max(maxTokensOf(maxTokens), 1), policy) // 0 would be: not said
}
