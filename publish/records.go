package publish

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/dirlock"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

type recordJournal struct {
	Parent, Candidate, ParentTag string
	Head                         []byte
	Manifest                     format.FileRef
}
type RecordReceipt struct {
	Manifest format.FileRef
	Paths    []string
	Verified bool
	Root     string
}

func recordJournalPath(store state.RecordStore) string {
	return filepath.Join(store.Dir, "record-publication.json")
}
func recordLock(store state.RecordStore) (func(), error) {
	return dirlock.Lock(filepath.Join(store.Dir, "record-publisher"))
}
func writeRecordJournal(store state.RecordStore, j recordJournal) error {
	b, e := json.Marshal(j)
	if e != nil {
		return e
	}
	return writeAtomic(recordJournalPath(store), b)
}
func readRecordJournal(store state.RecordStore) (recordJournal, error) {
	var j recordJournal
	b, e := os.ReadFile(recordJournalPath(store))
	if e != nil {
		return j, e
	}
	e = json.Unmarshal(b, &j)
	if e != nil {
		return j, e
	}
	h, e := format.DecodeHead(j.Head)
	if e != nil || h.Manifest != j.Manifest || j.Candidate == "" {
		return j, fmt.Errorf("invalid record publication journal")
	}
	return j, nil
}
func clearRecordJournal(store state.RecordStore) error {
	if e := os.Remove(recordJournalPath(store)); e != nil {
		return e
	}
	return dirlock.SyncDir(store.Dir)
}

