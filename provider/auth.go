package provider

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// CommandAuth is a provider's [auth] table: a command that prints the
// token to send, as a credential helper does. Codex's fields, defaults
// and words (ModelProviderAuthInfo in protocol/src/config_types.rs).
// Lesson 27.
type CommandAuth struct {
	// Command is the program to run, with no shell: an absolute path, a
	// path with a folder in it, taken from Cwd, or a bare name, looked up
	// in $PATH.
	Command string `toml:"command"`
	// Args are its arguments. They may hold a secret: debug config does
	// not print them.
	Args []string `toml:"args"`
	// TimeoutMS is how long it may take, in milliseconds. nil:
	// DefaultAuthTimeout.
	TimeoutMS *int64 `toml:"timeout_ms"`
	// RefreshIntervalMS is how long a token is used before the command
	// runs again, in milliseconds. nil: DefaultAuthRefreshInterval. 0:
	// only when the server says no to it (a 401).
	RefreshIntervalMS *int64 `toml:"refresh_interval_ms"`
	// Cwd is the folder it runs in. The config makes it absolute: a path
	// written in a file is from the file's folder, and none is the file's
	// folder itself.
	Cwd string `toml:"cwd"`
}

// Codex's defaults for a provider's auth command.
const (
	// DefaultAuthTimeout is how long the command may take.
	DefaultAuthTimeout = 5 * time.Second
	// DefaultAuthRefreshInterval is how long a token is used before the
	// command runs again.
	DefaultAuthRefreshInterval = 5 * time.Minute
)

// Timeout is how long the command may take: TimeoutMS, or
// DefaultAuthTimeout.
func (a CommandAuth) Timeout() time.Duration {
	if a.TimeoutMS == nil {
		return DefaultAuthTimeout
	}
	return time.Duration(*a.TimeoutMS) * time.Millisecond
}

// RefreshInterval is how long a token is used before the command runs
// again: RefreshIntervalMS, or DefaultAuthRefreshInterval; 0 is until a
// 401.
func (a CommandAuth) RefreshInterval() time.Duration {
	if a.RefreshIntervalMS == nil {
		return DefaultAuthRefreshInterval
	}
	return time.Duration(*a.RefreshIntervalMS) * time.Millisecond
}

// CommandToken are the credentials of a provider with an auth command,
// codexapi.Credentials: the command prints the token, and the token is
// kept, to send with each request, until it is older than the refresh
// interval, or the server says no to it. Codex's BearerTokenRefresher
// (login/src/auth/external_bearer.rs) does the same. Lesson 27.
type CommandToken struct {
	auth CommandAuth
	// Now is the clock; nil is time.Now. A test sets it.
	Now func() time.Time

	// lock is held while the command runs, so that the requests that find
	// no token, or an old one, at once wait for one run, and share its
	// token. A channel, so that one who gives up waiting can go.
	lock    chan struct{}
	token   string
	fetched time.Time
}

// NewCommandToken makes the credentials a. The command first runs when a
// request wants a token.
func NewCommandToken(a CommandAuth) *CommandToken {
	return &CommandToken{auth: a, lock: make(chan struct{}, 1)}
}

// Token is the token to send a request with: the one the command printed
// last, unless it is older than the refresh interval; then the command
// runs again, and its token is kept. With interval 0 a token is kept
// until Refresh.
func (c *CommandToken) Token(ctx context.Context) (string, error) {
	if err := c.acquire(ctx); err != nil {
		return "", err
	}
	defer c.release()
	every := c.auth.RefreshInterval()
	if c.token != "" && (every == 0 || c.now().Sub(c.fetched) < every) {
		return c.token, nil
	}
	return c.fetch(ctx)
}

// Refresh is a token to send a request again with, the server having said
// no to rejected, the one it was sent with. If the token kept is another,
// another request got it while this one was on its way, and it is that
// one: the command does not run again. Else the command runs. Codex's
// AuthManager has the same check (refresh_token_if_unchanged).
func (c *CommandToken) Refresh(ctx context.Context, rejected string) (string, error) {
	if err := c.acquire(ctx); err != nil {
		return "", err
	}
	defer c.release()
	if c.token != "" && c.token != rejected {
		return c.token, nil
	}
	return c.fetch(ctx)
}

// fetch runs the command, and keeps its token. A run that fails keeps
// nothing: the next request runs it again.
func (c *CommandToken) fetch(ctx context.Context) (string, error) {
	token, err := RunAuthCommand(ctx, c.auth)
	if err != nil {
		return "", err
	}
	c.token, c.fetched = token, c.now()
	return token, nil
}

func (c *CommandToken) acquire(ctx context.Context) error {
	select {
	case c.lock <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *CommandToken) release() { <-c.lock }

func (c *CommandToken) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// RunAuthCommand runs a's command and returns the token it printed: its
// output, the spaces and line breaks around it trimmed. The command gets
// no input, and has a's timeout to finish. It fails if it cannot start,
// runs out of time, ends with a status other than 0 (the error ends with
// what it wrote to stderr), prints what is not UTF-8, or prints no token.
// The words are Codex's (run_provider_auth_command). A token of more than
// one line fails too: the output is not shown, as it may hold a secret.
func RunAuthCommand(ctx context.Context, a CommandAuth) (string, error) {
	run, cancel := context.WithTimeout(ctx, a.Timeout())
	defer cancel()
	cmd := exec.CommandContext(run, a.program(), a.Args...)
	cmd.Dir = a.Cwd
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A child the command left behind may hold its output open: Run
	// stops waiting for it a second after the command is gone.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err() // the request was stopped, or ran out of time: not the command
	}
	if run.Err() != nil {
		return "", fmt.Errorf("provider auth command `%s` timed out after %d ms", a.Command, a.Timeout().Milliseconds())
	}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		why := ""
		if s := strings.TrimSpace(stderr.String()); s != "" {
			why = ": " + s
		}
		return "", fmt.Errorf("provider auth command `%s` exited with %v%s", a.Command, exit.ProcessState, why)
	case err != nil:
		return "", fmt.Errorf("provider auth command `%s` failed to start: %w", a.Command, err)
	case !utf8.Valid(stdout.Bytes()):
		return "", fmt.Errorf("provider auth command `%s` wrote non-UTF-8 data to stdout", a.Command)
	}
	token := strings.TrimSpace(stdout.String())
	switch {
	case token == "":
		return "", fmt.Errorf("provider auth command `%s` produced an empty token", a.Command)
	case strings.ContainsFunc(token, unicode.IsControl):
		return "", fmt.Errorf("provider auth command `%s` printed more than one line: a token is all it may print", a.Command)
	}
	return token, nil
}

// program is the command to run: an absolute path as it is, a path with a
// folder in it from Cwd, a bare name to look up in $PATH. Codex finds it
// the same way (resolve_provider_auth_program). No Cwd is the working
// directory: the path goes as it is, as Join would make ./x a bare x.
func (a CommandAuth) program() string {
	if filepath.IsAbs(a.Command) || a.Cwd == "" || !strings.ContainsRune(a.Command, filepath.Separator) {
		return a.Command
	}
	return filepath.Join(a.Cwd, a.Command)
}
