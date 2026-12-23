// Package publish writes missing digests into local --index-dir, atomically
// replaces head.json under dirlock, and collects unreferenced objects across
// retained generations.
package publish

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/internal/publicfs"
	"gitea.local/rcarmo/tsuri/state"
)

// Options configures local --index-dir publication.
type Options struct {
	Fault func(string) error
	Now   func() time.Time
}

func invalid(message string) error {
	return &state.Error{Code: state.CodeInvalidPlan, Message: message}
}

// Publish materialises missing digests in store.IndexDir(), syncs staged batches
// once per directory, atomically replaces head.json under dirlock, and promotes
// the candidate state using the 3-state journal (prepared -> objects-written -> head-replaced).
func Publish(ctx context.Context, store *state.Store, plan *build.Plan, opts Options) (*state.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store == nil || plan == nil || plan.DryRun {
		return nil, invalid("publish requires a store and a non-dry-run plan")
	}
	var receipt *state.Receipt
	err := store.WithLock(ctx, func(tx *state.Locked) error {
		if plan.Unchanged {
			return tx.DiscardCandidate()
		}
		parent, err := tx.Root()
		if err != nil {
			return err
		}
		// If Settle on lock entry already promoted this exact candidate, return its receipt idempotently.
		if parent != nil && parent.Digest == plan.CandidateSnap.Digest {
			last := parent.Pointer.Retained[len(parent.Pointer.Retained)-1]
			receipt = &state.Receipt{
				Lineage:     parent.Pointer.Lineage,
				Revision:    parent.Pointer.Revision,
				Manifest:    parent.Pointer.Manifest.Digest,
				HeadTag:     parent.Pointer.HeadTag,
				PublishedAt: last.PublishedAt,
			}
			return nil
		}
		if (parent == nil) != (plan.Parent == nil) || (parent != nil && parent.Digest != plan.Parent.Digest) {
			return &state.Error{Code: state.CodeConflict, Message: "published root changed since preparation"}
		}
		cand, err := tx.Candidate()
		if err != nil {
			return err
		}
		if cand == nil || cand.Digest != plan.CandidateSnap.Digest {
			return invalid("stored candidate differs from publication plan")
		}

		writer, err := publicfs.Open(ctx, store.IndexDir(), opts.Fault)
		if err != nil {
			return err
		}
		defer writer.Close()
		unlockPub, err := writer.Lock(ctx)
		if err != nil {
			return err
		}
		defer unlockPub()

		nowUTC := plan.Pointer.Retained[len(plan.Pointer.Retained)-1].PublishedAt
		if opts.Now != nil && nowUTC == "" {
			nowUTC = opts.Now().UTC().Format(time.RFC3339Nano)
		}
		parentRev := uint64(0)
		parentDigest := format.Digest("")
		if parent != nil {
			parentRev = parent.Pointer.Revision
			parentDigest = parent.Digest
		}

		j := state.Journal{
			Schema:           state.JournalSchema,
			Phase:            state.PhasePrepared,
			Lineage:          plan.Pointer.Lineage,
			Revision:         plan.Pointer.Revision,
			Manifest:         plan.Pointer.Manifest,
			HeadTag:          plan.Pointer.HeadTag,
			CandidatePointer: cand.Digest,
			ParentRevision:   parentRev,
			ParentPointer:    parentDigest,
			PublishedAt:      nowUTC,
		}
		if err := tx.WriteJournal(j); err != nil {
			return err
		}

		// Stream staged objects and per-profile ProfileIndex manifests from .tsuri/staging
		// in bounded 4 MiB batches so publication does not load the entire generation into RAM.
		const maxPublishBatchBytes = 4 << 20
		stageRoot := filepath.Join(store.Dir(), "staging")
		objectBatch := make([]publicfs.BatchFile, 0, 256)
		var batchBytes int
		flushBatch := func() error {
			if len(objectBatch) == 0 {
				return nil
			}
			_, _, e := writer.PutBatch(objectBatch)
			clear(objectBatch)
			objectBatch = objectBatch[:0]
			batchBytes = 0
			return e
		}
		for _, subdir := range []string{"objects", "manifests"} {
			dirPath := filepath.Join(stageRoot, subdir)
			if entries, readErr := os.ReadDir(dirPath); readErr == nil {
				for _, ent := range entries {
					if ent.IsDir() {
						continue
					}
					rel := subdir + "/" + ent.Name()
					if rel == plan.ManifestObject.Descriptor.Path() {
						continue
					}
					raw, re := os.ReadFile(filepath.Join(dirPath, ent.Name()))
					if re != nil {
						return re
					}
					objectBatch = append(objectBatch, publicfs.BatchFile{
						Path:  rel,
						Bytes: raw,
					})
					batchBytes += len(raw)
					if batchBytes >= maxPublishBatchBytes || len(objectBatch) >= 512 {
						if fe := flushBatch(); fe != nil {
							return fe
						}
					}
				}
			} else if !errors.Is(readErr, fs.ErrNotExist) {
				return readErr
			}
		}
		for _, cf := range plan.ClientFiles {
			objectBatch = append(objectBatch, publicfs.BatchFile{Path: cf.Path, Bytes: cf.Bytes})
			batchBytes += len(cf.Bytes)
			if batchBytes >= maxPublishBatchBytes {
				if fe := flushBatch(); fe != nil {
					return fe
				}
			}
		}
		if err := flushBatch(); err != nil {
			return err
		}
		if _, _, err := writer.PutBatch([]publicfs.BatchFile{{
			Path:  plan.ManifestObject.Descriptor.Path(),
			Bytes: plan.ManifestObject.Stored,
		}}); err != nil {
			return err
		}

		// Verify closure completeness: every object referenced by the new Manifest must exist in IndexDir!
		refs, err := index.PublicReferences(&plan.Manifest)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			if !writer.HasObject(ref.Path(), ref.StoredSize) {
				return &state.Error{Code: state.CodeCorruptState, Message: "missing reachable object in index-dir: " + ref.Path()}
			}
		}
		for _, asset := range plan.Manifest.Assets {
			if !writer.HasObject(asset.Path, asset.Size) {
				return &state.Error{Code: state.CodeCorruptState, Message: "missing client asset in index-dir: " + asset.Path}
			}
		}

		j.Phase = state.PhaseObjectsWritten
		if err := tx.WriteJournal(j); err != nil {
			return err
		}

		// Atomic rename of head.json under dirlock!
		if !publicfs.CanonicalHead(plan.Head) {
			return invalid("head.json is not canonical")
		}
		applied, replaceErr := writer.ReplaceHead(plan.Head)
		if replaceErr != nil && !applied {
			return replaceErr
		}

		j.Phase = state.PhaseHeadReplaced
		if wErr := tx.WriteJournal(j); wErr != nil {
			return errors.Join(replaceErr, wErr)
		}
		if replaceErr != nil {
			return replaceErr
		}
		if err := tx.PromoteCandidate(j); err != nil {
			return err
		}
		rawPlan, _ := store.ReadPlan(ctx)
		if len(rawPlan) > 0 {
			_ = tx.RemovePlanIf(rawPlan)
		}
		_ = strings.TrimSpace("")
		receipt = &state.Receipt{
			Lineage:     plan.Pointer.Lineage,
			Revision:    plan.Pointer.Revision,
			Manifest:    plan.Pointer.Manifest.Digest,
			HeadTag:     plan.Pointer.HeadTag,
			PublishedAt: nowUTC,
		}
		return nil
	})
	return receipt, err
}
