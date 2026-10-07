package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordLexicalPlan struct {
	Stats          RecordStatsPlan
	Delta          state.RecordDelta
	Files          map[string][]byte
	DirectoryReads uint64
}

func lexicalRecordKey(profile, field string) string {
	return "lexical/" + fieldStatsKey(profile, field)
}

// PrepareRecordLexical completes field posting lookup roots, not a generation.
func PrepareRecordLexical(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource) (RecordLexicalPlan, error) {
	p := RecordLexicalPlan{}
	stats, err := PrepareRecordStats(ctx, store, parent, changes, metadata, opt, source)
	p.Stats = stats
	p.Files = stats.Files
	if err != nil {
		return p, err
	}
	grouped := map[fieldIdentity]map[string]*format.Descriptor{}
	for _, route := range stats.Wrappers.Buckets.Documents.Routing.Routes {
		if route.Term == "" {
			continue
		}
		identity := fieldIdentity{route.Profile, route.Field}
		if grouped[identity] == nil {
			grouped[identity] = map[string]*format.Descriptor{}
		}
		b, _, e := store.Get(ctx, stats.Delta.Root(), wrapperKey(route))
		if errors.Is(e, state.ErrRecordMissing) {
			grouped[identity][route.Term] = nil
			continue
		}
		if e != nil {
			return p, e
		}
		var w RecordWrapper
		if e = json.Unmarshal(b, &w); e != nil || w.DF == 0 || w.Root.Kind != format.KindPostingsRoot {
			return p, fmt.Errorf("invalid lexical wrapper")
		}
		d := w.Root
		grouped[identity][route.Term] = &d
	}
	updates := []state.RecordChange{}
	for identity, deltas := range grouped {
		prior := format.Descriptor{}
		key := lexicalRecordKey(identity.profile, identity.field)
		b, _, e := store.Get(ctx, parent.Root(), key)
		if e == nil {
			if e = json.Unmarshal(b, &prior); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		tree, e := index.UpdateLexicalDirectory(ctx, prior, deltas, source)
		if e != nil {
			return p, e
		}
		p.DirectoryReads += tree.NodesRead
		if tree.Root.Digest == "" {
			updates = append(updates, state.RecordChange{Key: key, Delete: true})
			continue
		}
		for path, b := range tree.Files {
			p.Files[path] = b
		}
		record, _ := json.Marshal(tree.Root)
		updates = append(updates, state.RecordChange{Key: key, Value: record})
	}
	p.Delta, _, err = store.ExtendDelta(ctx, stats.Delta, updates)
	return p, err
}
