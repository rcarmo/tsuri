package state

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

const GCSchema = "tsuri-gc-2"
const gcLimit = 4 << 10

// GCIntent binds a validated deletion plan to both sides of the private commit.
// Lists remain in the caller-owned plan; only its identity is persisted here.
type GCIntent struct {
	Schema    string        `json:"schema"`
	Plan      format.Digest `json:"plan"`
	Source    format.Digest `json:"source"`
	Target    format.Digest `json:"target"`
	Candidate format.Digest `json:"candidate"`
	Phase     string        `json:"phase"`
}

func (i GCIntent) validate() error {
	if i.Schema != GCSchema || !i.Plan.Valid() || (i.Phase != "active" && i.Phase != "complete") || (i.Source == "") != (i.Target == "") {
		return fail(CodeCorruptState, "GC intent schema, phase or identity")
	}
	for _, d := range []format.Digest{i.Source, i.Target, i.Candidate} {
		if d != "" && !d.Valid() {
			return fail(CodeCorruptState, "GC intent digest")
		}
	}
	return nil
}
func readGC(ctx context.Context, root *os.Root) (*GCIntent, error) {
	raw, err := readBounded(ctx, root, "gc.json", gcLimit)
	if err != nil || raw == nil {
		return nil, err
	}
	if _, err = fields(raw, "schema", "plan", "source", "target", "candidate", "phase"); err != nil {
		return nil, corrupt(err)
	}
	var intent GCIntent
	if err = decodeJSON(raw, &intent); err != nil {
		return nil, corrupt(err)
	}
	return &intent, intent.validate()
}
func (s *Store) GC(ctx context.Context) (*GCIntent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, corrupt(err)
	}
	defer root.Close()
	return readGC(ctx, root)
}
func (tx *Locked) GC() (*GCIntent, error) {
	if err := tx.check(); err != nil {
		return nil, err
	}
	return readGC(tx.ctx, tx.root)
}
func snapshotDigest(snapshot *Snapshot) format.Digest {
	if snapshot == nil {
		return ""
	}
	return snapshot.Digest
}
func (tx *Locked) gcReady() error {
	intent, err := tx.GC()
	if err != nil {
		return err
	}
	if intent != nil && intent.Phase == "active" {
		return fail(CodeBlocked, "GC intent requires collection completion")
	}
	return nil
}
func (tx *Locked) writeGC(intent GCIntent) error {
	if err := intent.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(intent)
	if err != nil {
		return corrupt(err)
	}
	return tx.replace("gc.json", raw)
}
func (tx *Locked) settleGC() error {
	intent, err := tx.GC()
	if err != nil || intent == nil || intent.Phase == "complete" {
		return err
	}
	root, err := tx.Root()
	if err != nil {
		return err
	}
	candidate, err := tx.Candidate()
	if err != nil {
		return err
	}
	if snapshotDigest(candidate) != intent.Candidate {
		return fail(CodeCorruptState, "active GC candidate changed")
	}
	journal, err := tx.Journal()
	if err != nil {
		return err
	}
	if journal != nil {
		return fail(CodeCorruptState, "active GC has a publication journal")
	}
	digest := snapshotDigest(root)
	if digest == intent.Target && intent.Source != intent.Target {
		if err = tx.syncDir(".", "root.json"); err != nil {
			return err
		}
		intent.Phase = "complete"
		return tx.writeGC(*intent)
	}
	if digest != intent.Source {
		return fail(CodeCorruptState, "active GC source and target both differ from root")
	}
	return nil
}
func (tx *Locked) BeginGC(intent GCIntent) error {
	if err := tx.check(); err != nil {
		return err
	}
	if err := intent.validate(); err != nil {
		return err
	}
	if intent.Phase != "active" {
		return fail(CodeInvalidPlan, "new GC intent must be active")
	}
	previous, err := tx.GC()
	if err != nil {
		return err
	}
	if previous != nil && previous.Phase == "active" {
		if *previous != intent {
			return fail(CodeBlocked, "another GC intent is active")
		}
		return tx.syncDir(".", "gc.json")
	}
	root, err := tx.Root()
	if err != nil {
		return err
	}
	candidate, err := tx.Candidate()
	if err != nil {
		return err
	}
	if snapshotDigest(root) != intent.Source || snapshotDigest(candidate) != intent.Candidate {
		return fail(CodeConflict, "GC source snapshot changed")
	}
	journal, err := tx.Journal()
	if err != nil {
		return err
	}
	if journal != nil {
		return fail(CodeBlocked, "clear the reconciled publication journal before GC")
	}
	return tx.writeGC(intent)
}
func gcTargetMatches(source *Snapshot, pointer *Pointer, target format.Digest) error {
	if source == nil {
		if pointer != nil || target != "" {
			return fail(CodeInvalidPlan, "GC cannot create a published lineage")
		}
		return nil
	}
	if pointer == nil {
		return fail(CodeInvalidPlan, "GC cannot remove the published pointer")
	}
	if err := pointer.Validate(true); err != nil {
		return err
	}
	bytes, err := EncodePointer(*pointer)
	if err != nil {
		return err
	}
	if sum(bytes) != target {
		return fail(CodeInvalidPlan, "GC target pointer digest differs")
	}
	// Only interval bookkeeping and the retained subset may change.
	same := *pointer
	same.Intervals = source.Pointer.Intervals
	same.Retained = source.Pointer.Retained
	bytes, err = EncodePointer(same)
	if err != nil {
		return err
	}
	if sum(bytes) != source.Digest {
		return fail(CodeInvalidPlan, "GC changed a protected pointer field")
	}
	originals := map[uint64]string{}
	for _, generation := range source.Pointer.Retained {
		raw, e := json.Marshal(generation)
		if e != nil {
			return e
		}
		originals[generation.Revision] = string(raw)
	}
	for _, generation := range pointer.Retained {
		raw, e := json.Marshal(generation)
		if e != nil {
			return e
		}
		if originals[generation.Revision] != string(raw) {
			return fail(CodeInvalidPlan, "GC changed retained generation metadata")
		}
	}
	return nil
}

