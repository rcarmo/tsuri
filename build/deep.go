package build

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// VerifyDeep performs an uncached full rebuild from the private record and terms
// caches (with clean-leaf reuse disabled) and checks that the rebuilt Manifest
// and every emitted object digest match the live generation in store.IndexDir().
func VerifyDeep(ctx context.Context, store *state.Store) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store == nil {
		return invalid("missing store")
	}
	return store.WithLock(ctx, func(tx *state.Locked) error {
		snap, err := tx.Root()
		if err != nil {
			return err
		}
		if snap == nil {
			return &state.Error{Code: state.CodeInvalidPlan, Message: "deep check requires a published snapshot"}
		}
		headRaw, err := os.ReadFile(filepath.Join(store.IndexDir(), "head.json"))
		if err != nil {
			return &state.Error{Code: state.CodeCorruptState, Message: "missing public head.json", Cause: err}
		}
		if hashBytes(headRaw) != snap.Pointer.HeadTag {
			return &state.Error{Code: state.CodeConflict, Message: "public head.json differs from private snapshot"}
		}
		head, err := format.DecodeHead(headRaw)
		if err != nil {
			return err
		}
		if head.Manifest.Digest != snap.Pointer.Manifest.Digest {
			return &state.Error{Code: state.CodeConflict, Message: "head manifest differs from private snapshot"}
		}
		mRaw, err := store.FetchPublic(ctx, snap.Pointer.Manifest)
		if err != nil {
			return err
		}
		rec, err := format.DecodeRecord(mRaw, snap.Pointer.Manifest, format.Context{})
		if err != nil {
			return err
		}
		liveManifest := rec.(*format.Manifest)

		docs, err := tx.ReadRecordsLight()
		if err != nil {
			return err
		}
		byProfile := map[string][]state.CachedDoc{}
		for _, d := range docs {
			// Verify fragment exists on disk with matching digest
			fRaw, fe := store.FetchPublic(ctx, d.Fragment)
			if fe != nil {
				return fe
			}
			if _, fe := format.DecodeRecord(fRaw, d.Fragment, format.Context{}); fe != nil {
				return fe
			}
			byProfile[d.Profile] = append(byProfile[d.Profile], d)
		}
		activeProfiles := ordered(byProfile)
		for _, p := range activeProfiles {
			slices.SortFunc(byProfile[p], func(a, b state.CachedDoc) int {
				if a.DocID < b.DocID {
					return -1
				}
				if a.DocID > b.DocID {
					return 1
				}
				return 0
			})
		}

		sinkVerify := func(o tree.Object) error {
			diskRaw, fe := store.FetchPublic(ctx, o.Descriptor)
			if fe != nil {
				return fmt.Errorf("rebuilt object %s missing from index-dir: %w", o.Descriptor.Path(), fe)
			}
			if !bytes.Equal(diskRaw, o.Stored) {
				return &state.Error{Code: state.CodeCorruptState, Message: fmt.Sprintf("rebuilt object %s differs from disk", o.Descriptor.Digest)}
			}
			return nil
		}

		liveProfiles := map[string]format.ProfileIndex{}
		for _, pref := range liveManifest.Profiles {
			pRaw, pe := store.FetchPublic(ctx, pref.Index)
			if pe != nil {
				return pe
			}
			pRec, de := format.DecodeRecord(pRaw, pref.Index, format.Context{Profile: pref.Name})
			if de != nil {
				return de
			}
			liveProfiles[pref.Name] = *pRec.(*format.ProfileIndex)
		}

		// Rebuild every profile's Terms collection from scratch (no ReusePolicy) and verify canonical cuts & digests!
		termRoots := map[string]format.Root{}
		for _, prof := range activeProfiles {
			lp, ok := liveProfiles[prof]
			if !ok {
				return &state.Error{Code: state.CodeCorruptState, Message: "missing live profile index for " + prof}
			}
			col := index.TermsCollection(prof)
			walkCtx, cancelWalk := context.WithCancel(ctx)
			itemCh := make(chan tree.Item, 256)
			var walkErr error
			go func() {
				defer close(itemCh)
				walkErr = tree.Walk(walkCtx, store.FetchPublic, col, lp.Terms, nil, func(item tree.Item) (bool, error) {
					v, ve := col.Value(item)
					if ve != nil {
						return false, ve
					}
					it, ie := col.TrustedItem(v.(format.Term))
					if ie != nil {
						return false, ie
					}
					select {
					case <-walkCtx.Done():
						return false, walkCtx.Err()
					case itemCh <- it:
						return true, nil
					}
				})
			}()
			root, be := tree.BuildStream(ctx, col, func() (tree.Item, bool, error) {
				it, ok := <-itemCh
				if !ok {
					return tree.Item{}, false, walkErr
				}
				return it, true, nil
			}, sinkVerify)
			cancelWalk()
			for range itemCh {
			}
			if be != nil {
				return be
			}
			if walkErr != nil {
				return walkErr
			}
			termRoots[prof] = root
		}

		fieldNames, _, err := configuredFields(snap.Pointer.Config)
		if err != nil {
			return err
		}
		globalSortTypes := map[string]uint8{}
		rebuiltProfiles := make([]format.ProfileRef, 0, len(activeProfiles))
		for _, prof := range activeProfiles {
			pref, pe := buildProfileCollections(ctx, prof, fieldNames, byProfile[prof], termRoots[prof], format.ProfileIndex{}, nil, store.FetchPublic, nil, sinkVerify, globalSortTypes)
			if pe != nil {
				return pe
			}
			rebuiltProfiles = append(rebuiltProfiles, pref)
		}

		rebuiltManifest := format.Manifest{
			Lineage:  snap.Pointer.Lineage,
			Revision: snap.Pointer.Revision,
			Analyser: format.Analyser,
			Ranking:  format.Ranking,
			Assets:   slices.Clone(liveManifest.Assets),
			Profiles: rebuiltProfiles,
		}
		rebuiltStored, rebuiltDesc, err := format.Encode(rebuiltManifest)
		if err != nil {
			return err
		}
		if rebuiltDesc != snap.Pointer.Manifest || !bytes.Equal(rebuiltStored, mRaw) {
			return &state.Error{
				Code:    state.CodeCorruptState,
				Message: fmt.Sprintf("deep rebuild manifest %s differs from live %s", rebuiltDesc.Digest, snap.Pointer.Manifest.Digest),
			}
		}
		_ = strings.Compare("", "")
		return nil
	})
}
