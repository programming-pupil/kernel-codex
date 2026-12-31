package session

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/compact"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/manual"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/userinput"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Lesson 100: where the model finds again what its short conversation has no more, and a
// file has. Only the conversation knows what the model was told of; so it is read here,
// item by item, as the model read it, and what was told after the last summary with it.

// had is that: of old, the conversation a summary takes the place of, what is not in short,
// which is that place. A file that is gone is not in it: nobody is sent to look for what is
// not there.
func (tc *turnContext) had(old, short []codexapi.Item) worldstate.Had {
	all, still := tc.hadIn(old), tc.hadIn(short)
	h := worldstate.Had{MoreOutputs: all.MoreOutputs, MorePictures: all.MorePictures}
	there := tools.Turn{Cwd: tc.cfg.Cwd, Pictures: tc.cfg.ImageGen.SessionDir(tc.sessionID)}
	for _, o := range all.Outputs {
		if tc.saving.how == "" { // it has nothing to read one with
			break
		}
		if f, err := tc.saving.folder.File(o.Path); err == nil {
			_ = f.Close()
			h.Outputs = append(h.Outputs, o)
		}
	}
	for _, p := range all.Pictures {
		in := slices.ContainsFunc(still.Pictures, func(s worldstate.HadPicture) bool { return s.Path == p.Path })
		if !in && tc.cfg.looks() && tools.IsPicture(there, p.Path) {
			h.Pictures = append(h.Pictures, p)
		}
	}
	if n := len(h.Outputs) - worldstate.MostHad; n > 0 {
		// Lesson 101: of what is there for being old, the model has read all, once. It goes
		// before what it has only seen a part of.
		aged := n
		h.Outputs = slices.DeleteFunc(h.Outputs, func(o worldstate.HadOutput) bool {
			if o.Aged && aged > 0 {
				aged--
				return true
			}
			return false
		})
		h.Outputs, h.MoreOutputs = h.Outputs[aged:], h.MoreOutputs+n
	}
	if n := len(h.Pictures) - worldstate.MostHad; n > 0 {
		h.Pictures, h.MorePictures = h.Pictures[n:], h.MorePictures+n
	}
	return h
}

// hadIn is all of that in items, whether the files are there or not.
func (tc *turnContext) hadIn(items []codexapi.Item) (h worldstate.Had) {
	calls := map[string]codexapi.Item{}
	from := makers{lines: map[int]string{}, scripts: map[int]string{}}
	for _, i := range tc.terminals.Handed() {
		from.lines[i.ID] = i.Command
	}
	kept, _ := tc.cells.Kept()
	for _, c := range kept {
		from.scripts[c.ID] = c.Source
	}
	// What was told after the last summary is of what came before that; and it stands behind
	// what stayed then: the picture nobody had looked at yet.
	for _, it := range items {
		if key, _ := fragment.HostKey(it); key == fragment.HadEarlier {
			h = worldstate.ReadHad(fragment.HostText(it))
		}
	}
	for _, it := range items {
		key, _ := fragment.HostKey(it)
		if it.IsToolCall() {
			calls[it.CallID] = it
		}
		k, _ := fragment.KindOf(it)
		if !it.IsToolOutput() && k != fragment.UserShell && key != fragment.ScriptSays {
			for _, p := range it.Content { // the label says so, also of a picture that is gone since
				addPicture(&h, worldstate.HadPicture{By: "the user sent", Path: userinput.LabelPath(p)})
			}
			continue
		}
		call, r := calls[it.CallID], it.Result()
		text := r.String()
		if !it.IsToolOutput() {
			text = fragment.HostText(it)
		}
		from.learn(call, text)
		said := spill.Notes(text)
		for i, s := range said {
			aged := i == len(said)-1 && shorten.Aged(text) // Lesson 101
			addOutput(&h, worldstate.HadOutput{Of: from.of(call, text), Path: s.Path, Lines: s.Lines, Start: s.Start, Grows: s.Grows, Aged: aged})
		}
		p := fromTool("", call, it.OutputParts)
		if path := shorten.PictureIn(text); path != "" { // Lesson 101
			p.Path = path
		} else if !r.HasImage() {
			continue
		}
		switch {
		case p.Path != "" && tools.IsImageGen(call.Namespace, call.Name):
			addPicture(&h, worldstate.HadPicture{By: p.By, Path: p.Path})
		case p.Path != "":
			addPicture(&h, worldstate.HadPicture{Path: p.Path})
		default:
			for _, path := range looksAt(from.script(call, text)) {
				addPicture(&h, worldstate.HadPicture{Path: path})
			}
		}
	}
	return h
}

