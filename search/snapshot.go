package search

import (
	"context"
	"fmt"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// CodeStaleResult reports a result of a generation the reader no longer
// pins (TSURI-008.7).
const CodeStaleResult format.Code = "stale_result"

// Options configures a reader.
type Options struct {
	// CacheBytes bounds accounted retained and pending decoded objects together.
	// Zero uses DefaultCacheBytes; a negative value disables retention.
	// Query references, verification maps and decoder working memory can outlive
	// eviction and are outside this bound.
	CacheBytes int64
	// SnapshotLifetime is how long a pinned generation is used before the
	// head is read again; zero never expires.
	SnapshotLifetime time.Duration
	// Now returns the current time; nil uses the system clock.
	Now func() time.Time
}

// OpenWith opens the generation the head names with options
// (TSURI-008.7).
func OpenWith(ctx context.Context, f Fetcher, opt Options) (*Engine, error) {
	e, err := Open(ctx, f)
	if err != nil {
		return nil, err
	}
	e.opt = opt
	e.resetCache()
	e.opened = e.now()
	return e, nil
}

func (e *Engine) now() time.Time {
	if e.opt.Now != nil {
		return e.opt.Now()
	}
	return time.Now()
}

// refresh reads the head again once the pinned snapshot has expired and
// pins the generation it names. On failure the engine stays expired.
func (e *Engine) refresh(ctx context.Context) error {
	if e.opt.SnapshotLifetime <= 0 {
		return nil
	}
	now := e.now()
	if now.Sub(e.opened) < e.opt.SnapshotLifetime {
		return nil
	}
	head, err := readHead(ctx, e.fetcher)
	if err != nil {
		return err
	}
	if head.Manifest != e.head.Manifest {
		n, err := OpenManifest(ctx, e.fetcher, head.Manifest)
		if err != nil {
			return err
		}
		if err := format.CheckHeadClient(head, n.manifest); err != nil {
			return wrap("head.json", err)
		}
		e.manifest = n.manifest
		e.resetCache()
	} else if err := format.CheckHeadClient(head, e.manifest); err != nil {
		return wrap("head.json", err)
	}
	e.head = head
	e.opened = now
	return nil
}

// current fails when r belongs to a generation the engine no longer pins.
func (e *Engine) current(r Result) error {
	if r.generation != e.head.Manifest.Digest {
		return &Error{Path: r.fragment.Path(), Code: CodeStaleResult, Err: fmt.Errorf("result of generation %s, reader pins %s", r.generation, e.head.Manifest.Digest)}
	}
	return nil
}
