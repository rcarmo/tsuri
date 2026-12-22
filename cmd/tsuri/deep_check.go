package main

import (
	"context"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
)

func deepAudit(ctx context.Context, store *state.Store, site, records string) error {
	if err := build.VerifyDeep(ctx, store); err != nil {
		return err
	}
	if site == "" && records == "" {
		return nil
	}
	snap, err := store.Root(ctx)
	if err != nil || snap == nil {
		return fail("inconsistent", "deep check requires a published snapshot")
	}
	cachedDocs, err := store.ReadRecords(ctx)
	if err != nil {
		return err
	}
	cachedByKey := make(map[string]state.CachedDoc, len(cachedDocs))
	for _, d := range cachedDocs {
		cachedByKey[d.SourceKey] = d
	}

	var changes []build.Change
	if site != "" {
		changes, _, err = scanSite(site)
	} else {
		changes, err = readRecords(records)
	}
	if err != nil {
		return err
	}
	norm, err := build.Normalise(build.ChangeSet{Changes: changes, Complete: true})
	if err != nil {
		return err
	}
	liveCount := 0
	for _, c := range norm.Changes {
		if c.Upsert == nil {
			continue
		}
		liveCount++
		cached, ok := cachedByKey[c.Upsert.SourceKey]
		if !ok {
			return fail("inconsistent", "source document %s missing from record cache", c.Upsert.SourceKey)
		}
		fp, fe := build.Fingerprint(snap.Pointer.Config, *c.Upsert)
		if fe != nil {
			return fe
		}
		if cached.Fingerprint != fp || cached.URL != c.Upsert.URL {
			return fail("inconsistent", "source document %s differs from record cache", c.Upsert.SourceKey)
		}
	}
	if liveCount != len(cachedDocs) {
		return fail("inconsistent", "source document count (%d) differs from record cache (%d)", liveCount, len(cachedDocs))
	}
	return nil
}