// addOutput adds o to h, as the last. What was read of it before is the same output, at an
// earlier time.
func addOutput(h *worldstate.Had, o worldstate.HadOutput) {
	if i := slices.IndexFunc(h.Outputs, func(was worldstate.HadOutput) bool { return was.Path == o.Path }); i >= 0 {
		if o.Of == "a command" || o.Of == "a script" { // it knew better then
			o.Of = h.Outputs[i].Of
		}
		h.Outputs = slices.Delete(h.Outputs, i, i+1)
	}
	h.Outputs = append(h.Outputs, o)
}

// addPicture adds p to h, as the last, if there is a file of it.
func addPicture(h *worldstate.Had, p worldstate.HadPicture) {
	if p.Path == "" {
		return
	}
	h.Pictures = append(slices.DeleteFunc(h.Pictures, func(was worldstate.HadPicture) bool { return was.Path == p.Path }), p)
}

// makers are what printed what: the commands the model could go on with, by session, and
// the scripts, by cell.
type makers struct{ lines, scripts map[int]string }

// ranOn finds the session of a command in what exec_command said of it
// (unifiedexec.RunsOn).
var ranOn = regexp.MustCompile(`Process running with session ID (\d+)`)

// learn notes what call started, if text, its output, says that it was not over.
func (m makers) learn(call codexapi.Item, text string) {
	switch call.QualifiedName() {
	case "exec_command":
		if on := ranOn.FindStringSubmatch(text); on != nil {
			id, _ := strconv.Atoi(on[1])
			m.lines[id] = argument(call, "cmd")
		}
	case manual.Exec:
		if id, ok := tools.StillRuns(text); ok {
			m.scripts[id] = scriptOf(call)
		}
	}
}

// of says what printed text: what call ran, or, without a call, what the user did, or a
// script whose call is gone.
func (m makers) of(call codexapi.Item, text string) string {
	if source := m.script(call, text); source != "" {
		return "the script " + worldstate.Quoted(source)
	}
	switch call.QualifiedName() {
	case "exec_command":
		return worldstate.Quoted(argument(call, "cmd"))
	case "write_stdin":
		var args struct {
			Session int `json:"session_id"`
		}
		_ = json.Unmarshal([]byte(call.Arguments), &args)
		if line := m.lines[args.Session]; line != "" {
			return worldstate.Quoted(line)
		}
		return "a command"
	case "":
		if _, line, ok := strings.Cut(text, "<command>\n"); ok {
			line, _, _ = strings.Cut(line, "\n</command>")
			return "the user's " + worldstate.Quoted(line)
		}
		return "a script"
	case manual.Exec, tools.CodeModeWaitName:
		return "a script"
	}
	return call.QualifiedName() + " " + worldstate.Quoted(call.CallInput())
}

// script is the script that printed text, "" if none did, or nobody knows which.
func (m makers) script(call codexapi.Item, text string) string {
	cell := 0
	switch call.QualifiedName() {
	case manual.Exec:
		return scriptOf(call)
	case tools.CodeModeWaitName:
		cell, _ = strconv.Atoi(argument(call, "cell_id"))
	case "":
		cell, _, _ = codexapi.ContextOutput("", text).Notice()
	}
	return m.scripts[cell]
}

// scriptOf is the script that call, one of exec, runs.
func scriptOf(call codexapi.Item) string {
	if call.Input != "" {
		return call.Input
	}
	return argument(call, "code")
}

// argument is the text called name among what call was given, "" if there is none.
func argument(call codexapi.Item, name string) string {
	var args map[string]any
	_ = json.Unmarshal([]byte(call.Arguments), &args)
	s, _ := args[name].(string)
	return s
}

