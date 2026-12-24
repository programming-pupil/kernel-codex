//go:build unix

package tools_test

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestViewImagePipe: a named pipe nobody writes to is refused, not
// waited for. Lesson 59.
func TestViewImagePipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.png"), 0o600); err != nil {
		t.Skip(err)
	}
	ctx := tools.WithTurn(t.Context(), tools.Turn{Cwd: dir, Images: images.High})
	got := make(chan codexapi.Result, 1)
	go func() {
		out, _ := tools.MustRegistry(tools.ViewImage(nil)).RunOutput(ctx, call("view_image", `{"path":"pipe.png"}`))
		got <- out
	}()
	select {
	case out := <-got:
		if want := "error: image path `" + filepath.Join(dir, "pipe.png") + "` is not a file"; out.Text != want {
			t.Errorf("%q, want %q", out.Text, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("view_image waits for the pipe")
	}
}
