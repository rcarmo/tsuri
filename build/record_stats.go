package build

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordFieldStats struct {
	Documents  uint32
	TotalWords uint64
	Directory  format.Descriptor
}
type RecordStatsBucket struct{ Entry format.DirEntry }
type RecordStatsPlan struct {
	Wrappers             RecordWrapperPlan
	Delta                state.RecordDelta
	Files                map[string][]byte
	StatsDocumentsLoaded uint64
}

func fieldStatsKey(profile, field string) string {
	return "field-stats/" + hex.EncodeToString([]byte(profile)) + "/" + hex.EncodeToString([]byte(field))
}
func fieldStatsBucketKey(profile, field string, low uint32) string {
	return fmt.Sprintf("%s/%08x", fieldStatsKey(profile, field), low)
}

type fieldIdentity struct{ profile, field string }
type statsChange struct {
	docs                  int64
	addWords, removeWords uint64
	ids                   map[uint32]bool
}

// PrepareRecordStats extends posting closures with field totals and lengths.
func PrepareRecordStats(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource) (RecordStatsPlan, error) {
	p := RecordStatsPlan{}
	w, err := PrepareRecordWrappers(ctx, store, parent, changes, metadata, opt, source)
	p.Wrappers = w
	p.Files = w.Files
	if err != nil {
		return p, err
	}
	selected, err := recordSelection(metadata)
	if err != nil {
		return p, err
	}
	affected := map[fieldIdentity]*statsChange{}
	collect := func(root, key string, sign int64) error {
		d, _, e := store.Document(ctx, root, key)
		if errors.Is(e, state.ErrRecordMissing) {
			return nil
		}
		if e != nil {
			return e
		}
		payload, e := decodeRecordPayload(d, selected)
		if e != nil {
			return e
		}
		for _, f := range payload.Fields.Fields {
			k := fieldIdentity{f.Analysis.Profile, f.Name}
			c := affected[k]
			if c == nil {
				c = &statsChange{ids: map[uint32]bool{}}
				affected[k] = c
			}
			c.docs += sign
			if sign < 0 {
				c.removeWords += uint64(f.Analysis.WordCount)
			} else {
				c.addWords += uint64(f.Analysis.WordCount)
			}
			c.ids[d.ID] = true
		}
		return nil
	}
	// No-op documents generate no route changes and require no stats work.
	changedIDs := map[uint32]bool{}
	for _, r := range w.Buckets.Documents.Routing.RouteChanges {
		for _, id := range r.IDs {
			changedIDs[id] = true
		}
	}
	for _, c := range changes {
		key := c.Remove
		if c.Upsert != nil {
			key = c.Upsert.SourceKey
		}
		old, _, e := store.Document(ctx, parent.Root(), key)
		newDoc, _, ne := store.Document(ctx, w.Delta.Root(), key)
		if e != nil && !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		if ne != nil && !errors.Is(ne, state.ErrRecordMissing) {
			return p, ne
		}
		id := old.ID
		if ne == nil {
			id = newDoc.ID
		}
		if !changedIDs[id] {
			continue
		}
		if e = collect(parent.Root(), key, -1); e != nil {
			return p, e
		}
		if e = collect(w.Delta.Root(), key, 1); e != nil {
			return p, e
		}
	}
	updates := []state.RecordChange{}
	for identity, c := range affected {
		stat := RecordFieldStats{}
		b, _, e := store.Get(ctx, parent.Root(), fieldStatsKey(identity.profile, identity.field))
		if e == nil {
			if e = json.Unmarshal(b, &stat); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		docs := int64(stat.Documents) + c.docs
		if docs < 0 || docs > math.MaxUint32 || stat.TotalWords < c.removeWords || math.MaxUint64-(stat.TotalWords-c.removeWords) < c.addWords {
			return p, fmt.Errorf("invalid field total delta")
		}
		words := stat.TotalWords - c.removeWords + c.addWords
		entries := map[uint32]*format.DirEntry{}
		lows := map[uint32]bool{}
		for id := range c.ids {
			lows[id/uint32(opt.DocsPerLeaf)*uint32(opt.DocsPerLeaf)] = true
		}
		for low := range lows {
			high := uint64(low) + uint64(opt.DocsPerLeaf) - 1
			if high > math.MaxUint32 {
				high = math.MaxUint32
			}
			route := state.RecordRoute{Profile: identity.profile, Field: identity.field}
			documents, _, e := loadRecordRouteRange(ctx, store, w.Delta.Root(), route, metadata, low, uint32(high))
			if e != nil {
				return p, e
			}
			p.StatsDocumentsLoaded += uint64(len(documents))
			key := fieldStatsBucketKey(identity.profile, identity.field, low)
			// Read the prior bucket to verify semantic checkpoint identity.
			oldBytes, _, e := store.Get(ctx, parent.Root(), key)
			if e == nil {
				var prior RecordStatsBucket
				if e = json.Unmarshal(oldBytes, &prior); e != nil || uint32MustDocKey(prior.Entry.Low) < low || uint64(uint32MustDocKey(prior.Entry.High)) > high || prior.Entry.Kind != format.KindQueryStats {
					return p, fmt.Errorf("invalid prior stats bucket")
				}
			} else if !errors.Is(e, state.ErrRecordMissing) {
				return p, e
			}
			if len(oldBytes) > 0 {
				var prior RecordStatsBucket
				_ = json.Unmarshal(oldBytes, &prior)
				entries[uint32MustDocKey(prior.Entry.Low)] = nil
			}
			if len(documents) == 0 {
				entries[low] = nil
				updates = append(updates, state.RecordChange{Key: key, Delete: true})
				continue
			}
			sort.Slice(documents, func(i, j int) bool { return documents[i].ID < documents[j].ID })
			leaf := &format.QueryStats{Profile: identity.profile}
			var prev uint32
			for i, d := range documents {
				length := uint32(0)
				found := false
				for _, f := range d.Fields {
					if f.Name == identity.field {
						length = f.Analysis.WordCount
						found = true
					}
				}
				if !found {
					return p, fmt.Errorf("stats member field absent")
				}
				delta := d.ID
				if i > 0 {
					delta -= prev
				}
				leaf.Docs = append(leaf.Docs, delta)
				leaf.WordCounts = append(leaf.WordCounts, length)
				prev = d.ID
			}
			bytes, desc, e := format.Encode(leaf)
			if e != nil {
				return p, e
			}
			entry := format.DirEntry{Low: index.DocKey(documents[0].ID), High: index.DocKey(documents[len(documents)-1].ID), Kind: desc.Kind, Digest: desc.Digest, StoredSize: desc.StoredSize, DecodedSize: desc.DecodedSize}
			entries[documents[0].ID] = &entry
			priorSame := false
			if len(oldBytes) > 0 {
				var prior RecordStatsBucket
				_ = json.Unmarshal(oldBytes, &prior)
				priorSame = prior.Entry == entry
			}
			if !priorSame {
				p.Files[desc.Path()] = bytes
			}
			record, _ := json.Marshal(RecordStatsBucket{Entry: entry})
			updates = append(updates, state.RecordChange{Key: key, Value: record})
		}
		tree, e := index.UpdateNumericColumnDirectory(ctx, stat.Directory, entries, opt.Fanout, format.KindQueryStats, source)
		if e != nil {
			return p, e
		}
		if docs == 0 {
			if words != 0 || tree.Root.Digest != "" {
				return p, fmt.Errorf("nonempty zero-doc stats")
			}
			updates = append(updates, state.RecordChange{Key: fieldStatsKey(identity.profile, identity.field), Delete: true})
			continue
		}
		for path, b := range tree.Files {
			p.Files[path] = b
		}
		record, _ := json.Marshal(RecordFieldStats{Documents: uint32(docs), TotalWords: words, Directory: tree.Root})
		updates = append(updates, state.RecordChange{Key: fieldStatsKey(identity.profile, identity.field), Value: record})
	}
	p.Delta, _, err = store.ExtendDelta(ctx, w.Delta, updates)
	return p, err
}
