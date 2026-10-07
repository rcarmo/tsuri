package build

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordResultColumns struct{ Values, References format.Descriptor }
type RecordColumnsPlan struct {
	Lexical         RecordLexicalPlan
	Delta           state.RecordDelta
	Files           map[string][]byte
	DocumentsLoaded uint64
}

func resultColumnsKey(profile string) string {
	return "result-columns/" + hex.EncodeToString([]byte(profile))
}
func resultBucketKey(profile string, low uint32) string {
	return fmt.Sprintf("%s/%08x", resultColumnsKey(profile), low)
}

type resultBucket struct{ Values, References format.DirEntry }

// PrepareRecordColumns adds URL/reference buckets and owned display fragments.
// Filter inputs are rejected; sort roots are added by PrepareRecordSorts.
func PrepareRecordColumns(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource) (RecordColumnsPlan, error) {
	return prepareRecordColumns(ctx, store, parent, changes, metadata, opt, source, false)
}
func prepareRecordColumns(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource, allowFilters bool) (RecordColumnsPlan, error) {
	p := RecordColumnsPlan{}
	for _, c := range changes {
		if c.Upsert != nil && c.Upsert.Extraction.Fields != nil {
			f := c.Upsert.Extraction.Fields
			if len(f.Filters) > 0 && !allowFilters {
				return p, fmt.Errorf("incremental filter columns not implemented")
			}
		}
	}
	lexical, err := PrepareRecordLexical(ctx, store, parent, changes, metadata, opt, source)
	p.Lexical = lexical
	p.Files = lexical.Files
	if err != nil {
		return p, err
	}
	grouped := map[string]map[uint32]bool{}
	for _, r := range lexical.Stats.Wrappers.Buckets.Documents.Routing.RouteChanges {
		if r.Route.Field != "body" || r.Route.Term != "" {
			continue
		}
		if grouped[r.Route.Profile] == nil {
			grouped[r.Route.Profile] = map[uint32]bool{}
		}
		for _, id := range r.IDs {
			grouped[r.Route.Profile][id/uint32(opt.DocsPerLeaf)*uint32(opt.DocsPerLeaf)] = true
		}
	}
	updates := []state.RecordChange{}
	selected, err := recordSelection(metadata)
	if err != nil {
		return p, err
	}
	for profile, lows := range grouped {
		prior := RecordResultColumns{}
		b, _, e := store.Get(ctx, parent.Root(), resultColumnsKey(profile))
		if e == nil {
			if e = json.Unmarshal(b, &prior); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		values, refs := map[uint32]*format.DirEntry{}, map[uint32]*format.DirEntry{}
		for low := range lows {
			high := uint64(low) + uint64(opt.DocsPerLeaf) - 1
			if high > math.MaxUint32 {
				high = math.MaxUint32
			}
			ids, _, e := store.MembersRange(ctx, lexical.Delta.Root(), state.RecordRoute{Profile: profile, Field: "body"}, low, uint32(high))
			if e != nil {
				return p, e
			}
			key := resultBucketKey(profile, low)
			oldBucket := resultBucket{}
			old, _, e := store.Get(ctx, parent.Root(), key)
			if e == nil {
				if e = json.Unmarshal(old, &oldBucket); e != nil {
					return p, e
				}
			} else if !errors.Is(e, state.ErrRecordMissing) {
				return p, e
			}
			if oldBucket.Values.Digest != "" {
				values[uint32MustDocKey(oldBucket.Values.Low)] = nil
				refs[uint32MustDocKey(oldBucket.References.Low)] = nil
			}
			if len(ids) == 0 {
				values[low] = nil
				refs[low] = nil
				updates = append(updates, state.RecordChange{Key: key, Delete: true})
				continue
			}
			q := &format.QueryValues{Profile: profile}
			r := &format.FragmentRefs{Profile: profile}
			var prev uint32
			for i, id := range ids {
				d, _, e := store.DocumentByID(ctx, lexical.Delta.Root(), id)
				if e != nil {
					return p, e
				}
				payload, e := decodeRecordPayload(d, selected)
				if e != nil {
					return p, e
				}
				p.DocumentsLoaded++
				bytes, desc, e := format.Encode(fragment(id, &payload.Upsert))
				if e != nil {
					return p, e
				}
				p.Files[desc.Path()] = bytes
				delta := id
				if i > 0 {
					delta -= prev
				}
				q.Docs = append(q.Docs, delta)
				q.URLs = append(q.URLs, payload.Upsert.URL)
				wordCount := uint32(0)
				for _, f := range payload.Fields.Fields {
					if f.Name == "body" {
						wordCount = f.Analysis.WordCount
					}
				}
				q.WordCounts = append(q.WordCounts, wordCount)
				r.Docs = append(r.Docs, delta)
				r.Digests = append(r.Digests, desc.Digest)
				r.StoredSizes = append(r.StoredSizes, desc.StoredSize)
				r.DecodedSizes = append(r.DecodedSizes, desc.DecodedSize)
				prev = id
			}
			bucket := resultBucket{}
			for _, col := range []struct {
				record  format.Record
				old     format.DirEntry
				dest    *format.DirEntry
				entries map[uint32]*format.DirEntry
			}{{q, oldBucket.Values, &bucket.Values, values}, {r, oldBucket.References, &bucket.References, refs}} {
				bytes, d, e := format.Encode(col.record)
				if e != nil {
					return p, e
				}
				entry := format.DirEntry{Low: index.DocKey(ids[0]), High: index.DocKey(ids[len(ids)-1]), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
				*col.dest = entry
				copy := entry
				col.entries[ids[0]] = &copy
				if col.old != entry {
					p.Files[d.Path()] = bytes
				}
			}
			record, _ := json.Marshal(bucket)
			updates = append(updates, state.RecordChange{Key: key, Value: record})
		}
		newValues, e := index.UpdateNumericColumnDirectory(ctx, prior.Values, values, opt.Fanout, format.KindQueryValues, source)
		if e != nil {
			return p, e
		}
		newRefs, e := index.UpdateNumericColumnDirectory(ctx, prior.References, refs, opt.Fanout, format.KindFragmentRefs, source)
		if e != nil {
			return p, e
		}
		if newValues.Root.Digest == "" {
			updates = append(updates, state.RecordChange{Key: resultColumnsKey(profile), Delete: true})
			continue
		}
		for path, b := range newValues.Files {
			p.Files[path] = b
		}
		for path, b := range newRefs.Files {
			p.Files[path] = b
		}
		record, _ := json.Marshal(RecordResultColumns{Values: newValues.Root, References: newRefs.Root})
		updates = append(updates, state.RecordChange{Key: resultColumnsKey(profile), Value: record})
	}
	p.Delta, _, err = store.ExtendDelta(ctx, lexical.Delta, updates)
	return p, err
}

func uint32MustDocKey(key string) uint32 { n, _ := strconv.ParseUint(key, 10, 32); return uint32(n) }
