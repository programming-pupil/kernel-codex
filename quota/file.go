package quota

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// The limits are the account's, and so is the file they are kept in: not the
// session's. kcodex exec sends its requests, prints, and is gone; whoever asks
// for the limits next, or runs exec again, starts from what the last one heard.
// Codex writes them into each session's rollout, and reads them back from
// none.

// File is the file's name, in the kcodex home.
const File = "limits.json"

const (
	// forget is how long an account nobody uses stays in the file.
	forget = 30 * 24 * time.Hour
	// patience is how long a reply waits for another process to be done with
	// the file. Past that it goes on without: the file is a help, the reply
	// is the work.
	patience = 200 * time.Millisecond
)

// accounts is what the file holds: for each account its Board, under a digest
// of where its requests go and what key they carry. No key is in it, nor the
// name of anybody.
type accounts map[string]Board

// file is one account's place in the file.
type file struct{ path, account string }

// read is the whole file. One that is not there has nothing in it, and so has
// one that is damaged: what was in it is said again soon.
func (f *file) read() (accounts, error) {
	b, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return accounts{}, nil
	}
	if err != nil {
		return nil, err
	}
	var all accounts
	if json.Unmarshal(b, &all) != nil || all == nil {
		return accounts{}, nil
	}
	return all, nil
}

// update has change make the account's Board another one, with no other process
// between reading and writing. Whoever only reads needs no lock: the new file
// takes the old one's place in one go.
func (f *file) update(change func(Board) Board, now time.Time) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(f.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // and the lock goes with it
	if err := tryLock(lock, patience); err != nil {
		return err
	}
	all, err := f.read()
	if err != nil {
		return err
	}
	all[f.account] = change(all[f.account])
	maps.DeleteFunc(all, func(_ string, b Board) bool {
		for _, g := range b.Groups {
			if now.Sub(g.Heard()) < forget {
				return false
			}
		}
		return true
	})
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), File+".*") // 0600
	if err != nil {
		return err
	}
	_, err = tmp.Write(append(b, '\n'))
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), f.path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
