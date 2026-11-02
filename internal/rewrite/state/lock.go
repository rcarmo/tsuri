package state

import (
	"context"
	"errors"
	"gitea.local/rcarmo/tsuri/internal/rewrite/dirlock"
	"os"
	"path/filepath"
)

func processLock(ctx context.Context, path string) (func(), error) { return dirlock.Process(ctx, path) }
func (s *Store) durableMkdir(path string) error {
	info, e := os.Stat(path)
	if e == nil {
		if !info.IsDir() {
			return fail(CodeInvalidPlan, "store ancestor is not a directory")
		}
		if path == s.dir {
			return s.syncParent(path)
		}
		return nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return corrupt(e)
	}
	parent := filepath.Dir(path)
	if parent == path {
		return corrupt(e)
	}
	if e = s.durableMkdir(parent); e != nil {
		return e
	}
	if e = os.Mkdir(path, 0700); e == nil {
		rel, _ := filepath.Rel(s.dir, path)
		if e = s.event("directory-created", rel); e != nil {
			return e
		}
	} else if !errors.Is(e, os.ErrExist) {
		return corrupt(e)
	}
	return s.syncParent(path)
}
func (s *Store) syncParent(path string) error {
	f, e := os.Open(filepath.Dir(path))
	if e != nil {
		return corrupt(e)
	}
	e = f.Sync()
	closed := f.Close()
	if e != nil {
		return corrupt(e)
	}
	if closed != nil {
		return corrupt(closed)
	}
	rel, _ := filepath.Rel(s.dir, path)
	return s.event("directory-synced", rel)
}

// WithLock serialises all instances for the resolved directory, then acquires
// its OS advisory lock. The capability expires even when the callback panics.
func (s *Store) WithLock(ctx context.Context, fn func(*Locked) error) error {
	if fn == nil {
		return fail(CodeInvalidPlan, "missing locked operation")
	}
	release, e := processLock(ctx, s.dir)
	if e != nil {
		return e
	}
	defer release()
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = s.durableMkdir(s.dir); e != nil {
		return e
	}
	resolved, e := filepath.EvalSymlinks(s.dir)
	if e != nil || resolved != s.dir {
		return fail(CodeInvalidPlan, "resolved store path changed")
	}
	f, e := os.Open(s.dir)
	if e != nil {
		return corrupt(e)
	}
	defer f.Close()
	unlock, e := directoryLock(ctx, f)
	if e != nil {
		return e
	}
	defer unlock()
	root, e := os.OpenRoot(s.dir)
	if e != nil {
		return corrupt(e)
	}
	defer root.Close()
	dir, e := root.Open(".")
	if e != nil {
		return corrupt(e)
	}
	a, e := dir.Stat()
	_ = dir.Close()
	if e != nil {
		return corrupt(e)
	}
	b, e := f.Stat()
	if e != nil {
		return corrupt(e)
	}
	if !os.SameFile(a, b) {
		return fail(CodeInvalidPlan, "locked directory changed")
	}
	tx := &Locked{store: s, ctx: ctx, root: root}
	tx.active.Store(true)
	defer tx.active.Store(false)
	if e = tx.Settle(); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	return fn(tx)
}
