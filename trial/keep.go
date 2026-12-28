package trial

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// Kept is a trial with its replies in a directory, one file each, written
// the moment it comes: what was paid for is there after a Ctrl+C, and may be
// judged again by another rule for nothing. plan.json beside them says which
// trial they belong to.
type Kept struct {
	dir     string
	t       *Trial
	reqs    []Request
	plan    plan
	replies map[string]*codexapi.Response // by Request's name
	// Rejudged: the rules for good and bad are not those the replies were
	// first sent for.
	Rejudged bool
}

// plan is plan.json: what is sent, how often, and how it is judged, as
// digests.
type plan struct {
	Requests string `json:"requests"`
	Judges   string `json:"judges"`
}

// Open finds the replies in dir to reqs, t's. Nothing is written. It is an
// error if they are another trial's, or this one's before it was changed: to
// add runs once the first are in, because it "almost" worked, is to toss
// until the coin comes up right.
func (t *Trial) Open(dir string, reqs []Request) (*Kept, error) {
	k := &Kept{dir: dir, t: t, reqs: reqs, replies: map[string]*codexapi.Response{}}
	sent, judged := sha256.New(), sha256.New()
	for _, r := range reqs {
		body, err := Body(r.Prompt)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(sent, "%s %d %s\n", t.name(r), len(b), b)
	}
	for _, task := range t.Tasks {
		for _, c := range []Check{task.Judge.Good, task.Judge.Bad} {
			fmt.Fprintf(judged, "%q %q %q %q\n", c.Calls, c.NoCalls, c.Says, c.NoSays)
		}
	}
	k.plan = plan{fmt.Sprintf("%x", sent.Sum(nil)), fmt.Sprintf("%x", judged.Sum(nil))}

	b, err := os.ReadFile(k.path("plan"))
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	var was plan
	if err := json.Unmarshal(b, &was); err != nil {
		return nil, fmt.Errorf("%s: %w", k.path("plan"), err)
	}
	if was.Requests != k.plan.Requests {
		return nil, fmt.Errorf("%s has the replies to another trial: the words, the tasks, the model or the number of runs were others. A changed trial starts over, in another directory", dir)
	}
	k.Rejudged = was.Judges != k.plan.Judges
	for _, r := range reqs {
		reply, err := readReply(k.path(t.name(r)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		k.replies[t.name(r)] = reply
	}
	return k, nil
}

func (k *Kept) path(name string) string { return filepath.Join(k.dir, name+".json") }

// Body is what p is on its way to the server.
func Body(p model.Prompt) (codexapi.ResponsesRequest, error) {
	var d model.Draft
	if _, err := d.Stream(context.Background(), p); err != nil {
		return codexapi.ResponsesRequest{}, err
	}
	return d.Requests()[0], nil
}

// Missing are the requests with no reply yet, in the order to send them.
func (k *Kept) Missing() []Request {
	var out []Request
	for _, r := range k.reqs {
		if k.replies[k.t.name(r)] == nil {
			out = append(out, r)
		}
	}
	return out
}

// start writes plan.json, unless it is there.
func (k *Kept) start() error {
	if err := os.MkdirAll(k.dir, 0o777); err != nil {
		return err
	}
	if _, err := os.Stat(k.path("plan")); err == nil {
		return nil
	}
	return writeJSON(k.path("plan"), k.plan)
}

// WriteRequests writes what is sent, once for each task and version, in
// door-a.request.json, for whoever sends it some other way, with curl, say.
// The replies go beside them, door-a-01.json and so on.
func (k *Kept) WriteRequests() error {
	if err := k.start(); err != nil {
		return err
	}
	for _, r := range k.reqs {
		if r.Run > 1 {
			continue
		}
		body, err := Body(r.Prompt)
		if err != nil {
			return err
		}
		if err := writeJSON(k.path(k.t.Tasks[r.Task].Name+"-"+r.Version+".request"), body); err != nil {
			return err
		}
	}
	return nil
}

// writeJSON writes v to path: all of it, or nothing, if kcodex is killed
// halfway.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", append(b, '\n'), 0o666); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
