// Command orders is a job of many calls: which of twenty orders have a
// total that is wrong? There is no tool that says so. The model has one
// that lists the orders, and one that gets one of them; with exec it writes
// a script that gets all twenty and adds them up, and reads three lines.
// Lesson 70 adds it.
//
// It prints each request with its tokens, each call, those a script makes
// further in, and at the end how much the calls returned, and how much of
// that went into the session. With -one-by-one the model has no exec: run
// it both ways, and compare.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/orders
//	go run ./examples/orders -one-by-one
package main

import (
	"context"
	_ "embed" // the orders
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const (
	instructions = "你帮一家小网店核对订单。金额的单位是分。用中文回答，简短。"
	question     = "把所有订单核一遍：每件的数量乘单价，加起来，加运费，减折扣，应该等于 total。哪几单不对，差多少？"
)

// ordersJSON is the shop: twenty orders, all made up, three of them wrong.
//
//go:embed orders.json
var ordersJSON []byte

type order struct {
	ID string `json:"id"`
}

// orderSchema is what get_order returns, for a script to know.
const orderSchema = `{"type":"object","properties":{"id":{"type":"string"},"placed_at":{"type":"string"},"status":{"type":"string"},` +
	`"customer":{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"},"address":{"type":"string"}},"required":["id","name","address"]},` +
	`"lines":{"type":"array","items":{"type":"object","properties":{"sku":{"type":"string"},"name":{"type":"string"},"quantity":{"type":"integer"},"unit_price":{"type":"integer"}},"required":["sku","name","quantity","unit_price"]}},` +
	`"shipping":{"type":"integer"},"discount":{"type":"integer"},"total":{"type":"integer"}},` +
	`"required":["id","placed_at","status","customer","lines","shipping","discount","total"]}`

// tools are the shop's two. They only read, so calls may run side by side.
func tools() ([]kcodex.Tool, error) {
	var all []json.RawMessage
	if err := json.Unmarshal(ordersJSON, &all); err != nil {
		return nil, err
	}
	byID := map[string]string{}
	ids := make([]string, len(all))
	for i, raw := range all {
		var o order
		if err := json.Unmarshal(raw, &o); err != nil {
			return nil, err
		}
		ids[i], byID[o.ID] = o.ID, string(raw)
	}
	list := kcodex.ToolSpec{Type: "function", Name: "list_orders", Description: "列出所有订单的编号。",
		Parameters:   json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"array","items":{"type":"string"}}`)}
	get := kcodex.ToolSpec{Type: "function", Name: "get_order", Description: "查一个订单：客户、每件商品、运费、折扣、总额。",
		Parameters:   json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"订单编号，比如 O-1001"}},"required":["id"],"additionalProperties":false}`),
		OutputSchema: json.RawMessage(orderSchema)}
	return []kcodex.Tool{
		kcodex.Parallel(kcodex.NewTool(list, func(context.Context, struct{}) (string, error) {
			b, err := json.Marshal(ids)
			return string(b), err
		})),
		kcodex.Parallel(kcodex.NewTool(get, func(_ context.Context, o order) (string, error) {
			found, ok := byID[o.ID]
			if !ok {
				return "", fmt.Errorf("no order %q", o.ID)
			}
			return found, nil
		})),
	}, nil
}

func main() {
	if kcodex.ServeScripts(os.Args, os.Stdin, os.Stdout) { // Lesson 74: scripts have processes of their own
		return
	}
	name := flag.String("m", "gpt-6-luna", "model")
	oneByOne := flag.Bool("one-by-one", false, "without exec: every call is the model's own")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "orders: OPENAI_API_KEY is not set")
		os.Exit(2)
	}
	q := question
	if flag.NArg() > 0 {
		q = strings.Join(flag.Args(), " ")
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name}
	if err := run(context.Background(), cfg, !*oneByOne, q, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "orders:", err)
		os.Exit(1)
	}
}

// run is main without the environment, so a test can give it a fake model.
func run(ctx context.Context, cfg kcodex.Config, scripts bool, question string, out io.Writer) error {
	ts, err := tools()
	if err != nil {
		return err
	}
	if scripts {
		ts = append(ts, kcodex.CodeMode())
	}
	cfg.Instructions, cfg.Tools = instructions, ts
	agent, err := kcodex.New(cfg)
	if err != nil {
		return err
	}
	s := agent.Start(ctx)
	p := &printer{w: out}
	res, err := s.Run(ctx, question, p.event)
	if err == nil {
		fmt.Fprintf(out, "\n%s\n\n", res.LastMessage)
		p.sum()
	}
	if closed := s.Close(); err == nil {
		err = closed
	}
	return err
}

// printer prints a turn, and adds up what it took.
type printer struct {
	w                io.Writer
	requests, calls  int
	in, cached, out  int
	returned, stayed int // bytes the calls returned, and of those in the session
}

func (p *printer) event(ev kcodex.Event) {
	switch ev := ev.(type) {
	case kcodex.RequestSent:
		p.requests++
		fmt.Fprintf(p.w, "request %d\n", ev.N)
	case kcodex.ReplyReceived:
		if u := ev.Reply.Usage; u != nil {
			p.in, p.cached, p.out = p.in+u.InputTokens, p.cached+u.InputTokensDetails.CachedTokens, p.out+u.OutputTokens
			fmt.Fprintf(p.w, "  %d tokens in, %d of them cached; %d out\n", u.InputTokens, u.InputTokensDetails.CachedTokens, u.OutputTokens)
		}
	case kcodex.ToolStarted:
		p.calls++
		indent := "  "
		if ev.Parent != "" {
			indent = "      " // a script's
		}
		fmt.Fprintf(p.w, "%s%s %s\n", indent, ev.Call.QualifiedName(), strings.ReplaceAll(strings.TrimSpace(ev.Call.CallInput()), "\n", "\n    "))
	case kcodex.ToolDone:
		if ev.Call.Name != "exec" {
			p.returned += len(ev.Output)
		}
		if ev.Parent == "" {
			p.stayed += len(ev.Output)
		}
		if ev.Call.Name == "exec" {
			fmt.Fprintf(p.w, "  → %s\n", strings.ReplaceAll(ev.Output, "\n", "\n    "))
		}
	}
}

func (p *printer) sum() {
	fmt.Fprintf(p.w, "%d requests, %d calls; %d tokens in, %d of them cached, %d out\n", p.requests, p.calls, p.in, p.cached, p.out)
	fmt.Fprintf(p.w, "the tools returned %d bytes; %d bytes went into the session\n", p.returned, p.stayed)
}
