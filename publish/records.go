package publish

import (
	"context"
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
	generation, _, err := store.Get(ctx, plan.Delta.Root(), "generation/current")
	if err != nil {
		return receipt, err
	}
	var persisted struct{ Head []byte }
	if err = json.Unmarshal(generation, &persisted); err != nil || string(persisted.Head) != string(plan.Head) {
		return receipt, fmt.Errorf("record plan differs from private candidate")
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
	generation, _, err := store.Get(ctx, j.Candidate, "generation/current")
	if err != nil {
		return receipt, err
	}
	var persisted struct{ Head []byte }
	if err = json.Unmarshal(generation, &persisted); err != nil || string(persisted.Head) != string(j.Head) {
		return receipt, fmt.Errorf("invalid journal: candidate generation differs")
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
