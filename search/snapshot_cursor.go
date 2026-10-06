package search

import (
	"context"
	"fmt"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

type snapshotMode uint8

const (
	snapshotOpen snapshotMode = iota
	snapshotManifest
	snapshotRefresh
)

type snapshotState struct {
	live     bool
	borrowed *requestState
}
type metadataNeed struct {
	Token uint64
	Path  string
	Limit int64
	owner *snapshotState
}
type snapshotStep struct {
	Need *metadataNeed
	Done bool
}

// snapshotCursor stages metadata without modifying the pinned generation.
// Callers must not mutate exposed manifest or head metadata while it is active.
type snapshotCursor struct {
	e                                 *Engine
	owner                             *snapshotState
	mode                              snapshotMode
	baseHead                          format.Head
	baseManifest                      *format.Manifest
	baseRequest                       *requestState
	baseDataOwner                     *dataState
	parentDataOwner                   *dataState
	baseOpened                        time.Time
	head                              format.Head
	manifest                          *format.Manifest
	now                               time.Time
	started, headReady, waiting, done bool
	need                              metadataNeed
	path                              string
	terminal                          error
}

func (e *Engine) invalidateSnapshot() {
	if e.activeSnapshot != nil {
		e.activeSnapshot.live = false
		e.activeSnapshot = nil
	}
}

func newSnapshotCursor(e *Engine, mode snapshotMode, ref format.FileRef) *snapshotCursor {
	e.invalidateSnapshot()
	s := &snapshotState{live: true, borrowed: e.request}
	e.activeSnapshot = s
	c := &snapshotCursor{e: e, owner: s, mode: mode, baseHead: e.head,
		baseManifest: e.manifest, baseRequest: e.request, baseDataOwner: e.dataOwner, baseOpened: e.opened, path: "head.json"}
	if mode == snapshotManifest {
		c.head = format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref}
		c.headReady = true
		c.path = ref.Path
	}
	return c
}

func (c *snapshotCursor) close() {
	c.owner.live = false
	if c.e.activeSnapshot == c.owner {
		c.e.activeSnapshot = nil
	}
	c.owner.borrowed = nil
	c.baseHead = format.Head{}
	c.baseManifest = nil
	c.baseRequest = nil
	c.baseDataOwner = nil
	c.parentDataOwner = nil
	c.head = format.Head{}
	c.manifest = nil
	c.need = metadataNeed{}
	c.waiting = false
	c.done = true
	c.e.reapAbandoned()
}

func (c *snapshotCursor) fail(err error) (snapshotStep, error) {
	c.close()
	c.terminal = err
	c.e.reapAbandoned()
	return snapshotStep{}, err
}

func (c *snapshotCursor) live() bool {
	return c.owner.live && c.e.activeSnapshot == c.owner &&
		(c.parentDataOwner == nil || (c.parentDataOwner.live && c.e.dataOwner == c.parentDataOwner)) && c.e.head == c.baseHead &&
		c.e.manifest == c.baseManifest && c.e.request == c.baseRequest &&
		(c.e.dataOwner == c.baseDataOwner || (c.e.dataOwner == nil && c.baseDataOwner != nil && !c.baseDataOwner.live)) && c.e.opened == c.baseOpened
}

func (c *snapshotCursor) issue(path string, limit int64) (snapshotStep, error) {
	c.path = path
	if c.e.nextMetadataToken == ^uint64(0) {
		return c.fail(inconsistent(path, "metadata token exhausted"))
	}
	c.e.nextMetadataToken++
	c.need = metadataNeed{Token: c.e.nextMetadataToken, Path: path, Limit: limit, owner: c.owner}
	c.waiting = true
	n := c.need
	return snapshotStep{Need: &n}, nil
}

func (c *snapshotCursor) next(ctx context.Context) (snapshotStep, error) {
	return c.advance(ctx, true)
}

