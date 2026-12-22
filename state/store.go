package state

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"gitea.local/rcarmo/tsuri/format"
)

const MaxRecordsBytes = 256 << 20
const MaxRegistryBytes = 64 << 20

type Event struct{ Operation, Path string }
type FaultHook func(Event) error
type Option func(*Store)

func WithFaultHook(h FaultHook) Option { return func(s *Store) { s.hook = h } }

type Store struct {
	dir, indexDir string
	hook          FaultHook
}

func (s *Store) Dir() string      { return s.dir }
func (s *Store) IndexDir() string { return s.indexDir }

// OutputDir is an alias for IndexDir.
func (s *Store) OutputDir() string { return s.indexDir }

// Open resolves both paths and requires disjoint private state and public index directories.
func Open(dir, indexDir string, options ...Option) (*Store, error) {
	if dir == "" || indexDir == "" {
		return nil, fail(CodeInvalidPlan, "store and index-dir paths are required")
	}
	private, e := resolve(dir)
	if e != nil {
		return nil, &Error{Code: CodeInvalidPlan, Message: "resolve store", Cause: e}
	}
	public, e := resolve(indexDir)
	if e != nil {
		return nil, &Error{Code: CodeInvalidPlan, Message: "resolve index-dir", Cause: e}
	}
	for _, pair := range [][2]string{{public, private}, {private, public}} {
		rel, e := filepath.Rel(pair[0], pair[1])
		if e != nil {
			return nil, fail(CodeInvalidPlan, "compare store and index-dir paths")
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fail(CodeInvalidPlan, "private store and index-dir overlap")
		}
	}
	if stat, e := os.Stat(private); e == nil && !stat.IsDir() {
		return nil, fail(CodeInvalidPlan, "store is not a directory")
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, fail(CodeInvalidPlan, "store cannot be inspected")
	}
	s := &Store{dir: private, indexDir: public}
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

func (s *Store) ReadRecords(ctx context.Context) ([]CachedDoc, error) {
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
	raw, e := readBounded(ctx, root, "records.bin", MaxRecordsBytes)
	if e != nil || raw == nil {
		return nil, e
	}
	return DecodeRecords(raw)
}

func (s *Store) ReadIDs(ctx context.Context) (Registry, error) {
	if e := ctx.Err(); e != nil {
		return Registry{}, e
	}
	root, e := os.OpenRoot(s.dir)
	if errors.Is(e, os.ErrNotExist) {
		return Registry{}, nil
	}
	if e != nil {
		return Registry{}, corrupt(e)
	}
	defer root.Close()
	raw, e := readBounded(ctx, root, "ids.bin", MaxRegistryBytes)
	if e != nil || raw == nil {
		return Registry{}, e
	}
	return DecodeRegistry(raw)
}

// FetchPublic reads a raw public object from IndexDir by descriptor without re-decoding.
func (s *Store) FetchPublic(ctx context.Context, d format.Descriptor) ([]byte, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if e := d.Validate(false); e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(s.indexDir)
	if e != nil {
		return nil, e
	}
	defer root.Close()
	raw, e := readBounded(ctx, root, filepath.FromSlash(d.Path()), int(d.StoredSize))
	if e != nil {
		return nil, e
	}
	if len(raw) != int(d.StoredSize) {
		return nil, fail(CodeCorruptState, "missing or truncated public object %s", d.Digest)
	}
	return raw, nil
}

type Locked struct {
	store  *Store
	ctx    context.Context
	root   *os.Root
	active atomic.Bool
}

func (tx *Locked) check() error {
	if tx == nil || !tx.active.Load() {
		return fail(CodeInvalidPlan, "expired store lock")
	}
	return tx.ctx.Err()
}

func (tx *Locked) Root() (*Snapshot, error) {
	if e := tx.check(); e != nil {
		return nil, e
	}
	return readPointer(tx.ctx, tx.root, "root.json", true)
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

func (tx *Locked) ReadIDs() (Registry, error) {
	if e := tx.check(); e != nil {
		return Registry{}, e
	}
	raw, e := readBounded(tx.ctx, tx.root, "ids.bin", MaxRegistryBytes)
	if e != nil || raw == nil {
		return Registry{}, e
	}
	return DecodeRegistry(raw)
}

func (tx *Locked) ReadCandidateIDs() (Registry, error) {
	if e := tx.check(); e != nil {
		return Registry{}, e
	}
	raw, e := readBounded(tx.ctx, tx.root, "candidate.ids.bin", MaxRegistryBytes)
	if e != nil || raw == nil {
		return Registry{}, e
	}
	return DecodeRegistry(raw)
}

func (tx *Locked) WriteIDs(r Registry) error {
	if e := tx.check(); e != nil {
		return e
	}
	raw, e := EncodeRegistry(r)
	if e != nil {
		return e
	}
	return tx.replace("ids.bin", raw)
}

func (tx *Locked) WriteCandidateIDs(r Registry) error {
	if e := tx.check(); e != nil {
		return e
	}
	raw, e := EncodeRegistry(r)
	if e != nil {
		return e
	}
	return tx.replace("candidate.ids.bin", raw)
}

func (tx *Locked) ReadRecords() ([]CachedDoc, error) {
	if e := tx.check(); e != nil {
		return nil, e
	}
	raw, e := readBounded(tx.ctx, tx.root, "records.bin", MaxRecordsBytes)
	if e != nil || raw == nil {
		return nil, e
	}
	return DecodeRecords(raw)
}

func (tx *Locked) WriteRecords(docs []CachedDoc) error {
	if e := tx.check(); e != nil {
		return e
	}
	raw, e := EncodeRecords(docs)
	if e != nil {
		return e
	}
	return tx.replace("records.bin", raw)
}

func (tx *Locked) WriteCandidateRecords(docs []CachedDoc) error {
	if e := tx.check(); e != nil {
		return e
	}
	raw, e := EncodeRecords(docs)
	if e != nil {
		return e
	}
	return tx.replace("candidate.records.bin", raw)
}

func (tx *Locked) OpenTermsReader() (*TermStreamReader, error) {
	if e := tx.check(); e != nil {
		return nil, e
	}
	f, e := tx.root.Open("terms.bin")
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, corrupt(e)
	}
	return NewTermStreamReader(f)
}

func (tx *Locked) CreateCandidateTerms() (*TermStreamWriter, string, error) {
	if e := tx.check(); e != nil {
		return nil, "", e
	}
	f, temp, e := tx.newTempFile(".")
	if e != nil {
		return nil, "", e
	}
	w, e := NewTermStreamWriter(f)
	if e != nil {
		_ = f.Close()
		_ = tx.cleanup(temp)
		return nil, "", e
	}
	return w, temp, nil
}

func (tx *Locked) InstallCandidateTerms(temp string) error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.root.Rename(temp, "candidate.terms.bin"); e != nil {
		return corrupt(e)
	}
	return tx.syncDir(".", "candidate.terms.bin")
}

