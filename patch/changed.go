package patch

import "github.com/programming-pupil/kernel-codex/diff"

// Lesson 57: what a patch changed on disk, for whoever adds up what a turn
// did.

// Change is what became of one file. A file that was moved is two of them:
// the new one, whose From says where it came from, and the old one, gone.
type Change struct {
	Path string // where the file really is, links followed
	From string // the file it was moved from; "": it was not moved
	// Was and Is are the file before and after; nil: there is none.
	Was, Is *diff.Version
}

// Changed is what Apply changed, in the order it did: all the plan says,
// or, if it failed, what it got done till then. Codex's is AppliedPatchDelta
// (apply-patch/src/lib.rs).
//
// A write that fails may leave anything behind. Codex says so (the delta is
// not exact) and drops the turn's diff, all of it. Here few can: a new file
// takes its place in one step. For the rest, halfDone looks what is there.
func (pl *Plan) Changed() []Change { return pl.changed }

// changed is what c did to the files, once commit is through with it; done
// says that it went well.
func (c change) changed(done bool) []Change {
	if !done {
		return c.halfDone()
	}
	switch {
	case c.write == nil:
		return []Change{{Path: c.remove.path, Was: c.was}}
	case c.rename != nil:
		return []Change{{Path: c.rename.path, From: c.write.path, Is: c.is(c.rename.path)}, {Path: c.write.path, Was: c.was}}
	case c.remove != nil:
		return []Change{{Path: c.write.path, From: c.remove.path, Was: c.over, Is: c.is(c.write.path)}, {Path: c.remove.path, Was: c.was}}
	}
	return []Change{{Path: c.write.path, Was: c.was, Is: c.is(c.write.path)}}
}

// is is the new file, now at path: its text is the plan's, its mode what
// the disk made of it.
func (c change) is(path string) *diff.Version {
	v := diff.TextOf(c.text, 0)
	if t, err := locate("", path, false); err == nil && t.info != nil {
		v.Mode = t.info.Mode()
	}
	return v
}

// halfDone is what c did before it failed, read off the disk: it may have
// written the new file and not removed the old one, or emptied a file it
// could not fill.
func (c change) halfDone() []Change {
	if c.write == nil {
		return nil // a file that could not be removed is there
	}
	was := c.was
	if c.remove != nil {
		was = c.over
	}
	is, _ := diff.Read(c.write.path) // unreadable: a version that says so
	if diff.Same(was, is) {
		return nil
	}
	return []Change{{Path: c.write.path, Was: was, Is: is}}
}

// version is the file t is, for the diff. One that cannot be read may be
// removed or replaced all the same: the diff will only say that it was
// there.
func version(t *target) *diff.Version {
	v, _ := diff.Read(t.path)
	return v
}
