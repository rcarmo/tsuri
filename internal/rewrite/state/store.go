package state

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

type Event struct{ Operation, Path string }
type FaultHook func(Event) error
type Option func(*Store)

func WithFaultHook(h FaultHook) Option { return func(s *Store) { s.hook = h } }

type Store struct {
	dir, output string
	hook        FaultHook
}

func (s *Store) Dir() string { return s.dir }

// OutputDir is the resolved public path used to validate disjoint scratch stores.
func (s *Store) OutputDir() string { return s.output }

// Open resolves both paths without creating a directory or pointer.
func Open(dir, output string, options ...Option) (*Store, error) {
	if dir == "" || output == "" {
		return nil, fail(CodeInvalidPlan, "store and output paths are required")
	}
	private, e := resolve(dir)
	if e != nil {
		return nil, &Error{Code: CodeInvalidPlan, Message: "resolve store", Cause: e}
	}
	public, e := resolve(output)
	if e != nil {
		return nil, &Error{Code: CodeInvalidPlan, Message: "resolve output", Cause: e}
	}
	for _, pair := range [][2]string{{public, private}, {private, public}} {
		rel, e := filepath.Rel(pair[0], pair[1])
		if e != nil {
			return nil, fail(CodeInvalidPlan, "compare store and output paths")
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fail(CodeInvalidPlan, "private store and public output overlap")
		}
	}
	if stat, e := os.Stat(private); e == nil && !stat.IsDir() {
		return nil, fail(CodeInvalidPlan, "store is not a directory")
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, fail(CodeInvalidPlan, "store cannot be inspected")
	}
	s := &Store{dir: private, output: public}
	for _, option := range options {
		option(s)
	}
	return s, nil
}
func resolve(path string) (string, error) {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	candidate := filepath.Clean(absolute)
	var tail []string
	for {
		_, e = os.Lstat(candidate)
		if e == nil {
			base, e := filepath.EvalSymlinks(candidate)
			if e != nil {
				return "", e
			}
			for i := len(tail) - 1; i >= 0; i-- {
				base = filepath.Join(base, tail[i])
			}
			return base, nil
		}
		if !errors.Is(e, os.ErrNotExist) {
			return "", e
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return "", e
		}
		tail = append(tail, filepath.Base(candidate))
		candidate = parent
	}
}
func (s *Store) event(operation, path string) error {
	if s.hook != nil {
		return s.hook(Event{Operation: operation, Path: filepath.ToSlash(path)})
	}
	return nil
}
func readBounded(ctx context.Context, root *os.Root, name string, limit int) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	info, e := root.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, corrupt(e)
	}
	if !info.Mode().IsRegular() {
		return nil, fail(CodeCorruptState, "state file is not regular: %s", name)
	}
	if info.Size() > int64(limit) {
		return nil, fail(CodeCorruptState, "state file exceeds limit: %s", name)
	}
	f, e := root.Open(name)
	if e != nil {
		return nil, corrupt(e)
	}
	defer f.Close()
	info, e = f.Stat()
	if e != nil {
		return nil, corrupt(e)
	}
	if !info.Mode().IsRegular() {
		return nil, fail(CodeCorruptState, "state file changed type: %s", name)
	}
	data, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil {
		return nil, corrupt(e)
	}
	if len(data) > limit {
		return nil, fail(CodeCorruptState, "state file exceeds limit: %s", name)
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	return data, nil
}
func readPointer(ctx context.Context, root *os.Root, name string, published bool) (*Snapshot, error) {
	data, e := readBounded(ctx, root, name, PointerLimit)
	if e != nil || data == nil {
		return nil, e
	}
	p, e := DecodePointer(data, published)
	if e != nil {
		return nil, e
	}
	return &Snapshot{Pointer: p, Digest: sum(data)}, nil
}
func (s *Store) Root(ctx context.Context) (*Snapshot, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(s.dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, corrupt(e)
	}
	defer root.Close()
	return readPointer(ctx, root, "root.json", true)
}
func readObject(ctx context.Context, root *os.Root, d format.Descriptor) ([]byte, error) {
	if e := d.Validate(true); e != nil {
		return nil, corrupt(e)
	}
	info, e := root.Lstat("objects")
	if e != nil {
		return nil, corrupt(e)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fail(CodeCorruptState, "object directory is not private")
	}
	data, e := readBounded(ctx, root, filepath.Join("objects", string(d.Digest)+".cbor.gz"), int(d.StoredSize))
	if e != nil {
		return nil, e
	}
	if len(data) != int(d.StoredSize) || sum(data) != d.Digest {
		return nil, fail(CodeCorruptState, "missing, truncated or corrupt object %s", d.Digest)
	}
	if _, e = format.DecodeRecord(data, d, format.Context{Private: true}); e != nil {
		return nil, corrupt(e)
	}
	return data, nil
}
func (s *Store) Fetch(ctx context.Context, d format.Descriptor) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(s.dir)
	if e != nil {
		return nil, corrupt(e)
	}
	defer root.Close()
	return readObject(ctx, root, d)
}

// Candidate and Journal are read-only snapshots for dry-run planning. They do
// not settle, create or lock a store. Mutating controllers use Locked instead.
func (s *Store) Candidate(ctx context.Context) (*Snapshot, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(s.dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, corrupt(e)
	}
	defer root.Close()
	return readPointer(ctx, root, "candidate.json", false)
}
func readJournal(ctx context.Context, root *os.Root) (*Journal, error) {
	data, e := readBounded(ctx, root, "journal.json", JournalLimit)
	if e != nil || data == nil {
		return nil, e
	}
	j, e := DecodeJournal(data)
	if e != nil {
		return nil, e
	}
	return &j, nil
}
func (s *Store) Journal(ctx context.Context) (*Journal, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(s.dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, corrupt(e)
	}
	defer root.Close()
	return readJournal(ctx, root)
}