// PublishRecords stages and verifies a record generation, then switches head
// last. Interrupted public/private handoff remains blocked until RecoverRecords.
// Full VerifyManifest is intentionally retained until delta closure is complete.
func PublishRecords(ctx context.Context, store state.RecordStore, plan build.RecordGeneration, host Host) (RecordReceipt, error) {
	receipt := RecordReceipt{}
	if err := checkPrivate(state.DirStore{Dir: store.Dir}, host); err != nil {
		return receipt, err
	}
	unlock, err := recordLock(store)
	if err != nil {
		return receipt, err
	}
	defer unlock()
	if _, err = os.Stat(recordJournalPath(store)); err == nil {
		return receipt, fmt.Errorf("blocked: record publication journal exists")
	} else if !os.IsNotExist(err) {
		return receipt, err
	}
	privateHead, err := store.Head(ctx)
	if err != nil {
		return receipt, err
	}
	if privateHead != plan.ParentRoot {
		return receipt, fmt.Errorf("conflict: private parent differs")
	}
	if plan.Unchanged {
		if plan.Delta.Root() != plan.ParentRoot || plan.Delta.ParentRoot() != plan.ParentRoot {
			return receipt, fmt.Errorf("invalid no-op delta")
		}
		if _, err = store.CheckDelta(ctx, plan.Delta); err != nil {
			return receipt, err
		}
		if err = validateRecordGeneration(ctx, store, plan.ParentRoot, plan.Head, plan.Manifest); err != nil {
			return receipt, err
		}
		head, tag, e := host.ReadHead(ctx)
		if e != nil {
			return receipt, e
		}
		if tag != state.HeadTag(plan.Head) || string(head) != string(plan.Head) {
			return receipt, fmt.Errorf("conflict: no-op public head differs")
		}
		return RecordReceipt{Manifest: plan.Manifest, Verified: true, Root: plan.ParentRoot}, nil
	}
	if plan.Delta.ParentRoot() != plan.ParentRoot {
		return receipt, fmt.Errorf("invalid plan: delta parent differs")
	}
	if _, err = store.CheckDelta(ctx, plan.Delta); err != nil {
		return receipt, err
	}
	h, err := format.DecodeHead(plan.Head)
	if err != nil || h.Manifest != plan.Manifest || plan.Delta.Root() == "" {
		return receipt, fmt.Errorf("invalid record publication plan")
	}
	if err = validateRecordGeneration(ctx, store, plan.Delta.Root(), plan.Head, plan.Manifest); err != nil {
		return receipt, err
	}
	if err = validateRecordFiles(plan); err != nil {
		return receipt, err
	}
	current, err := store.Head(ctx)
	if err != nil {
		return receipt, err
	}
	if current != plan.ParentRoot {
		return receipt, fmt.Errorf("conflict: private root differs")
	}
	_, tag, err := host.ReadHead(ctx)
	if err != nil {
		return receipt, err
	}
	if tag != plan.ParentTag {
		return receipt, fmt.Errorf("conflict: public head differs")
	}
	if err = writeRecordJournal(store, recordJournal{Parent: plan.ParentRoot, Candidate: plan.Delta.Root(), ParentTag: plan.ParentTag, Head: plan.Head, Manifest: plan.Manifest}); err != nil {
		return receipt, err
	}
	paths := make([]string, 0, len(plan.Files))
	for path := range plan.Files {
		if path != plan.Manifest.Path {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	paths = append(paths, plan.Manifest.Path)
	for _, path := range paths {
		if err = ctx.Err(); err != nil {
			return receipt, err
		}
		bytes, ok := plan.Files[path]
		if !ok {
			return receipt, fmt.Errorf("manifest staging bytes absent")
		}
		existing, e := host.Get(ctx, path, int64(len(bytes)))
		if e == nil && string(existing) == string(bytes) {
			continue
		}
		contentType, cacheControl := build.Metadata(path)
		if e = host.Put(ctx, path, bytes, contentType, cacheControl); e != nil {
			return receipt, e
		}
	}
	closure, err := search.VerifyManifest(ctx, Fetcher(host), plan.Manifest)
	if err != nil {
		return receipt, err
	}
	if err = host.SwapHead(ctx, plan.ParentTag, plan.Head); err != nil {
		return receipt, err
	}
	visible, tag, err := host.ReadHead(ctx)
	if err != nil || tag != state.HeadTag(plan.Head) || string(visible) != string(plan.Head) {
		return receipt, fmt.Errorf("verification: published head not confirmed: %w", err)
	}
	next, _, err := store.CommitDelta(ctx, plan.Delta)
	if err != nil {
		return receipt, err
	}
	if err = clearRecordJournal(store); err != nil {
		return receipt, err
	}
	return RecordReceipt{Manifest: plan.Manifest, Paths: closure, Verified: true, Root: next.Root()}, nil
}

// RecoverRecords reconciles durable intent with public visibility. Recovery is
// an explicit full audit; it never guesses after a foreign head change.
func RecoverRecords(ctx context.Context, store state.RecordStore, host Host) (RecordReceipt, error) {
	receipt := RecordReceipt{}
	if err := checkPrivate(state.DirStore{Dir: store.Dir}, host); err != nil {
		return receipt, err
	}
	unlock, err := recordLock(store)
	if err != nil {
		return receipt, err
	}
	defer unlock()
	j, err := readRecordJournal(store)
	if err != nil {
		return receipt, err
	}
	head, tag, err := host.ReadHead(ctx)
	if err != nil {
		return receipt, err
	}
	root, err := store.Head(ctx)
	if err != nil {
		return receipt, err
	}
	if tag == j.ParentTag {
		if root != j.Parent {
			return receipt, fmt.Errorf("conflict: parent public/private roots disagree")
		}
		if err = clearRecordJournal(store); err != nil {
			return receipt, err
		}
		return RecordReceipt{Root: j.Parent}, nil
	}
	if tag != state.HeadTag(j.Head) || string(head) != string(j.Head) {
		return receipt, fmt.Errorf("conflict: foreign public head; journal retained")
	}
	if err = validateRecordGeneration(ctx, store, j.Candidate, j.Head, j.Manifest); err != nil {
		return receipt, err
	}
	paths, err := search.VerifyManifest(ctx, Fetcher(host), j.Manifest)
	if err != nil {
		return receipt, err
	}
	if err = store.Audit(ctx, j.Candidate); err != nil {
		return receipt, err
	}
	if root == j.Parent {
		if err = store.CompareAndSwap(ctx, j.Parent, j.Candidate); err != nil {
			return receipt, err
		}
	} else if root != j.Candidate {
		return receipt, fmt.Errorf("conflict: foreign private root")
	}
	if err = clearRecordJournal(store); err != nil {
		return receipt, err
	}
	return RecordReceipt{Manifest: j.Manifest, Paths: paths, Verified: true, Root: j.Candidate}, nil
}

// Bind both persisted representations to the public manifest reference. The
// caller-visible plan and recovery journal must not act as trust certificates.
func validateRecordGeneration(ctx context.Context, store state.RecordStore, root string, head []byte, ref format.FileRef) error {
	h, err := format.DecodeHead(head)
	if err != nil || h.Manifest != ref {
		return fmt.Errorf("invalid record generation head")
	}
	b, _, err := store.Get(ctx, root, "generation/current")
	if err != nil {
		return err
	}
	var persisted struct {
		Manifest format.Manifest
		Head     []byte
	}
	if err = json.Unmarshal(b, &persisted); err != nil {
		return err
	}
	if !bytes.Equal(persisted.Head, head) {
		return fmt.Errorf("record head differs from private candidate")
	}
	if err = persisted.Manifest.Validate(); err != nil {
		return err
	}
	manifest, err := format.EncodeJSON(persisted.Manifest)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(manifest)
	if hex.EncodeToString(digest[:]) != ref.Digest || uint64(len(manifest)) != uint64(ref.Size) {
		return fmt.Errorf("record manifest differs from private candidate")
	}
	return nil
}

// Only content-addressed record objects and the candidate manifest may be
// staged. Reject before any write, including unreachable intermediate objects.
func validateRecordFiles(plan build.RecordGeneration) error {
	if _, ok := plan.Files[plan.Manifest.Path]; !ok {
		return fmt.Errorf("manifest staging bytes absent")
	}
	generation := struct{ Client []format.FileRef }{}
	if err := json.Unmarshal(plan.Files[plan.Manifest.Path], &generation); err != nil {
		return err
	}
	clients := map[string]format.FileRef{}
	for _, ref := range generation.Client {
		clients[ref.Path] = ref
	}
	for path, b := range plan.Files {
		digest := sha256.Sum256(b)
		name := hex.EncodeToString(digest[:])
		if path == plan.Manifest.Path {
			if name != plan.Manifest.Digest || uint64(len(b)) != uint64(plan.Manifest.Size) {
				return fmt.Errorf("invalid manifest staging bytes")
			}
			continue
		}
		if ref, ok := clients[path]; ok {
			if ref.Digest != name || uint64(ref.Size) != uint64(len(b)) {
				return fmt.Errorf("invalid client staging bytes")
			}
			continue
		}
		if path != "objects/"+name+".cbor.gz" && path != "fragments/"+name+".cbor.gz" {
			return fmt.Errorf("invalid record staging path %q", path)
		}
	}
	return nil
}
