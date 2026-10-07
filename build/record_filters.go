package build

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordFilterPlan struct {
	Sorts         RecordSortPlan
	Delta         state.RecordDelta
	Files         map[string][]byte
	MembersLoaded uint64
}
type filterIdentity struct{ profile, field, value string }

func filterMemberPrefix(f filterIdentity) string {
	return "filter-member/" + hex.EncodeToString([]byte(f.profile)) + "/" + hex.EncodeToString([]byte(format.FilterKey(f.field, f.value))) + "/"
}
func filterMemberKey(f filterIdentity, id uint32) string {
	return fmt.Sprintf("%s%08x", filterMemberPrefix(f), id)
}
func filterRootKey(profile string) string {
	return "filter-root/" + hex.EncodeToString([]byte(profile))
}
func filterIdentities(p recordDocumentPayload) map[filterIdentity]bool {
	out := map[filterIdentity]bool{}
	if p.Upsert.Extraction.Fields == nil {
		return out
	}
	profile := p.Fields.Fields[0].Analysis.Profile
	for field, values := range p.Upsert.Extraction.Fields.Filters {
		for _, value := range values {
			out[filterIdentity{profile, field, value}] = true
		}
	}
	return out
}

// PrepareRecordFilters updates exact filter-value membership and lookup roots.
func PrepareRecordFilters(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource) (RecordFilterPlan, error) {
	p := RecordFilterPlan{}
	sorts, err := prepareRecordSorts(ctx, store, parent, changes, metadata, opt, source, true)
	p.Sorts = sorts
	p.Files = sorts.Files
	if err != nil {
		return p, err
	}
	selected, err := recordSelection(metadata)
	if err != nil {
		return p, err
	}
	updates := []state.RecordChange{}
	affected := map[filterIdentity]bool{}
	for _, c := range changes {
		key := c.Remove
		if c.Upsert != nil {
			key = c.Upsert.SourceKey
		}
		old, _, e := store.Document(ctx, parent.Root(), key)
		newDoc, _, ne := store.Document(ctx, sorts.Delta.Root(), key)
		if e != nil && !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		if ne != nil && !errors.Is(ne, state.ErrRecordMissing) {
			return p, ne
		}
		if e == nil && ne == nil && string(old.Value) == string(newDoc.Value) {
			continue
		}
		oldSet, newSet := map[filterIdentity]bool{}, map[filterIdentity]bool{}
		id := old.ID
		if e == nil {
			payload, e := decodeRecordPayload(old, selected)
			if e != nil {
				return p, e
			}
			oldSet = filterIdentities(payload)
		}
		if ne == nil {
			payload, e := decodeRecordPayload(newDoc, selected)
			if e != nil {
				return p, e
			}
			newSet = filterIdentities(payload)
			id = newDoc.ID
		}
		for f := range oldSet {
			affected[f] = true
			if !newSet[f] {
				updates = append(updates, state.RecordChange{Key: filterMemberKey(f, id), Delete: true})
			}
		}
		for f := range newSet {
			affected[f] = true
			if !oldSet[f] {
				if e = (&format.FilterLeaf{Memberships: []format.FilterMembership{{Field: f.field, Value: f.value, Docs: []uint32{id}}}}).Validate(); e != nil {
					return p, e
				}
				updates = append(updates, state.RecordChange{Key: filterMemberKey(f, id), Value: []byte{1}})
			}
		}
	}
	delta, _, err := store.ExtendDelta(ctx, sorts.Delta, updates)
	if err != nil {
		return p, err
	}
	updates = nil
	grouped := map[string]map[string]*format.Descriptor{}
	for f := range affected {
		if grouped[f.profile] == nil {
			grouped[f.profile] = map[string]*format.Descriptor{}
		}
		records, _, e := store.PrefixRecords(ctx, delta.Root(), filterMemberPrefix(f))
		if e != nil {
			return p, e
		}
		ids := make([]uint32, 0, len(records))
		for _, r := range records {
			suffix := strings.TrimPrefix(r.Key, filterMemberPrefix(f))
			id, e := strconv.ParseUint(suffix, 16, 32)
			if e != nil || len(suffix) != 8 || len(r.Value) != 1 || r.Value[0] != 1 {
				return p, fmt.Errorf("corrupt filter membership")
			}
			ids = append(ids, uint32(id))
		}
		p.MembersLoaded += uint64(len(ids))
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		key := format.FilterKey(f.field, f.value)
		if len(ids) == 0 {
			grouped[f.profile][key] = nil
			continue
		}
		membership := format.FilterMembership{Field: f.field, Value: f.value}
		var prev uint32
		for i, id := range ids {
			d := id
			if i > 0 {
				d -= prev
			}
			membership.Docs = append(membership.Docs, d)
			prev = id
		}
		bytes, desc, e := format.Encode(&format.FilterLeaf{Memberships: []format.FilterMembership{membership}})
		if e != nil {
			return p, e
		}
		p.Files[desc.Path()] = bytes
		d := desc
		grouped[f.profile][key] = &d
	}
	for profile, entries := range grouped {
		prior := format.Descriptor{}
		b, _, e := store.Get(ctx, parent.Root(), filterRootKey(profile))
		if e == nil {
			if e = json.Unmarshal(b, &prior); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		tree, e := index.UpdateLexicalLeafDirectory(ctx, prior, entries, format.KindFilters, source)
		if e != nil {
			return p, e
		}
		if tree.Root.Digest == "" {
			updates = append(updates, state.RecordChange{Key: filterRootKey(profile), Delete: true})
			continue
		}
		for path, b := range tree.Files {
			p.Files[path] = b
		}
		record, _ := json.Marshal(tree.Root)
		updates = append(updates, state.RecordChange{Key: filterRootKey(profile), Value: record})
	}
	p.Delta, _, err = store.ExtendDelta(ctx, delta, updates)
	return p, err
}