type Locked struct {
	store    *Store
	ctx      context.Context
	root     *os.Root
	active   atomic.Bool
	writesMu sync.Mutex
	writes   map[format.Digest]uint32
}

func (tx *Locked) check() error {
	if tx == nil || !tx.active.Load() {
		return fail(CodeInvalidPlan, "expired store lock")
	}
	return tx.ctx.Err()
}

// ObjectWrites snapshots the digest and stored size of objects installed in
// this locked operation. An identical existing file is not a write.
func (tx *Locked) ObjectWrites() (map[format.Digest]uint32, error) {
	if err := tx.check(); err != nil {
		return nil, err
	}
	tx.writesMu.Lock()
	defer tx.writesMu.Unlock()
	out := make(map[format.Digest]uint32, len(tx.writes))
	for digest, size := range tx.writes {
		out[digest] = size
	}
	return out, nil
}

func (tx *Locked) Root() (*Snapshot, error) {
	if e := tx.check(); e != nil {
		return nil, e
	}
	return readPointer(tx.ctx, tx.root, "root.json", true)
}

// Fetch reads an immutable object through the locked directory capability.
func (tx *Locked) Fetch(ctx context.Context, d format.Descriptor) ([]byte, error) {
	if err := tx.check(); err != nil {
		return nil, err
	}
	return readObject(ctx, tx.root, d)
}
func (tx *Locked) Candidate() (*Snapshot, error) {
	if e := tx.check(); e != nil {
		return nil, e
	}
	return readPointer(tx.ctx, tx.root, "candidate.json", false)
}
func (tx *Locked) Journal() (*Journal, error) {
	if e := tx.check(); e != nil {
		return nil, e
	}
	return readJournal(tx.ctx, tx.root)
}
func (tx *Locked) WriteCandidate(p Pointer) error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.gcReady(); e != nil {
		return e
	}
	if _, e := tx.Candidate(); e != nil {
		return e
	}
	j, e := tx.Journal()
	if e != nil {
		return e
	}
	if j != nil {
		content, e := ContentDigest(p)
		if e != nil {
			return e
		}
		if content != j.ContentDigest {
			return fail(CodeBlocked, "candidate belongs to the active journal")
		}
	}
	data, e := EncodePointer(p)
	if e != nil {
		return e
	}
	return tx.replace("candidate.json", data)
}
func (tx *Locked) WriteJournal(j Journal) error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.gcReady(); e != nil {
		return e
	}
	if e := j.Validate(); e != nil {
		return e
	}
	parent, e := tx.Root()
	if e != nil {
		return e
	}
	candidate, e := tx.Candidate()
	if e != nil {
		return e
	}
	if e = matchParent(parent, j); e != nil {
		return e
	}
	if e = matchCandidate(candidate, j); e != nil {
		return e
	}
	if j.Phase == PhaseVerified {
		if e = matchFinalPointer(parent, candidate, j.Receipt); e != nil {
			return e
		}
	}
	data, e := EncodeJournal(j)
	if e != nil {
		return e
	}
	return tx.replace("journal.json", data)
}
func (tx *Locked) CheckReady() error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.gcReady(); e != nil {
		return e
	}
	j, e := tx.Journal()
	if e != nil {
		return e
	}
	if j != nil && j.Phase != PhasePrepared && j.Phase != PhaseObjectsVerified {
		return fail(CodeBlocked, "publication journal requires recovery or commit")
	}
	return nil
}

// ClearJournal is for the publication controller after host reconciliation.
// Call Discard to abandon work that cannot have switched the head.
func (tx *Locked) ClearJournal() error {
	if e := tx.check(); e != nil {
		return e
	}
	return tx.remove("journal.json")
}

// Discard abandons a candidate only before any head switch can be pending.
func (tx *Locked) Discard() error {
	if e := tx.CheckReady(); e != nil {
		return e
	}
	if e := tx.ClearJournal(); e != nil {
		return e
	}
	return tx.remove("candidate.json")
}
func (tx *Locked) PutObject(stored []byte, d format.Descriptor) error {
	if e := tx.check(); e != nil {
		return e
	}
	if _, e := format.DecodeRecord(stored, d, format.Context{Private: true}); e != nil {
		return corrupt(e)
	}
	if e := tx.root.Mkdir("objects", 0700); e == nil {
		if e = tx.store.event("directory-created", "objects"); e != nil {
			return e
		}
	} else if !errors.Is(e, os.ErrExist) {
		return corrupt(e)
	}
	info, e := tx.root.Lstat("objects")
	if e != nil {
		return corrupt(e)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fail(CodeCorruptState, "object directory is not private")
	}
	// Seal a directory entry left by an interrupted first creation too.
	if e = tx.syncDir(".", "objects"); e != nil {
		return e
	}
	name := filepath.Join("objects", string(d.Digest)+".cbor.gz")
	existing, e := readBounded(tx.ctx, tx.root, name, int(d.StoredSize))
	if e != nil {
		return e
	}
	if existing != nil {
		if !bytes.Equal(existing, stored) {
			return fail(CodeCorruptState, "existing object differs from digest bytes")
		}
		return tx.syncDir(filepath.Dir(name), name)
	}
	return tx.writeObject(name, stored, d)
}

func (tx *Locked) noteObjectWrite(d format.Descriptor) {
	tx.writesMu.Lock()
	defer tx.writesMu.Unlock()
	if tx.writes == nil {
		tx.writes = make(map[format.Digest]uint32)
	}
	tx.writes[d.Digest] = d.StoredSize
}
