package kcodex_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// commentary matches the commentary that says text.
func commentary(text string) func(kcodex.Event) bool {
	return func(ev kcodex.Event) bool {
		it, ok := ev.(kcodex.ItemReceived)
		return ok && len(it.Item.Content) > 0 && strings.Contains(it.Item.Content[0].Text, text)
	}
}

// TestRefreshNextTurn: instant_interrupt is turned off while a turn runs.
// The turn keeps what it started with: input steered into it cuts the
// reply short (Preempted), and the gate that holds the reply never opens.
// The next turn starts with it off: input steered in waits for the reply,
// and no request goes out until the gate opens. Lesson 21.
func TestRefreshNextTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g1, g2 := modeltest.NewGate(), modeltest.NewGate()
		h := kcodextest.New(t, kcodextest.Engine,
			modeltest.Items(modeltest.Message("commentary", "我先写个提纲……")).Hold(2, g1),
			modeltest.Answer("好，只写一句。"),
			modeltest.Items(modeltest.Message("commentary", "第二篇也先写提纲……")).Hold(2, g2),
			modeltest.Answer("好，一句。"))
		defer g1.Open() // so that nothing is left waiting at it

		turn := h.Start(context.Background(), "写一篇长文。")
		g1.Wait(t)
		h.WaitFor("the first commentary", commentary("我先写个提纲"))
		off := func() (map[string]bool, error) { return map[string]bool{"instant_interrupt": false}, nil }
		if err := h.Session.Refresh(off); err != nil {
			t.Fatal(err)
		}
		if err := h.Steer("只要一句。"); err != nil {
			t.Fatal(err)
		}
		if r, err := turn.Wait(); err != nil || r.LastMessage != "好，只写一句。" {
			t.Fatalf("the first turn: %+v, %v", r, err)
		}
		h.WaitFor("the first turn cut short", func(ev kcodex.Event) bool { _, ok := ev.(kcodex.Preempted); return ok })

		turn = h.Start(context.Background(), "再写一篇。")
		g2.Wait(t)
		h.WaitFor("the second commentary", commentary("第二篇"))
		if err := h.Steer("一句就够。"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // all else is waiting: for the gate, or for the reply
		if n := len(h.Prompts()); n != 3 {
			t.Fatalf("%d requests before the reply is done, want 3: the second turn cut it short", n)
		}
		g2.Open()
		if r, err := turn.Wait(); err != nil || r.LastMessage != "好，一句。" || len(h.Prompts()) != 4 {
			t.Fatalf("the second turn: %+v, %v, %d requests", r, err, len(h.Prompts()))
		}
	})
}
