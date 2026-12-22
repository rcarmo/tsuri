// Package search reads a public generation through bounded staged loaders.
package search

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

const CodeFetch format.Code = "fetch"
const CodeInconsistent format.Code = "inconsistent"

type Error struct {
	Path string
	Code format.Code
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("tsuri search: %s: %s: %v", e.Path, e.Code, e.Err) }
func (e *Error) Unwrap() error { return e.Err }
func CodeOf(err error) format.Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return format.CodeOf(err)
}
func wrap(path string, err error) error {
	code := CodeOf(err)
	if code == "" {
		code = CodeFetch
	}
	return &Error{Path: path, Code: code, Err: err}
}
func failure(path string, code format.Code, message string) error {
	return &Error{Path: path, Code: code, Err: errors.New(message)}
}

// Fetcher must read at most limit+1 bytes and reject an oversized response.
type Fetcher interface {
	Fetch(context.Context, string, int64) ([]byte, error)
}
type Options struct {
	// Zero uses DefaultCacheBytes; a negative value disables object retention.
	CacheBytes       int64
	SnapshotLifetime time.Duration
	Now              func() time.Time
}

// Engine is single-owner; callbacks may replace a suspended metadata operation.
type Engine struct {
	fetcher        Fetcher
	options        Options
	head           format.Head
	manifest       *format.Manifest
	opened         time.Time
	active         *SnapshotCursor
	nextToken      uint64
	request        *objectRequest
	query          *QueryCursor
	data           *DataCursor
	dataBatch      *DataBatchCursor
	cache          map[format.Digest]*cached
	cacheBytes     int64
	oldest, newest *cached
}

// Need identifies one bounded response. Tokens are never reused by an engine.
type Need struct {
	Token uint64
	Path  string
	Limit int64
	owner any
}
type SnapshotStep struct {
	Need *Need
	Done bool
}
type SnapshotCursor struct {
	e                      *Engine
	refresh                bool
	head                   *format.Head
	manifest               *format.Manifest
	sampled                time.Time
	started, waiting, done bool
	need                   Need
	terminal               error
	baseRequest            *objectRequest
}

func BeginOpen(f Fetcher, o Options) (*Engine, *SnapshotCursor, error) {
	if f == nil || o.SnapshotLifetime < 0 {
		return nil, nil, failure("head.json", format.CodeInvalid, "fetcher and non-negative lifetime required")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	e := &Engine{fetcher: f, options: o}
	return e, e.start(false), nil
}
func (e *Engine) start(refresh bool) *SnapshotCursor {
	if e.active != nil {
		e.active.Close()
	}
	c := &SnapshotCursor{e: e, refresh: refresh, baseRequest: e.request}
	e.active = c
	return c
}
func (e *Engine) BeginRefresh() *SnapshotCursor {
	if e.dataBatch != nil {
		e.dataBatch.Close()
	}
	if e.data != nil {
		e.data.Close()
	}
	if e.query != nil {
		e.query.Close()
	}
	return e.start(true)
}
func (e *Engine) Generation() format.Digest { return e.head.Manifest.Digest }

// Profiles returns the opened generation's ordered profile names in owned storage.
func (e *Engine) Profiles() []string {
	out := []string{}
	if e.manifest != nil {
		for _, profile := range e.manifest.Profiles {
			out = append(out, profile.Name)
		}
	}
	return out
}

func Open(ctx context.Context, f Fetcher) (*Engine, error) { return OpenWith(ctx, f, Options{}) }
func OpenWith(ctx context.Context, f Fetcher, o Options) (*Engine, error) {
	e, c, err := BeginOpen(f, o)
	if err != nil {
		return nil, err
	}
	if err = c.run(ctx); err != nil {
		return nil, err
	}
	return e, nil
}
func OpenManifest(ctx context.Context, f Fetcher, ref format.FileRef) (*Engine, error) {
	e, c, err := BeginOpen(f, Options{})
	if err != nil {
		return nil, err
	}
	h := format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref}
	if _, err = format.EncodeHead(h); err != nil {
		c.Close()
		return nil, wrap(ref.Path, err)
	}
	c.head = &h
	if err = c.run(ctx); err != nil {
		return nil, err
	}
	return e, nil
}
func (e *Engine) Refresh(ctx context.Context) error { return e.BeginRefresh().run(ctx) }