// FinishGC is the private commit point after all planned deletions complete.
func (tx *Locked) FinishGC(pointer *Pointer) error {
	if err := tx.check(); err != nil {
		return err
	}
	intent, err := tx.GC()
	if err != nil {
		return err
	}
	if intent == nil {
		return fail(CodeBlocked, "private GC has no validated intent")
	}
	root, err := tx.Root()
	if err != nil {
		return err
	}
	candidate, err := tx.Candidate()
	if err != nil {
		return err
	}
	if snapshotDigest(candidate) != intent.Candidate {
		return fail(CodeConflict, "GC candidate changed")
	}
	if intent.Phase == "complete" {
		if snapshotDigest(root) != intent.Target {
			return fail(CodeConflict, "completed GC target changed")
		}
		return nil
	}
	if snapshotDigest(root) != intent.Source {
		return fail(CodeConflict, "GC source changed before private commit")
	}
	if err = gcTargetMatches(root, pointer, intent.Target); err != nil {
		return err
	}
	if intent.Source != intent.Target {
		raw, e := EncodePointer(*pointer)
		if e != nil {
			return e
		}
		if err = tx.replace("root.json", raw); err != nil {
			return err
		}
	}
	intent.Phase = "complete"
	return tx.writeGC(*intent)
}
func inventory(ctx context.Context, root *os.Root) ([]format.Digest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := root.Lstat("objects")
	if errors.Is(err, fs.ErrNotExist) {
		return []format.Digest{}, nil
	}
	if err != nil {
		return nil, corrupt(err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fail(CodeCorruptState, "private inventory directory is non-regular")
	}
	directory, err := root.Open("objects")
	if err != nil {
		return nil, corrupt(err)
	}
	defer directory.Close()
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return nil, corrupt(err)
	}
	digests := []format.Digest{}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		digest := format.Digest(strings.TrimSuffix(name, ".cbor.gz"))
		if !digest.Valid() || name != string(digest)+".cbor.gz" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, corrupt(err)
		}
		if !info.Mode().IsRegular() {
			return nil, fail(CodeCorruptState, "canonical private object is non-regular")
		}
		digests = append(digests, digest)
	}
	slices.Sort(digests)
	return digests, nil
}
func (s *Store) Inventory(ctx context.Context) ([]format.Digest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []format.Digest{}, nil
	}
	if err != nil {
		return nil, corrupt(err)
	}
	defer root.Close()
	return inventory(ctx, root)
}

// DeleteObject is confined to canonical object names under an active intent.
func (tx *Locked) DeleteObject(digest format.Digest) error {
	if err := tx.check(); err != nil {
		return err
	}
	intent, err := tx.GC()
	if err != nil {
		return err
	}
	if intent == nil || intent.Phase != "active" {
		return fail(CodeBlocked, "private deletion requires an active GC intent")
	}
	if !digest.Valid() {
		return fail(CodeInvalidPlan, "private deletion digest is invalid")
	}
	name := path.Join("objects", string(digest)+".cbor.gz")
	directory, err := tx.root.Lstat("objects")
	if errors.Is(err, fs.ErrNotExist) {
		return tx.syncDir(".", name)
	}
	if err != nil {
		return corrupt(err)
	}
	if !directory.IsDir() || directory.Mode()&os.ModeSymlink != 0 {
		return fail(CodeCorruptState, "private deletion directory is non-regular")
	}
	info, err := tx.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		if _, e := tx.root.Lstat("objects"); errors.Is(e, fs.ErrNotExist) {
			return tx.syncDir(".", name)
		}
		return tx.syncDir("objects", name)
	}
	if err != nil {
		return corrupt(err)
	}
	if !info.Mode().IsRegular() {
		return fail(CodeCorruptState, "private deletion target is non-regular")
	}
	if err = tx.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return corrupt(err)
	}
	if err = tx.store.event("gc-object-removed", name); err != nil {
		return err
	}
	return tx.syncDir("objects", name)
}
