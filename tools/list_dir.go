package tools

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// ListDir is list_dir: what is in one directory below root, one name a
// line, in order, a directory with a / after its name. Lesson 7 adds it to
// show what a new tool takes: this file and one line in the list of tools.
// The engine does not change.
// It only reads, so its calls may run alongside others (Lesson 13).
func ListDir(root *os.Root) Tool {
	return Parallel(Free(New(listDirSpec, func(_ context.Context, args pathArgs) (string, error) {
		f, err := root.Open(args.Path) // refuses paths that leave the root
		if err != nil {
			return "", err
		}
		defer f.Close()
		entries, err := f.ReadDir(-1)
		if err != nil {
			return "", err
		}
		// ReadDir gives the order the file system keeps; sort, so the
		// same directory reads the same every time.
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		var b strings.Builder
		for _, e := range entries {
			b.WriteString(e.Name())
			if e.IsDir() {
				b.WriteByte('/')
			}
			b.WriteByte('\n')
		}
		if b.Len() == 0 {
			return "(empty directory)", nil
		}
		return b.String(), nil
	})))
}

var listDirSpec = codexapi.FunctionTool("list_dir", "列出工作目录里一个目录下的文件和子目录，一行一个，子目录后面带 /。",
	json.RawMessage(`{"type":"object","properties":{"path":{"type":"string",`+
		`"description":"相对工作目录的路径，工作目录本身写 ."}},"required":["path"],"additionalProperties":false}`))
