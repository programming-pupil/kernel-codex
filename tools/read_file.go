package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spill"
)

// ReadFile is read_file, kcodex's first tool. Lesson 2 wrote it inside the
// debug call command, its description in one place and its code in a
// switch; lesson 7 moves both halves here. It reads one text file below
// root and refuses paths that leave it. root may be nil when only the
// description is wanted. It only reads, so its calls may run alongside
// others (Lesson 13).
//
// Lesson 92: it reads the saved outputs of the session as well (Turn.Outputs),
// the only files outside root, and a part of a file: some lines, or those with
// a word in them. A model with a shell has sed and rg for that. One without got
// the start and the end of a long file, and had no way to the middle. Codex had
// tools of the kind, read_file and grep_files, and took them out in March of
// 2026 (openai/codex#15773, #15775, which do not say why): there the model has a
// shell, unless somebody turns that off.
//
// Lesson 111: nobody is asked about it, but for a file whose name says that there is a
// key in it (readFile.Approval).
func ReadFile(root *os.Root) Tool { return Parallel(readFile{root}) }

type readFile struct{ root *os.Root }

var readFileSpec = codexapi.Tool{Type: "function", Name: "read_file",
	Description: "读取工作目录里的一个文本文件，或者存下来的一份工具输出。太长的只给开头和结尾：先用 find 搜，再用 offset、limit 读一段。",
	// Not strict: a strict tool has to be given every argument, and most calls
	// need no more than the path.
	Parameters: json.RawMessage(`{"type":"object","properties":{` +
		`"path":{"type":"string","description":"相对工作目录的路径，比如 go.mod；存下来的工具输出写完整路径"},` +
		`"find":{"type":"string","description":"只要含有这段文字的行，每行前面带行号，大小写要一致"},` +
		`"offset":{"type":"integer","description":"从第几行开始，第一行是 1"},` +
		`"limit":{"type":"integer","description":"最多要几行"}` +
		`},"required":["path"],"additionalProperties":false}`)}

func (readFile) Spec() codexapi.Tool { return readFileSpec }

func (t readFile) Handle(ctx context.Context, call Call) (string, error) {
	r, err := t.HandleParts(ctx, call)
	return r.String(), err
}

// lines is what read_file is asked for besides the path.
type lines struct {
	Find   string `json:"find"`
	Offset *int   `json:"offset"`
	Limit  *int   `json:"limit"`
}

// HandleParts implements PartsTool. What it returns fits: nothing of it is cut
// where it goes into the history, nor saved, for the file is there already. A
// script gets all it asks for, whatever its length.
func (t readFile) HandleParts(ctx context.Context, call Call) (codexapi.Result, error) {
	var args struct {
		pathArgs
		lines
	}
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return codexapi.Result{}, err
	}
	from, most := 1, math.MaxInt
	if args.Offset != nil {
		from = *args.Offset
	}
	if args.Limit != nil {
		most = *args.Limit
	}
	switch {
	case from < 1:
		return codexapi.Result{}, errors.New("offset is the number of a line, and the first one is 1")
	case most < 1:
		return codexapi.Result{}, errors.New("limit is how many lines you want, 1 at least")
	case strings.ContainsAny(args.Find, "\r\n"):
		return codexapi.Result{}, errors.New("find is a piece of one line: there can be no line end in it")
	}
	text, err := t.read(call.Turn, args.Path)
	if err != nil {
		return codexapi.Result{}, err
	}
	room := excerpt.Set(call.Turn.Truncation)
	if forScript(ctx) {
		room = excerpt.Limit{Mode: models.Bytes, Limit: math.MaxInt64 / 8}
	} else {
		text = strings.ToValidUTF8(text, "\uFFFD") // as it goes into the history (Lesson 91)
	}
	if args.Offset != nil && from > 1 && from > excerpt.Lines(text) {
		return codexapi.Result{}, fmt.Errorf("there is no line %d: the last one is %d", from, excerpt.Lines(text))
	}
	switch {
	case args.Find != "":
		return find(text, args.Find, from, most, room), nil
	case args.Offset != nil || args.Limit != nil:
		return part(text, from, most, room), nil
	case excerpt.Fits(text, excerpt.Gate(room)):
		return codexapi.Result{Text: text}, nil
	}
	note := fmt.Sprintf("The file has all of it: %s.", spill.ByReadFile)
	var r codexapi.Result
	r.Text, r.Cut = excerpt.Warned(text, excerpt.Room(room, room, excerpt.Warning(1<<40), "Total output lines: 1000000000\n\n", note))
	r.Cut.File = args.Path
	r.Text = spill.After(r.Text, note)
	return r, nil
}

// read returns the text of the file at path. A saved output is not below root:
// the turn knows which of them may be read.
func (t readFile) read(turn Turn, path string) (string, error) {
	open := func() (*os.File, error) { return turn.open(t.root, path) }
	if turn.Outputs.Has(path) {
		open = func() (*os.File, error) { return turn.openOutput(path) }
	}
	f, err := open() // Lesson 118
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	return string(b), err
}