// hadTools are the tools that scripts in old called, and that m would have to look for
// again: how it calls them, as they are now, the last called at the end. One that is gone is
// not among them, and one that is in m's request anyway is not, nor one of found: those that
// short has as tool_search gave them (compact.Replace), if m has that.
//
// gpt-6-luna, with nothing but exec and that before it, looked up the refund it was asked
// for with the first script. Without, it was looking for a tool still after two, once in
// Chinese among descriptions in English.
func (tc *turnContext) hadTools(m models.Info, old, short []codexapi.Item) (found []string, had []worldstate.HadTool) {
	cfg, b := tc.requestsNow(m)
	if slices.ContainsFunc(cfg.Tools, func(t codexapi.Tool) bool { return t.Type == codexapi.ToolSearchTool }) {
		for _, it := range short {
			for _, t := range it.LoadedTools() {
				found = append(found, t.QualifiedNames()...)
			}
		}
	}
	if len(b.later) == 0 || !tools.WritesScripts(b.scripts) {
		return found, nil
	}
	has := map[string]bool{}
	for _, name := range found {
		has[name] = true
	}
	var called []string // the first first
	last := fragment.Last(old, fragment.ConversationSummary)
	for i, it := range old {
		if key, _ := fragment.HostKey(it); key == fragment.HadEarlier {
			for _, t := range worldstate.ReadHad(fragment.HostText(it)).Tools {
				called = append(called, t.Name)
			}
		}
		if i < last { // called before that, by the model itself (compact.Replace)
			for _, t := range it.LoadedTools() {
				called = append(called, t.QualifiedNames()...)
			}
		}
		if it.IsToolCall() {
			if called = append(called, it.QualifiedName()); it.QualifiedName() == manual.Exec {
				called = append(called, tools.Called(scriptOf(it))...)
			}
		}
	}
	docs, room := tools.Docs(b.scripts, b.later), tc.keeps(m)/2
	for _, name := range slices.Backward(called) {
		i := slices.IndexFunc(docs, func(d tools.Doc) bool { return d.Name == name || d.Itself == name })
		if i < 0 || has[docs[i].Itself] {
			continue
		}
		has[docs[i].Itself] = true
		if n := tokencount.Text(docs[i].Text); len(had) < compact.MostTools && n <= room {
			had, room = append(had, worldstate.HadTool{Name: docs[i].Name, Doc: docs[i].Text}), room-n
		}
	}
	slices.Reverse(had)
	return found, had
}

// looking finds the calls of view_image in a script that have the path written out.
var looking = regexp.MustCompile(`\btools\.view_image\(\s*\{\s*["']?path["']?\s*:\s*(?:"([^"\\\n]+)"|'([^'\\\n]+)'|` + "`([^`\\\\$\n]+)`)")

// looksAt are the pictures that script looked at, as far as it says so itself.
// Which they were if it worked the paths out, nothing in the conversation says: it is
// what the script did, and nobody notes that.
func looksAt(script string) (paths []string) {
	for _, m := range looking.FindAllStringSubmatch(script, -1) {
		paths = append(paths, m[1]+m[2]+m[3])
	}
	return paths
}

// looks says whether there is a tool that takes the path of a picture.
func (c *Config) looks() bool {
	return toolOf(c.Engine.Tools, "", "view_image") != nil || toolOf(c.Engine.Tools, tools.ImageGenNamespace, tools.ImageGenName) != nil
}

// still is what of it the model has, and of what the program brought, brought things, but
// for lost: for the user. nil: nothing.
func (s madeShort) still(brought int, lost []string) *engine.Still {
	still := &engine.Still{Tools: s.found, Brought: brought, Outputs: len(s.had.Outputs), Pictures: len(s.had.Pictures), Lost: lost}
	for _, t := range s.had.Tools {
		still.Tools = append(still.Tools, t.Name)
	}
	if len(still.Tools)+still.Brought+still.Outputs+still.Pictures+len(still.Lost) == 0 {
		return nil
	}
	return still
}

// tellHad is what to put after a summary for h. No item: nothing.
func (tc *turnContext) tellHad(h worldstate.Had) []codexapi.Item {
	text := h.Text()
	if text == "" {
		return nil
	}
	return []codexapi.Item{hostcontext.Untrusted(fragment.HadEarlier, text, tc.cfg.UntrustedAsMessages)}
}
