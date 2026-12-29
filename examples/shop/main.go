// Command shop is a Go program with more tools than a model needs to see:
// a hundred and twenty, of the twelve systems of a small online shop, all
// of them made up. The model gets one, tool_search, and looks for the two
// or three it wants. Lesson 65 adds it.
//
// It answers one question, and prints what went out and came back: each
// request, with how much of it the server had cached, what was looked for
// and found, each call. With -all every request has all the tools: run it
// twice, and compare the tokens.
//
// With -scripts the model gets exec alone, and does all this in scripts;
// with -print the program asks no model, and prints what exec, or
// tool_search, tells of the 120 tools. Lesson 71.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/shop '订单 O-88213 到货时有一件碎了，退 35 元给客户，理由写「到货破损」。'
//	go run ./examples/shop -all '…'
//	go run ./examples/shop -scripts '…'
//	go run ./examples/shop -scripts -print
package main

import (
	"context"
	_ "embed" // the catalog
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const instructions = "你是一家小网店的客服助手，帮店员查订单、改订单、退款。动钱之前先查订单。用中文回答，一两句话。"

func main() {
	if kcodex.ServeScripts(os.Args, os.Stdin, os.Stdout) { // Lesson 74: scripts have processes of their own
		return
	}
	name := flag.String("m", "gpt-6-luna", "model")
	all := flag.Bool("all", false, "every tool in every request, nothing to look for")
	scripts := flag.Bool("scripts", false, "the model gets exec alone, and calls the tools in scripts")
	list := flag.Bool("print", false, "print what the model is told of the tools, and ask it nothing")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	if *list {
		key = "none" // no request is made
	}
	if key == "" || flag.NArg() != 1 && !*list {
		fmt.Fprintln(os.Stderr, "Usage: OPENAI_API_KEY=… shop [-m model] [-all] [-scripts] QUESTION\n       shop [-m model] [-all] [-scripts] -print")
		os.Exit(2)
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name, Effort: "low"}
	if *all {
		cfg.ToolSearchFrom = -1
	}
	if *scripts {
		cfg.ToolMode = kcodex.ToolModeCodeModeOnly
	}
	if err := run(context.Background(), cfg, os.Stdout, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "shop:", err)
		os.Exit(1)
	}
}

// run is main without the environment, so a test can give it a fake model.
func run(ctx context.Context, cfg kcodex.Config, out io.Writer, question string) error {
	ts, err := shopTools()
	if err != nil {
		return err
	}
	if cfg.ToolMode != "" {
		ts = append(ts, kcodex.CodeMode())
	}
	cfg.Instructions, cfg.Tools = instructions, ts
	agent, err := kcodex.New(cfg)
	if err != nil {
		return err
	}
	if err := describe(out, agent, cfg.ModelName); err != nil {
		return err
	}
	if question == "" {
		return tell(out, agent, cfg.ModelName)
	}
	s := agent.Start(ctx)
	defer s.Close()
	p := &printer{w: out}
	res, err := s.Run(ctx, question, p.event)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s\n\n%d requests: %d tokens in, %d of them cached; %d out\n", res.LastMessage, res.Requests, p.in, p.cached, p.out)
	return nil
}

// catalog is the tools as someone else's program would hand them over, a
// service or an MCP server: a name, a description, a schema.
//
//go:embed catalog.json
var catalog []byte

// shopTools is the catalog's tools, each in the namespace of its system,
// all of which may wait: no session needs more than a few.
func shopTools() ([]kcodex.Tool, error) {
	var systems []kcodex.ToolSpec
	if err := json.Unmarshal(catalog, &systems); err != nil {
		return nil, fmt.Errorf("catalog.json: %w", err)
	}
	var ts []kcodex.Tool
	for _, system := range systems {
		for _, spec := range system.Tools {
			name := kcodex.NamespaceTool(system.Name, "", spec).QualifiedNames()[0]
			tool := kcodex.NewTool(spec, func(_ context.Context, args map[string]any) (string, error) { return answer(name, args) })
			ts = append(ts, kcodex.Namespaced(system.Name, system.Description, tool)...)
		}
	}
	return kcodex.Deferred(ts...), nil
}

// answer is what the shop's systems say. There are none behind it: one
// order, and refunds of it.
func answer(name string, args map[string]any) (string, error) {
	if id, ok := args["order_id"]; ok && id != "O-88213" {
		return "", fmt.Errorf("no order %v", id)
	}
	switch name {
	case "orders.get_order":
		return `{"order_id":"O-88213","customer_id":"C-2041","status":"delivered","paid":128.00,"refunded":0,` +
			`"items":[{"sku":"CUP-7","name":"陶瓷杯","quantity":2,"price":35.00},{"sku":"POT-2","name":"茶壶","quantity":1,"price":58.00}]}`, nil
	case "billing.create_refund":
		return fmt.Sprintf(`{"refund_id":"R-7001","order_id":"O-88213","amount":%v,"status":"done"}`, args["amount"]), nil
	}
	return "", fmt.Errorf("%s: this shop is made up, and nobody wrote this part", name)
}

// describe says what the model gets in every request, and what it has to
// look for.
func describe(out io.Writer, agent *kcodex.Agent, name string) error {
	given, err := agent.ToolsFor(name)
	if err != nil {
		return err
	}
	for _, half := range []struct {
		what string
		ts   []kcodex.ToolSpec
	}{{"in every request", given}, {"to look for", agent.DeferredFor(name)}} {
		if len(half.ts) == 0 {
			continue
		}
		b, err := json.Marshal(half.ts)
		if err != nil {
			return err
		}
		n := 0
		for _, t := range half.ts {
			n += len(t.QualifiedNames())
		}
		fmt.Fprintf(out, "%-17s %3d tools, %6d bytes\n", half.what+":", n, len(b))
	}
	return nil
}

// tell prints the descriptions the model gets, and what the conversation says
// of the tools it does not get.
func tell(out io.Writer, agent *kcodex.Agent, name string) error {
	given, err := agent.ToolsFor(name)
	for _, t := range given {
		fmt.Fprintf(out, "\n%s\n\n%s\n", t.Name, t.Description)
	}
	if s := agent.ToolSources(name); s != "" {
		fmt.Fprintf(out, "\n%s\n", s)
	}
	return err
}

// printer prints a turn, and adds up its tokens.
type printer struct {
	w               io.Writer
	in, cached, out int
}

func (p *printer) event(ev kcodex.Event) {
	switch ev := ev.(type) {
	case kcodex.RequestSent:
		fmt.Fprintf(p.w, "\nrequest %d\n", ev.N)
	case kcodex.ReplyReceived:
		if u := ev.Reply.Usage; u != nil {
			p.in, p.cached, p.out = p.in+u.InputTokens, p.cached+u.InputTokensDetails.CachedTokens, p.out+u.OutputTokens
			fmt.Fprintf(p.w, "  %d tokens in, %d of them cached; %d out\n", u.InputTokens, u.InputTokensDetails.CachedTokens, u.OutputTokens)
		}
	case kcodex.ToolStarted:
		in := "  "
		if ev.Parent != "" { // a script's (Lesson 70)
			in = "      "
		}
		fmt.Fprintf(p.w, "%s%s %s\n", in, ev.Call.QualifiedName(), strings.ReplaceAll(ev.Call.CallInput(), "\n", "\n"+in+"  "))
	case kcodex.ToolDone:
		if ev.Parent != "" { // the script reads it, not the model
			return
		}
		fmt.Fprintf(p.w, "  → %s\n", strings.ReplaceAll(ev.Output, "\n", "\n    "))
	}
}
