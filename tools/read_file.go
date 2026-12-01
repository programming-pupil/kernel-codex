package tools

import (
	"context"
	"encoding/json"
	"os"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// ReadFile is read_file, kcodex's first tool. Lesson 2 wrote it inside the
// debug call command, its description in one place and its code in a
// switch; lesson 7 moves both halves here. It reads one text file below
// root and refuses paths that leave it. root may be nil when only the
// description is wanted. It only reads, so its calls may run alongside
// others (Lesson 13).
func ReadFile(root *os.Root) Tool {
	return Parallel(New(readFileSpec, func(_ context.Context, args pathArgs) (string, error) {
		data, err := root.ReadFile(args.Path) // refuses paths that leave the root
		if err != nil {
			return "", err
		}
		return string(data), nil
	}))
}

var readFileSpec = codexapi.FunctionTool("read_file", "读取工作目录里的一个文本文件，返回全文。",
	json.RawMessage(`{"type":"object","properties":{"path":{"type":"string",`+
		`"description":"相对工作目录的路径，比如 go.mod"}},"required":["path"],"additionalProperties":false}`))

// pathArgs are the arguments of a tool that takes one path.
type pathArgs struct {
	Path string `json:"path"`
}