// noteRoom is as long as what part and find say below what they return.
const noteRoom = "(Lines 1000000000 to 1000000000 of 1000000000. That is only the start of line 1000000000, which has 1000000000 bytes: find gives you what is around a word in it. Go on with offset 1000000000.)"

// part is text from line from on, most lines of it at most, as many as there is
// room for. It says which they are, and where to go on.
func part(text string, from, most int, room excerpt.Limit) codexapi.Result {
	total := excerpt.Lines(text)
	rest := text
	for range from - 1 {
		rest = rest[strings.IndexByte(rest, '\n')+1:]
	}
	asked, end := rest, 0
	for range most {
		i := strings.IndexByte(rest[end:], '\n')
		if i < 0 {
			end = len(rest)
			break
		}
		end += i + 1
	}
	asked = asked[:end]
	r := codexapi.Result{Text: excerpt.Start(asked, excerpt.Room(room, room, noteRoom))}
	to := from + excerpt.Lines(r.Text) - 1
	says := fmt.Sprintf("Lines %d to %d of %d.", from, to, total)
	if from == to {
		says = fmt.Sprintf("Line %d of %d.", from, total)
	}
	if total == 0 {
		says = "The file is empty."
	}
	if len(r.Text) < len(asked) {
		r.Cut = codexapi.Cut{Of: excerpt.Tokens(asked), Read: excerpt.Tokens(r.Text), Lines: excerpt.Lines(asked)}
		if !strings.HasSuffix(r.Text, "\n") {
			line, _, _ := strings.Cut(asked, "\n")
			says += fmt.Sprintf(" That is only the start of line %d, which has %d bytes: find gives you what is around a word in it.", from, len(line))
		}
	}
	if to < total {
		says += fmt.Sprintf(" Go on with offset %d.", to+1)
	}
	r.Text = spill.After(r.Text, "("+says+")")
	return r
}

// find is the lines of text with word in them, from line from on, most of them
// at most, as many as there is room for, each after its number.
func find(text, word string, from, most int, room excerpt.Limit) codexapi.Result {
	left := excerpt.Room(room, room, noteRoom)
	var out strings.Builder
	var r codexapi.Result
	have, shown, next := 0, 0, 0 // next: the first line that has it and is not shown
	alike, first := 0, 0         // lines that have it but for small and capital letters
	small := strings.ToLower(word)
	n := 0
	for line := range strings.Lines(text) {
		if n++; n < from {
			continue
		}
		line = strings.TrimSuffix(line, "\n")
		if !strings.Contains(line, word) {
			if have == 0 && strings.Contains(strings.ToLower(line), small) {
				if alike++; alike == 1 {
					first = n
				}
			}
			continue
		}
		have++
		entry := fmt.Sprintf("%d: %s\n", n, around(line, word))
		if next != 0 || shown == most {
			next = cmp.Or(next, n)
			continue
		}
		size := int64(len(entry))
		if left.Mode == models.Tokens {
			size = int64(excerpt.Tokens(entry))
		}
		if size > left.Limit {
			if shown > 0 {
				next = n
				continue
			}
			entry = excerpt.Start(entry, left) + "\n" // else it would be told to go on here, again and again
			size = left.Limit
		}
		left.Limit -= size
		out.WriteString(entry)
		shown++
	}
	var says string
	switch {
	case have == 0 && alike > 0:
		says = fmt.Sprintf("No line has it as it is written here. %d have it with other small and capital letters, line %d the first.", alike, first)
	case have == 0 && from > 1:
		says = fmt.Sprintf("No line has it, from line %d on.", from)
	case have == 0:
		says = "No line has it."
	case next != 0:
		says = fmt.Sprintf("%d lines have it, and these are the first %d. Go on with offset %d.", have, shown, next)
	case have == 1:
		says = "1 line has it."
	default:
		says = fmt.Sprintf("%d lines have it.", have)
	}
	r.Text = spill.After(out.String(), "("+says+")")
	return r
}

// How much of a long line find shows.
const (
	longLine  = 500 // bytes: a longer one is not shown whole
	eachSide  = 150 // bytes around the word in it
	mostTimes = 20  // that it is shown there
)

// around is line, or, if it is long, what is around word in it.
func around(line, word string) string {
	if len(line) <= max(longLine, 2*len(word)) {
		return line
	}
	var b strings.Builder
	done, times := 0, 0 // line up to done is dealt with
	for {
		i := strings.Index(line[done:], word)
		if i < 0 {
			break
		}
		i += done
		if times++; times > mostTimes {
			fmt.Fprintf(&b, " (%d times more in this line)", strings.Count(line[i:], word))
			return b.String()
		}
		start, end := excerpt.Whole(line, max(done, i-eachSide), min(len(line), i+len(word)+eachSide))
		if start > done || done == 0 && start > 0 {
			b.WriteString("…")
		}
		b.WriteString(line[start:end])
		done = end
	}
	if done < len(line) {
		b.WriteString("…")
	}
	return b.String()
}

// pathArgs are the arguments of a tool that takes one path.
type pathArgs struct {
	Path string `json:"path"`
}
