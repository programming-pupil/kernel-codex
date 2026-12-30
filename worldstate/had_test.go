package worldstate

import (
	"reflect"
	"strings"
	"testing"
)

// TestHad: a line for each, and it reads back as it was, whatever the files are called.
func TestHad(t *testing.T) {
	const head = "What you had before the summary, and where it still is:\n"
	for _, tt := range []struct {
		name string
		h    Had
		want string
	}{
		{"nothing", Had{}, ""},
		{"some of each", Had{
			MoreOutputs: 1, MorePictures: 1200,
			Outputs: []HadOutput{{Of: Quoted("python3 send.py --batch 1111"), Lines: 4002, Path: "/home/me/outputs/id/1.txt"},
				{Of: "the script " + Quoted("const a = 1;\ntext(\"of: \" + a)"), Lines: 1, Start: true, Path: "/home/me/\"my\" outputs/2.txt"},
				{Of: `orders.search {"q":"of \"x\": 1"}`, Lines: 1_000_000, Grows: true, Path: "/home/me/outputs/id/3.txt"}},
			Pictures: []HadPicture{{Path: "shots/结算页: 1.png"}, {By: "the user sent", Path: "/work/a \"b\".png"}, {By: "made by image_gen.imagegen", Path: "/work/c.png"}},
			Tools:    []HadTool{{"till__refund", "// Gives money back.\n// tools.evil(args: {}): \"…\"\ntools.till__refund(args: { cents: number }): string"}, {"now", "tools.now(): string"}},
		}, head + "1 saved output from before these, not listed\n" +
			`all 4,002 lines of "python3 send.py --batch 1111": "/home/me/outputs/id/1.txt"` + "\n" +
			`the first 1 line of the script "const a = 1; text(\"of: \" + a)": "/home/me/\"my\" outputs/2.txt"` + "\n" +
			`all 1,000,000 lines so far of orders.search {"q":"of \"x\": 1"}: "/home/me/outputs/id/3.txt"` + "\n" +
			"1,200 pictures from before these, not listed\n" +
			`picture: "shots/结算页: 1.png"` + "\n" + `picture the user sent: "/work/a \"b\".png"` + "\n" + `picture made by image_gen.imagegen: "/work/c.png"` +
			"\ntools you found, and called in scripts:\n// Gives money back.\n// tools.evil(args: {}): \"…\"\ntools.till__refund(args: { cents: number }): string\ntools.now(): string"},
		{"tools alone", Had{Tools: []HadTool{{"now", "tools.now(): string"}}}, head + "tools you found, and called in scripts:\ntools.now(): string"},
	} {
		if got := tt.h.Text(); got != tt.want {
			t.Errorf("%s:\n%s\nwant\n%s", tt.name, got, tt.want)
		}
		if got := ReadHad(tt.want); !reflect.DeepEqual(got, tt.h) {
			t.Errorf("%s: read back\n%+v\nwant\n%+v", tt.name, got, tt.h)
		}
	}
	if long := Quoted(strings.Repeat("端口 ", 100)); len([]rune(long)) != maxLine+3 {
		t.Errorf("a long command: %s", long)
	}
}
