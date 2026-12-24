// Command night has a model watch a deployment through a whole night, in a
// minute: the night is played on a clock of the program's own. Lesson 68
// adds it.
//
// The model asks how far the deployment is, sleeps, and asks again. Its
// clock is kcodex.Config.Clock: a sleep of six hours moves it on by six
// hours and takes no time, and the deployment goes by it too. This is how
// to see whether a model waits as it should, without waiting as long. What
// the model itself takes to answer does not count: the clock stands still
// meanwhile.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/night
//
// Codex has the same seam, clock_source = "external": its host then tells
// the time, and says when a sleep is over.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const (
	instructions = "你替用户盯着一次部署。用 deploy_status 看进度，没好就睡一会儿再看，别睡过头，也别一分钟看好几次。好了或者出错了，用一句话告诉用户：几点好的，盯了多久。"
	question     = "部署开始了，盯着它，好了告诉我。"
)

// start is when the night begins.
var start = time.Date(2027, 3, 2, 22, 0, 0, 0, time.UTC)

// stages are how far the deployment is, by the time since start.
var stages = []struct {
	from   time.Duration
	status string
}{
	{0, "building the images"},
	{35 * time.Minute, "canary: 5% of the servers, watched until 04:00"},
	{6 * time.Hour, "rolling out: 60% of the servers"},
	{6*time.Hour + 40*time.Minute, "done: 100% of the servers, no errors"},
}

// night is a clock on which a sleep takes no time. It writes down what
// happens on it as it happens: the events of the turn come a moment later,
// and a moment is enough for hours to have gone by here.
type night struct {
	mu  sync.Mutex
	at  time.Time
	out io.Writer
}

// say writes a line with the time. n.mu is held.
func (n *night) say(format string, args ...any) {
	fmt.Fprintf(n.out, "%s  %s\n", n.at.Format("01-02 15:04"), fmt.Sprintf(format, args...))
}

// Now is the time of the night.
func (n *night) Now() (time.Time, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.at, nil
}

// Sleep moves the night on by d.
func (n *night) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.say("the model sleeps for %s", d)
	n.at = n.at.Add(d)
	return nil
}

// deployStatus is the tool that says how far the deployment is.
func (n *night) deployStatus() kcodex.Tool {
	return kcodex.NewTool(kcodex.ToolSpec{
		Type: "function", Name: "deploy_status", Strict: true,
		Description: "How far the deployment is, now.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`),
	}, func(context.Context, struct{}) (string, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		status := ""
		for _, s := range stages {
			if n.at.Sub(start) >= s.from {
				status = s.status
			}
		}
		n.say("the model looks: %s", status)
		return status, nil
	})
}

func main() {
	name := flag.String("m", "gpt-6-luna", "model")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "night: OPENAI_API_KEY is not set")
		os.Exit(2)
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name}
	os.Exit(run(context.Background(), cfg, os.Stdout))
}

// run is main without the environment, so a test can give it a fake model.
func run(ctx context.Context, cfg kcodex.Config, out io.Writer) int {
	n := &night{at: start, out: out}
	cfg.Instructions, cfg.Clock, cfg.TimeReminder = instructions, n, kcodex.DefaultTimeReminder
	cfg.Tools = []kcodex.Tool{n.deployStatus(), kcodex.Sleep()}
	agent, err := kcodex.New(cfg)
	if err != nil {
		fmt.Fprintln(out, "night:", err)
		return 1
	}
	s := agent.Start(ctx)
	defer s.Close()
	n.say("you: %s", question) // nothing runs yet
	began := time.Now()
	res, err := s.Run(ctx, question, nil)
	if err != nil {
		fmt.Fprintln(out, "night:", err)
		return 1
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.say("the model: %s", res.LastMessage)
	fmt.Fprintf(out, "\n%s of the night, %d requests, %s of yours\n", n.at.Sub(start), res.Requests, time.Since(began).Round(100*time.Millisecond))
	return 0
}
