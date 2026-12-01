package session

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 14: a turn's buffer says when input comes in.

// waiting says whether a value waits on arrived, taking it if one does.
func waiting(p *pendingInput) bool {
	select {
	case <-p.arrived:
		return true
	default:
		return false
	}
}

// TestPendingInputArrived: put sends one value on arrived, however many
// items it puts in; take takes the value back with the items, so a value
// waits only while items do. Once the buffer is closed, nothing goes in,
// and no value either.
func TestPendingInputArrived(t *testing.T) {
	p := newPendingInput()
	if waiting(p) {
		t.Fatal("a value waits on an empty buffer")
	}
	p.put(codexapi.UserMessage("只要测试文件。"))
	p.put(codexapi.UserMessage("按名字排。"))
	if !waiting(p) {
		t.Fatal("no value after put")
	}
	if waiting(p) {
		t.Fatal("two values for two puts: one says all")
	}

	p.put(codexapi.UserMessage("再加一个。"))
	if got := len(p.take()); got != 3 {
		t.Fatalf("take = %d items, want 3", got)
	}
	if waiting(p) {
		t.Fatal("a value outlives the items take took: the next request would be cut short for them")
	}

	if !p.finish() {
		t.Fatal("finish on an empty buffer = false")
	}
	if p.put(codexapi.UserMessage("太晚了。")) || waiting(p) {
		t.Fatal("put into a closed buffer")
	}
}
