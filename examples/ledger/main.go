// Command ledger is a Go program whose model checks two thousand orders,
// made up, and is asked about them again. Fetching them takes a while, and
// all of them are far more than anybody wants in a conversation. Lesson 73
// adds it.
//
// The script that fetched them can put them away (store), and the next one
// load them: watch how many pages each question fetches. What the model is to
// hear early, the script says while it runs on (notify). The last question
// comes after the session was closed and resumed, which -resume 0 leaves
// out: what was stored is not there any more.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/ledger
//	go run ./examples/ledger -resume 0 '哪个大区的订单最多？' '那个大区一共多少钱？'
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

// instructions say what this program knows, and the tool's description
// cannot: that the same orders will be asked about again. Without the last
// two sentences gpt-6-luna used neither store nor notify, and fetched every
// page a second time.
const instructions = "你帮一家小网店对账。金额的单位是分。用中文回答，一两句话。" +
	"取回来的订单用 store 存下，后面的问题先 load，没有再取。客人要先听到的，查到就 notify。"

// questions are what is asked if nothing else is, the last one after the
// session was resumed.
var questions = []string{
	"把所有订单核一遍：每件的数量乘单价，加起来应该等于 total。查到第一单不对的，先告诉我是哪一单，再接着查完。",
	"不对的那些，一共差多少？哪个大区差得最多？",
	"华南大区不对的有几单？",
}

func main() {
	if kcodex.ServeScripts(os.Args, os.Stdin, os.Stdout) { // Lesson 74: scripts have processes of their own
		return
	}
	name := flag.String("m", "gpt-6-luna", "model")
	page := flag.Duration("page", 3*time.Second, "how long fetching a page of orders takes")
	resume := flag.Int("resume", -1, "close the session before question `N`, and resume it; 0: never, -1: before the last one")
	flag.Parse()
	key, ask := os.Getenv("OPENAI_API_KEY"), flag.Args()
	if key == "" {
		fmt.Fprintln(os.Stderr, "Usage: OPENAI_API_KEY=… ledger [-m model] [-page 3s] [-resume N] [question…]")
		os.Exit(2)
	}
	if len(ask) == 0 {
		ask = questions
	}
	if *resume < 0 {
		*resume = len(ask)
	}
	dir, err := os.MkdirTemp("", "ledger")
	if err == nil {
		cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name, Effort: "low",
			ToolMode: kcodex.ToolModeCodeMode, SessionsDir: dir}
		err = run(context.Background(), cfg, os.Stdout, *page, *resume, ask)
		os.RemoveAll(dir) // the session's file: the questions are made up too
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ledger:", err)
		os.Exit(1)
	}
}

// run is main without the environment, so a test can give it a fake model.
func run(ctx context.Context, cfg kcodex.Config, out io.Writer, page time.Duration, resume int, ask []string) error {
	d := &diary{w: out, start: time.Now()}
	cfg.Instructions = instructions
	cfg.Tools = []kcodex.Tool{d.orders(page), kcodex.CodeMode(), kcodex.CodeModeWait()}
	agent, err := kcodex.New(cfg)
	if err != nil {
		return err
	}
	s := agent.Start(ctx)
	defer func() { s.Close() }()
	for i, q := range ask {
		if i+1 == resume {
			if err := s.Close(); err != nil {
				return err
			}
			if s, err = agent.ResumeID(ctx, s.ID()); err != nil {
				return err
			}
			d.say("the session was closed, and is resumed")
		}
		d.say("you: %s", q)
		before := d.fetched()
		res, err := s.Run(ctx, q, d.event)
		if err != nil {
			return err
		}
		d.say("%d requests, %d pages fetched\n", res.Requests, d.fetched()-before)
	}
	fmt.Fprintf(out, "%d tokens in, %d of them cached; %d out\n", d.in, d.cached, d.out)
	return nil
}

const (
	pages   = 40
	perPage = 50
)

type line struct {
	SKU      string `json:"sku"`
	Quantity int    `json:"quantity"`
	Price    int    `json:"price"`
}