func (c *SnapshotCursor) Close() {
	if !c.done {
		c.terminal = failure(c.path(), CodeInconsistent, "metadata operation closed or replaced")
	}
	c.release()
}
func (c *SnapshotCursor) release() {
	if c.e.active == c {
		c.e.active = nil
	}
	c.head = nil
	c.manifest = nil
	c.baseRequest = nil
	c.waiting = false
	c.done = true
}
func (c *SnapshotCursor) path() string {
	if c.need.Path != "" {
		return c.need.Path
	}
	if c.head != nil {
		return c.head.Manifest.Path
	}
	return "head.json"
}
func (c *SnapshotCursor) fail(err error) (SnapshotStep, error) {
	c.release()
	c.terminal = err
	return SnapshotStep{}, err
}
func (c *SnapshotCursor) live(ctx context.Context) error {
	valid := func() bool { return c.e.active == c && c.e.request == c.baseRequest }
	if !valid() {
		return failure(c.path(), CodeInconsistent, "metadata operation replaced or closed")
	}
	if err := ctx.Err(); err != nil {
		return wrap(c.path(), err)
	}
	if !valid() {
		return failure(c.path(), CodeInconsistent, "metadata operation replaced or closed")
	}
	return nil
}
func (c *SnapshotCursor) issue(path string, limit int64) (SnapshotStep, error) {
	if c.e.nextToken == ^uint64(0) {
		return c.fail(failure(path, CodeInconsistent, "supply token exhausted"))
	}
	c.e.nextToken++
	c.need = Need{Token: c.e.nextToken, Path: path, Limit: limit, owner: c}
	c.waiting = true
	n := c.need
	return SnapshotStep{Need: &n}, nil
}
func (c *SnapshotCursor) Next(ctx context.Context) (SnapshotStep, error) {
	if c.terminal != nil {
		return SnapshotStep{}, c.terminal
	}
	if c.done {
		return SnapshotStep{Done: true}, nil
	}
	if err := c.live(ctx); err != nil {
		return c.fail(err)
	}
	if c.waiting {
		n := c.need
		return SnapshotStep{Need: &n}, nil
	}
	if !c.started {
		c.started = true
		if c.refresh {
			if c.e.manifest == nil {
				return c.fail(failure(c.path(), CodeInconsistent, "reader has no snapshot"))
			}
			if c.e.options.SnapshotLifetime == 0 {
				c.release()
				return SnapshotStep{Done: true}, nil
			}
			c.sampled = c.e.options.Now()
			if err := c.live(ctx); err != nil {
				return c.fail(err)
			}
			if c.sampled.Sub(c.e.opened) < c.e.options.SnapshotLifetime {
				c.release()
				return SnapshotStep{Done: true}, nil
			}
		}
	}
	if c.head == nil {
		return c.issue("head.json", format.MaxHeadSize)
	}
	if c.manifest == nil {
		if c.refresh && c.head.Manifest == c.e.head.Manifest {
			c.manifest = c.e.manifest
		} else {
			return c.issue(c.head.Manifest.Path, format.MaxManifestStoredSize)
		}
	}
	if c.head.Client != nil {
		found := false
		for _, asset := range c.manifest.Assets {
			if *c.head.Client == (format.FileRef{Path: asset.Path, Digest: asset.Digest, Size: asset.Size}) {
				found = true
				break
			}
		}
		if !found {
			return c.fail(failure("head.json", format.CodeInvalid, "client entry differs from manifest assets"))
		}
	}
	if len(c.head.Profiles) > 0 {
		if len(c.head.Profiles) != len(c.manifest.Profiles) {
			return c.fail(failure("head.json", format.CodeInvalid, "head profiles differ from manifest"))
		}
		for i, hp := range c.head.Profiles {
			mp := c.manifest.Profiles[i]
			if hp.Name != mp.Name || hp.Path != mp.Index.Path() || hp.Digest != mp.Index.Digest || hp.Size != mp.Index.StoredSize {
				return c.fail(failure("head.json", format.CodeInvalid, "head profile entry differs from manifest"))
			}
		}
	}
	opened := c.sampled
	if !c.refresh {
		opened = c.e.options.Now()
	}
	if err := c.live(ctx); err != nil {
		return c.fail(err)
	}
	// All fallible checks and callbacks precede this atomic metadata commit.
	if c.e.manifest == nil || c.e.head.Manifest != c.head.Manifest {
		c.e.resetObjects()
	}
	c.e.head, c.e.manifest, c.e.opened = *c.head, c.manifest, opened
	c.release()
	return SnapshotStep{Done: true}, nil
}
func (c *SnapshotCursor) Supply(ctx context.Context, n Need, raw []byte, fetchErr error) error {
	if c.terminal != nil {
		return c.terminal
	}
	fail := func(err error) error { _, out := c.fail(err); return out }
	if err := c.live(ctx); err != nil {
		return fail(err)
	}
	if !c.waiting || c.need != n {
		return fail(failure(c.path(), CodeInconsistent, "unexpected metadata supply"))
	}
	if fetchErr != nil {
		return fail(wrap(n.Path, fetchErr))
	}
	if int64(len(raw)) > n.Limit {
		return fail(failure(n.Path, format.CodeSize, "metadata response exceeds limit"))
	}
	if c.head == nil {
		head, err := format.DecodeHead(raw)
		if err != nil {
			return fail(wrap(n.Path, err))
		}
		c.head = head
	} else {
		manifest, err := format.DecodeManifest(c.head.Manifest, raw)
		if err != nil {
			return fail(wrap(n.Path, err))
		}
		c.manifest = manifest
	}
	c.waiting = false
	return nil
}
func (c *SnapshotCursor) run(ctx context.Context) error {
	defer c.Close()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return err
		}
		if step.Done {
			return nil
		}
		n := *step.Need
		raw, fetchErr := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
			return err
		}
	}
}
