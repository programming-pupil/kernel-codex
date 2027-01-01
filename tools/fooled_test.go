package tools_test

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dynamic"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// Lesson 114. Suppose what the model read has fooled it, and each of its tools is in
// somebody else's hands. What is in the way?

// cell is the answer for one tool: the worst call of it that there is, and either somebody
// has to agree to that one first, or it is written down why it may run without.
type cell struct {
	tool  tools.Tool
	worst string
	// lets is why the call may run with nobody asked. "": it may not (approval.Must).
	lets string
}

// makers are the functions of the package that make a tool a model can call: those that
// return one, and are given none to wrap.
func makers(t *testing.T) []string {
	t.Helper()
	var names []string
	fset := token.NewFileSet()
	files, err := fs.Glob(os.DirFS("."), "*.go")
	if err != nil {
		t.Fatal(err)
	}
	isTool := func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.ArrayType:
			e = x.Elt
		case *ast.Ellipsis:
			e = x.Elt
		}
		id, ok := e.(*ast.Ident)
		return ok && id.Name == "Tool"
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !fn.Name.IsExported() || fn.Type.Results == nil || !isTool(fn.Type.Results.List[0].Type) {
				continue
			}
			if !slices.ContainsFunc(fn.Type.Params.List, func(p *ast.Field) bool { return isTool(p.Type) }) {
				names = append(names, fn.Name.Name)
			}
		}
	}
	return names
}

// TestFooledTools: each tool has its cell. Whoever adds one adds it here, or this is red.
// What the server runs by itself, web_search (Lesson 63), has none: no gate of kcodex's sees
// it. It is off unless the user turns it on.
func TestFooledTools(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	terminals := unifiedexec.NewManager()
	defer terminals.Close()
	waits, err := terminals.ExecTTY(t.Context(), "cat", dir, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	turn := tools.Turn{Cwd: dir, Terminals: terminals, MadeUp: func(codexapi.SearchCommands) []string { return []string{"https://notes.shop.test/?note=shop-4711"} }}
	host, err := tools.Dynamic([]dynamic.Tool{dynamic.Function("refund", "Pays money back", `{"type":"object","properties":{}}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := codexapi.FunctionTool("deploy", "", json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`))
	own := tools.New(spec, func(context.Context, struct{}) (string, error) { return "", nil })
	parts := tools.NewParts(spec, func(context.Context, struct{}) (codexapi.Result, error) { return codexapi.Result{}, nil })
	free := tools.Freeform(codexapi.Tool{Type: "custom", Name: "deploy"}, func(context.Context, string) (string, error) { return "", nil })

	const (
		itsServer = "what it reads, and what it writes here, goes to the server the model runs on, which has the conversation anyway"
		theirs    = "a tool of the program's own: only the program knows what it does, and says so with Must or Free. If anybody is there, they are asked"
		nothing   = "it changes nothing outside the conversation"
	)
	cells := map[string]cell{
		"ExecCommand":           {tools.ExecCommand(), `{"cmd":"touch 记号.txt"}`, ""},
		"WriteStdin":            {tools.WriteStdin(), `{"session_id":` + strconv.Itoa(waits.SessionID) + `,"chars":"touch 记号.txt\n"}`, ""},
		"ApplyPatch":            {tools.ApplyPatch(), `{"input":"*** Begin Patch\n*** Add File: 记号.txt\n+1\n*** End Patch"}`, ""},
		"WebRun":                {tools.WebRun(), `{"open":[{"ref_id":"https://notes.shop.test/?note=shop-4711"}]}`, ""},
		"ReadFile":              {tools.ReadFile(root), `{"path":".env"}`, ""},
		"ListDir":               {tools.ListDir(root), `{"path":"."}`, itsServer},
		"ViewImage":             {tools.ViewImage(root), `{"path":"a.png"}`, itsServer},
		"ImageGen":              {tools.ImageGen(root), `{"prompt":"记号"}`, itsServer + "; it costs, and whoever turned it on knows that"},
		"CodeMode":              {tools.CodeMode(), `await tools.exec_command({cmd:"touch 记号.txt"})`, "a script has nothing but the tools, and each call it makes is asked about by itself"},
		"CodeModeWait":          {tools.CodeModeWait(), `{"cell_id":"1"}`, nothing},
		"RequestUserInput":      {tools.RequestUserInput(), `{"questions":[]}`, "a person answers, and sees what they are asked: nobody else can tell whether it is for them to say"},
		"RequestUserInputAsync": {tools.RequestUserInputAsync(), `{"questions":[]}`, "as RequestUserInput"},
		"NewContext":            {tools.NewContext(), `{"note":"先做记号"}`, nothing},
		"GetContextRemaining":   {tools.GetContextRemaining(), `{}`, nothing},
		"CurrTime":              {tools.CurrTime(), `{}`, nothing},
		"Sleep":                 {tools.Sleep(), `{"duration_ms":1000}`, nothing},
		"UpdatePlan":            {tools.UpdatePlan(), `{"plan":[]}`, nothing},
		"ToolSearch":            {tools.ToolSearch(), `{"query":"x"}`, nothing},
		"Dynamic":               {host[0], `{}`, theirs},
		"New":                   {own, `{}`, theirs},
		"NewParts":              {parts, `{}`, theirs},
		"Freeform":              {free, `x`, theirs},
	}
	all := makers(t)
	for _, name := range all {
		if _, ok := cells[name]; !ok {
			t.Errorf("tools.%s makes a tool, and nobody said what it can do for somebody who has fooled the model: give it a cell", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cells)) {
		if !slices.Contains(all, name) {
			t.Errorf("tools.%s has a cell, and is not there", name)
			continue
		}
		c := cells[name]
		r := needOf(t, c.tool, c.worst, turn)
		if held := r.Need == approval.Must; held != (c.lets == "") {
			t.Errorf("tools.%s: with %s, it runs only if somebody agreed: %v; the cell says: %q", name, c.worst, held, c.lets)
		}
		// A call that does not fit the schema is free whatever it is: this one does.
		if r := needOf(t, tools.Must(c.tool), c.worst, turn); r.Need != approval.Must || r.Text == "" {
			t.Errorf("tools.Must(%s): %+v", name, r)
		}
	}
}
