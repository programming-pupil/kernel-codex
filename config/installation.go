package config

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/ids"
)

// InstallationIDFile is the file in the kcodex home that names this
// installation: a UUID, made the first time kcodex needs it, and the same
// for every session after. Codex keeps its own in CODEX_HOME/installation_id
// (runtime-agent-instance/src/installation_id.rs). Lesson 30.
const InstallationIDFile = "installation_id"

// InstallationID is the id of the installation whose home is home: the
// UUID in its InstallationIDFile, or a new one, written there, if the file
// is missing or holds no UUID. Two kcodex starting at once get the same
// one: the file is read under a shared lock, and made under an exclusive
// one, read again first, as Codex does. The file is 0644: an id, no
// secret.
func InstallationID(home string) (string, error) {
	if err := os.MkdirAll(home, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(home, InstallationIDFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := lockFile(f, false); err != nil {
		return "", fmt.Errorf("lock %s: %w", path, err)
	}
	id, err := readID(f)
	if err != nil || id != "" {
		return id, err
	}
	// None yet: another kcodex may be writing one. Wait for it under the
	// exclusive lock, and read again before writing ours.
	if err := lockFile(f, true); err != nil {
		return "", fmt.Errorf("lock %s: %w", path, err)
	}
	if id, err := readID(f); err != nil || id != "" {
		return id, err
	}
	id = ids.NewV4()
	if err := f.Truncate(0); err != nil {
		return "", err
	}
	if _, err := f.WriteAt([]byte(id), 0); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Chmod(0o644); err != nil { // as Codex: whatever the umask made it
		return "", err
	}
	return id, nil
}

// readID is the UUID f holds, lower-case, or "" if it holds none.
func readID(f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(f, 1<<10))
	if err != nil {
		return "", err
	}
	if s := strings.TrimSpace(string(b)); ids.Valid(s) {
		return strings.ToLower(s), nil
	}
	return "", nil
}
