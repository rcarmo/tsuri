package build

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordSortBucket struct{ Entry format.DirEntry }
type RecordSortRoot struct {
	Directory format.Descriptor
	Type      uint8
}
type RecordSortCounts struct{ Number, String uint64 }
type RecordSortPlan struct {
	Columns RecordColumnsPlan
	Delta   state.RecordDelta
	Files   map[string][]byte
}

func sortRootKey(profile, field string) string {
	return "sort-root/" + hex.EncodeToString([]byte(profile)) + "/" + hex.EncodeToString([]byte(field))
}
func sortBucketKey(profile, field string, low uint32) string {
	return fmt.Sprintf("%s/%08x", sortRootKey(profile, field), low)
}
func sortCountsKey(field string) string { return "sort-counts/" + hex.EncodeToString([]byte(field)) }

type sortCountDelta struct{ number, text int64 }

// PrepareRecordSorts adds sparse sort columns to the result-column candidate.
func PrepareRecordSorts(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource) (RecordSortPlan, error) {
	return prepareRecordSorts(ctx, store, parent, changes, metadata, opt, source, false)
}
func prepareRecordSorts(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource, allowFilters bool) (RecordSortPlan, error) {
	p := RecordSortPlan{}
	columns, err := prepareRecordColumns(ctx, store, parent, changes, metadata, opt, source, allowFilters)
	p.Columns = columns
	p.Files = columns.Files
	if err != nil {
		return p, err
	}
	selected, err := recordSelection(metadata)
	if err != nil {
		return p, err
	}
	groups := map[fieldIdentity]map[uint32]bool{}
	deltas := map[string]sortCountDelta{}
	collect := func(root, key string, sign int64) error {
		doc, _, e := store.Document(ctx, root, key)
		if errors.Is(e, state.ErrRecordMissing) {
			return nil
		}
		if e != nil {
			return e
		}
		payload, e := decodeRecordPayload(doc, selected)
		if e != nil {
			return e
		}
		profile := payload.Fields.Fields[0].Analysis.Profile
		for _, f := range sortFields(payload.Upsert.Extraction) { // Codec admission includes number canonicality/name validation.
			if e = (&format.SortValues{Profile: profile, Field: f.Field, Type: f.Type, Docs: []uint32{doc.ID}, Values: []string{f.Value}}).Validate(); e != nil {
				return e
			}
			identity := fieldIdentity{profile, f.Field}
			if groups[identity] == nil {
				groups[identity] = map[uint32]bool{}
			}
			groups[identity][doc.ID/uint32(opt.DocsPerLeaf)*uint32(opt.DocsPerLeaf)] = true
			d := deltas[f.Field]
			if f.Type == format.SortTypeNumber {
				d.number += sign
			} else {
				d.text += sign
			}
			deltas[f.Field] = d
		}
		return nil
	}
	for _, c := range changes {
		key := c.Remove
		if c.Upsert != nil {
			key = c.Upsert.SourceKey
		}
		old, _, e := store.Document(ctx, parent.Root(), key)
		newDoc, _, ne := store.Document(ctx, columns.Delta.Root(), key)
		if e != nil && !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		if ne != nil && !errors.Is(ne, state.ErrRecordMissing) {
			return p, ne
		}
		if e == nil && ne == nil && string(old.Value) == string(newDoc.Value) {
			continue
		}
		if err = collect(parent.Root(), key, -1); err != nil {
			return p, err
		}
		if err = collect(columns.Delta.Root(), key, 1); err != nil {
			return p, err
		}
	}
	updates := []state.RecordChange{}
	types := map[string]uint8{}
	for field, d := range deltas {
		counts := RecordSortCounts{}
		b, _, e := store.Get(ctx, parent.Root(), sortCountsKey(field))
		if e == nil {
			if e = json.Unmarshal(b, &counts); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		if counts.Number > math.MaxInt64 || counts.String > math.MaxInt64 {
			return p, fmt.Errorf("invalid sort member counts")
		}
		n, text := int64(counts.Number)+d.number, int64(counts.String)+d.text
		if n < 0 || text < 0 || (n > 0 && text > 0) {
			return p, fmt.Errorf("sort_type_conflict: %s", field)
		}
		if n > 0 {
			types[field] = format.SortTypeNumber
		} else {
			types[field] = format.SortTypeString
		}
		if n == 0 && text == 0 {
			updates = append(updates, state.RecordChange{Key: sortCountsKey(field), Delete: true})
		} else {
			b, _ = json.Marshal(RecordSortCounts{Number: uint64(n), String: uint64(text)})
			updates = append(updates, state.RecordChange{Key: sortCountsKey(field), Value: b})
		}
	}
	for identity, lows := range groups {
		prior := RecordSortRoot{}
		b, _, e := store.Get(ctx, parent.Root(), sortRootKey(identity.profile, identity.field))
		if e == nil {
			if e = json.Unmarshal(b, &prior); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		entries := map[uint32]*format.DirEntry{}
		for low := range lows {
			key := sortBucketKey(identity.profile, identity.field, low)
			old := RecordSortBucket{}
			b, _, e := store.Get(ctx, parent.Root(), key)
			if e == nil {
				if e = json.Unmarshal(b, &old); e != nil {
					return p, e
				}
				entries[uint32MustDocKey(old.Entry.Low)] = nil
			} else if !errors.Is(e, state.ErrRecordMissing) {
				return p, e
			}
			high := uint64(low) + uint64(opt.DocsPerLeaf) - 1
			if high > math.MaxUint32 {
				high = math.MaxUint32
			}
			ids, _, e := store.MembersRange(ctx, columns.Delta.Root(), state.RecordRoute{Profile: identity.profile, Field: "body"}, low, uint32(high))
			if e != nil {
				return p, e
			}
			leaf := &format.SortValues{Profile: identity.profile, Field: identity.field, Type: types[identity.field]}
			var first, last uint32
			for _, id := range ids {
				doc, _, e := store.DocumentByID(ctx, columns.Delta.Root(), id)
				if e != nil {
					return p, e
				}
				payload, e := decodeRecordPayload(doc, selected)
				if e != nil {
					return p, e
				}
				for _, f := range sortFields(payload.Upsert.Extraction) {
					if f.Field != identity.field {
						continue
					}
					if f.Type != leaf.Type {
						return p, fmt.Errorf("sort_type_conflict")
					}
					delta := id
					if len(leaf.Docs) > 0 {
						delta -= last
					} else {
						first = id
					}
					leaf.Docs = append(leaf.Docs, delta)
					leaf.Values = append(leaf.Values, f.Value)
					last = id
				}
			}
			if len(leaf.Docs) == 0 {
				updates = append(updates, state.RecordChange{Key: key, Delete: true})
				continue
			}
			bytes, d, e := format.Encode(leaf)
			if e != nil {
				return p, e
			}
			entry := format.DirEntry{Low: index.DocKey(first), High: index.DocKey(last), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
			copy := entry
			entries[first] = &copy
			if entry != old.Entry {
				p.Files[d.Path()] = bytes
			}
			b, _ = json.Marshal(RecordSortBucket{Entry: entry})
			updates = append(updates, state.RecordChange{Key: key, Value: b})
		}
		tree, e := index.UpdateNumericColumnDirectory(ctx, prior.Directory, entries, opt.Fanout, format.KindSortValues, source)
		if e != nil {
			return p, e
		}
		if tree.Root.Digest == "" {
			updates = append(updates, state.RecordChange{Key: sortRootKey(identity.profile, identity.field), Delete: true})
			continue
		}
		for path, b := range tree.Files {
			p.Files[path] = b
		}
		b, _ = json.Marshal(RecordSortRoot{Directory: tree.Root, Type: types[identity.field]})
		updates = append(updates, state.RecordChange{Key: sortRootKey(identity.profile, identity.field), Value: b})
	}
	p.Delta, _, err = store.ExtendDelta(ctx, columns.Delta, updates)
	return p, err
}