type order struct {
	ID     string `json:"id"`
	Region string `json:"region"`
	Lines  []line `json:"lines"`
	Total  int    `json:"total"`
}

// orderAt is order n, from 0. One in 37 or so has a total that is wrong.
func orderAt(n int) order {
	o := order{ID: fmt.Sprintf("A-%04d", n+1), Region: []string{"华东", "华南", "华北", "西南"}[n*7%11%4]}
	for i := range 1 + n%3 {
		l := line{SKU: fmt.Sprintf("K%02d", (n*13+i*5)%60), Quantity: 1 + (n+i)%4, Price: 900 + (n*37+i*110)%4100}
		o.Lines = append(o.Lines, l)
		o.Total += l.Quantity * l.Price
	}
	if n%37 == 29 {
		o.Total += (n%9 - 4) * 100
		if n%9 == 4 {
			o.Total += 50
		}
	}
	return o
}

// orders is the one tool: a page of the orders. It only reads, so a script
// may ask for several at once.
func (d *diary) orders(takes time.Duration) kcodex.Tool {
	spec := kcodex.ToolSpec{Type: "function", Name: "list_orders",
		Description: fmt.Sprintf("Get a page of the orders, %d on each, %d pages, the first is 1.", perPage, pages),
		Parameters:  json.RawMessage(`{"type":"object","properties":{"page":{"type":"integer"}},"required":["page"],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"region":{"type":"string"},` +
			`"lines":{"type":"array","items":{"type":"object","properties":{"sku":{"type":"string"},"quantity":{"type":"integer"},"price":{"type":"integer"}},"required":["sku","quantity","price"]}},` +
			`"total":{"type":"integer"}},"required":["id","region","lines","total"]}}`)}
	return kcodex.Parallel(kcodex.NewTool(spec, func(ctx context.Context, a struct{ Page int }) (string, error) {
		if a.Page < 1 || a.Page > pages {
			return "", fmt.Errorf("there is no page %d, only 1 to %d", a.Page, pages)
		}
		select {
		case <-time.After(takes):
		case <-ctx.Done():
			return "", ctx.Err()
		}
		var got []order
		for n := range perPage {
			got = append(got, orderAt((a.Page-1)*perPage+n))
		}
		d.mu.Lock()
		d.got++
		d.mu.Unlock()
		b, err := json.Marshal(got)
		return string(b), err
	}))
}

// diary prints what happens, and when. The calls that a script makes are
// counted, not printed.
type diary struct {
	mu              sync.Mutex // guards got: calls run side by side
	got             int        // pages
	w               io.Writer
	start           time.Time
	in, cached, out int
}

func (d *diary) fetched() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.got
}

func (d *diary) say(format string, args ...any) {
	text := strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", "\n       ")
	fmt.Fprintf(d.w, "%5.1fs %s\n", time.Since(d.start).Seconds(), strings.TrimRight(text, " "))
}

func (d *diary) event(ev kcodex.Event) {
	switch ev := ev.(type) {
	case kcodex.ReplyReceived:
		if u := ev.Reply.Usage; u != nil {
			d.in, d.cached, d.out = d.in+u.InputTokens, d.cached+u.InputTokensDetails.CachedTokens, d.out+u.OutputTokens
		}
		for _, it := range ev.Reply.Output {
			for _, c := range it.Content {
				if it.Type == "message" {
					d.say("the model: %s", c.Text)
				}
			}
		}
	case kcodex.ToolStarted:
		if ev.Parent == "" {
			d.say("the model calls %s:\n%s", ev.Call.QualifiedName(), ev.Call.CallInput())
		}
	case kcodex.ToolDone:
		if ev.Parent == "" {
			d.say("the model reads:\n%s", ev.Output)
		}
	case kcodex.InputRecorded:
		if script, text, ok := ev.Item.Notice(); ok {
			d.say("script %d says, by itself:\n%s", script, text)
		}
	}
}
