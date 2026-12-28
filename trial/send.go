package trial

import (
	"context"
	"fmt"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// maxTries is how many times one request goes out before the trial stops.
const maxTries = 4

// Send sends the requests that have no reply, one after the other, and keeps
// each reply as it comes. most is how many may go out in all, those sent
// again included: if it is not enough for what is missing, none does.
//
// A request that failed is no bad reply: the model did not get to answer.
// One that may work the next time goes again after wait; else Send stops
// there, and what came stays. told, if not nil, hears of each: err is nil, or
// why there is no reply. Between two tries the other version does not get a
// turn: the two stay side by side.
func (k *Kept) Send(ctx context.Context, m model.Model, most int, wait func(try int) time.Duration, told func(r Request, err error)) error {
	missing := k.Missing()
	if len(missing) == 0 {
		return nil
	}
	if len(missing) > most {
		return fmt.Errorf("%d requests are still to go out, and only %d may: none did", len(missing), most)
	}
	if err := k.start(); err != nil {
		return err
	}
	for _, r := range missing {
		for try := 1; ; try++ {
			if most == 0 {
				return fmt.Errorf("%s: as many requests went out as may, some of them again", k.t.name(r))
			}
			most--
			reply, err := reply(ctx, m, r.Prompt)
			if err == nil {
				err = k.keep(r, reply)
			}
			if told != nil {
				told(r, err)
			}
			if err == nil {
				break
			}
			again := model.Classify(err)
			if again.Retry != model.Again || try == maxTries {
				return fmt.Errorf("%s: %w", k.t.name(r), err)
			}
			d := wait(try)
			if !again.At.IsZero() {
				d = time.Until(again.At)
			}
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return nil
}

func reply(ctx context.Context, m model.Model, p model.Prompt) (*codexapi.Response, error) {
	s, err := m.Stream(ctx, p)
	if err != nil {
		return nil, err
	}
	return model.Collect(s)
}

func (k *Kept) keep(r Request, reply *codexapi.Response) error {
	if err := writeJSON(k.path(k.t.name(r)), reply); err != nil {
		return fmt.Errorf("the reply came, and could not be kept: %w", err)
	}
	k.replies[k.t.name(r)] = reply
	return nil
}