func (tx *Locked) WriteRoot(p Pointer) error {
	if e := tx.check(); e != nil {
		return e
	}
	raw, e := EncodePointer(p)
	if e != nil {
		return e
	}
	return tx.replace("root.json", raw)
}

func (tx *Locked) WriteCandidate(p Pointer) (Snapshot, error) {
	if e := tx.check(); e != nil {
		return Snapshot{}, e
	}
	raw, e := EncodePointer(p)
	if e != nil {
		return Snapshot{}, e
	}
	if e := tx.replace("candidate.json", raw); e != nil {
		return Snapshot{}, e
	}
	return Snapshot{Pointer: p, Digest: sum(raw)}, nil
}

func (tx *Locked) WriteJournal(j Journal) error {
	if e := tx.check(); e != nil {
		return e
	}
	raw, e := EncodeJournal(j)
	if e != nil {
		return e
	}
	return tx.replace("journal.json", raw)
}

func (tx *Locked) ClearJournal() error {
	if e := tx.check(); e != nil {
		return e
	}
	return tx.remove("journal.json")
}

func (tx *Locked) ResetStaging() (string, error) {
	if e := tx.check(); e != nil {
		return "", e
	}
	stagePath := filepath.Join(tx.store.dir, "staging")
	if e := os.RemoveAll(stagePath); e != nil {
		return "", corrupt(e)
	}
	if e := os.MkdirAll(stagePath, 0o700); e != nil {
		return "", corrupt(e)
	}
	return stagePath, nil
}

func (tx *Locked) RemoveStaging() error {
	if e := tx.check(); e != nil {
		return e
	}
	return corrupt(os.RemoveAll(filepath.Join(tx.store.dir, "staging")))
}

func (tx *Locked) CheckReady() error {
	return tx.check()
}

func (tx *Locked) ReadRecordsLight() ([]CachedDoc, error) {
	if e := tx.check(); e != nil {
		return nil, e
	}
	raw, e := readBounded(tx.ctx, tx.root, "records.bin", MaxRecordsBytes)
	if e != nil || raw == nil {
		return nil, e
	}
	return DecodeRecordsSelective(raw, func(string) bool { return false })
}