// Native metadata loading preserves fetcher-driven cancellation. Host-driven
// advances check cancellation before consuming or committing staged metadata.
func (c *snapshotCursor) advance(ctx context.Context, checkCancellation bool) (snapshotStep, error) {
	if c.terminal != nil {
		return snapshotStep{}, c.terminal
	}
	if c.done {
		return snapshotStep{Done: true}, nil
	}
	if !c.live() {
		return c.fail(inconsistent(c.path, "snapshot operation replaced"))
	}
	if checkCancellation {
		if err := ctx.Err(); err != nil {
			return c.fail(wrap(c.path, err))
		}
	}
	if !c.live() {
		return c.fail(inconsistent(c.path, "snapshot operation replaced"))
	}
	if c.waiting {
		n := c.need
		return snapshotStep{Need: &n}, nil
	}
	if !c.started {
		c.started = true
		if c.mode == snapshotRefresh {
			if c.e.opt.SnapshotLifetime <= 0 {
				c.close()
				return snapshotStep{Done: true}, nil
			}
			c.now = c.e.now()
			if !c.live() {
				return c.fail(inconsistent(c.path, "snapshot operation replaced"))
			}
			if c.now.Sub(c.e.opened) < c.e.opt.SnapshotLifetime {
				c.close()
				return snapshotStep{Done: true}, nil
			}
		}
	}
	if !c.headReady {
		return c.issue("head.json", format.MaxHeadSize)
	}
	if c.manifest == nil {
		if c.mode == snapshotRefresh && c.head.Manifest == c.baseHead.Manifest {
			c.manifest = c.baseManifest
		} else {
			return c.issue(c.head.Manifest.Path, format.MaxManifestSize)
		}
	}
	if c.mode != snapshotManifest {
		if err := format.CheckHeadClient(c.head, c.manifest); err != nil {
			return c.fail(wrap("head.json", err))
		}
	}
	if !c.live() {
		return c.fail(inconsistent(c.path, "snapshot operation replaced"))
	}
	if checkCancellation {
		if err := ctx.Err(); err != nil {
			return c.fail(wrap(c.path, err))
		}
	}
	if !c.live() {
		return c.fail(inconsistent(c.path, "snapshot operation replaced"))
	}
	// No callbacks or failing checks after this point. Release ownership before
	// resetCache invalidates other metadata work and clears the prior request.
	head, manifest, now := c.head, c.manifest, c.now
	changed := c.mode != snapshotRefresh || head.Manifest != c.baseHead.Manifest
	c.close()
	if changed {
		c.e.manifest = manifest
		c.e.resetCache()
	}
	c.e.markTransition()
	c.e.head = head
	if c.mode == snapshotRefresh {
		c.e.opened = now
	}
	c.e.reapAbandoned()
	return snapshotStep{Done: true}, nil
}

func (c *snapshotCursor) supply(ctx context.Context, n metadataNeed, b []byte, fetchErr error) error {
	return c.accept(ctx, n, b, fetchErr, true)
}

func (c *snapshotCursor) accept(ctx context.Context, n metadataNeed, b []byte, fetchErr error, checkCancellation bool) error {
	if c.terminal != nil {
		return c.terminal
	}
	fail := func(err error) error { _, out := c.fail(err); return out }
	if c.done || !c.live() {
		return fail(inconsistent(c.path, "snapshot operation replaced or ended"))
	}
	if checkCancellation {
		if err := ctx.Err(); err != nil {
			return fail(wrap(c.path, err))
		}
	}
	if !c.live() {
		return fail(inconsistent(c.path, "snapshot operation replaced"))
	}
	if !c.waiting || n != c.need {
		return fail(inconsistent(c.path, "unexpected metadata supply"))
	}
	c.waiting = false
	c.need = metadataNeed{}
	if fetchErr != nil {
		return fail(wrap(c.path, fetchErr))
	}
	if !c.headReady {
		head, err := format.DecodeHead(b)
		if err != nil {
			return fail(wrap(c.path, err))
		}
		c.head, c.headReady = head, true
		return nil
	}
	m, err := decodeReaderManifest(c.head.Manifest, b)
	if err != nil {
		return fail(err)
	}
	c.manifest = m
	return nil
}

func decodeReaderManifest(ref format.FileRef, b []byte) (*format.Manifest, error) {
	m, err := format.DecodeManifest(ref, b)
	if err != nil {
		return nil, wrap(ref.Path, err)
	}
	if m.Schema == format.FieldManifestSchema {
		return nil, &Error{Path: ref.Path, Code: format.CodeUnsupportedSchema, Err: fmt.Errorf("field-aware query reader is not implemented")}
	}
	if m.Analyser != analysis.AnalyserVersion {
		return nil, &Error{Path: ref.Path, Code: format.CodeAnalyser, Err: fmt.Errorf("analyser %s, reader %s", m.Analyser, analysis.AnalyserVersion)}
	}
	if m.Ranking != index.RankingVersion {
		return nil, &Error{Path: ref.Path, Code: CodeIncompatibleRanking, Err: fmt.Errorf("ranking %s, reader %s", m.Ranking, index.RankingVersion)}
	}
	return m, nil
}

func (c *snapshotCursor) run(ctx context.Context) error {
	defer c.close()
	for {
		step, err := c.advance(ctx, false)
		if err != nil {
			return err
		}
		if step.Done {
			return nil
		}
		n := *step.Need
		b, fetchErr := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err := c.accept(ctx, n, b, fetchErr, false); err != nil {
			return err
		}
	}
}
