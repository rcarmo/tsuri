package build

import (
	"fmt"
	"reflect"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

// columns derives sparse tables from live records. Encoding compares canonical
// descriptors independently, so changing one table does not upload another.
func (p *preparer) columns() error {
	oldQ, oldR, oldS := p.cand.QueryValues, p.cand.FragmentRefs, p.cand.SortValues
	oldStats := p.cand.QueryStats
	if oldStats != nil {
		p.cand.QueryStats = map[string]map[uint32]format.DirEntry{}
	}
	p.cand.QueryValues = map[string]map[uint32]format.DirEntry{}
	p.cand.FragmentRefs = map[string]map[uint32]format.DirEntry{}
	p.cand.SortValues = nil
	groups := map[string]map[uint32][]uint32{}
	p.plan.Counters.CorpusScans++
	p.plan.Counters.CorpusRecordsRead += len(p.cand.Docs)
	for id, doc := range p.cand.Docs {
		pr := doc.Analysis.Profile
		if groups[pr] == nil {
			groups[pr] = map[uint32][]uint32{}
		}
		b := id / uint32(p.cand.Options.DocsPerLeaf)
		groups[pr][b] = append(groups[pr][b], id)
	}
	emit := func(r format.Record, ids []uint32, old format.DirEntry) (format.DirEntry, error) {
		d, err := p.encode(r)
		if err != nil {
			return format.DirEntry{}, err
		}
		e := entry(index.DocKey(ids[0]), index.DocKey(ids[len(ids)-1]), d)
		if e != old {
			p.plan.Counters.LeavesEncoded++
		}
		return e, nil
	}
	for _, pr := range sortedKeys(groups) {
		if oldStats != nil {
			p.cand.QueryStats[pr] = map[uint32]format.DirEntry{}
		}
		p.cand.QueryValues[pr] = map[uint32]format.DirEntry{}
		p.cand.FragmentRefs[pr] = map[uint32]format.DirEntry{}
		for _, b := range bucketKeys(groups[pr]) {
			ids := groups[pr][b]
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			q := &format.QueryValues{Profile: pr}
			r := &format.FragmentRefs{Profile: pr}
			stats := &format.QueryStats{Profile: pr}
			sorts := map[string]*format.SortValues{}
			sortIDs := map[string][]uint32{}
			var prev uint32
			for _, id := range ids {
				doc := p.cand.Docs[id]
				delta := id - prev
				prev = id
				q.Docs = append(q.Docs, delta)
				q.URLs = append(q.URLs, doc.URL)
				q.WordCounts = append(q.WordCounts, doc.Analysis.WordCount)
				stats.Docs = append(stats.Docs, delta)
				stats.WordCounts = append(stats.WordCounts, doc.Analysis.WordCount)
				r.Docs = append(r.Docs, delta)
				r.Digests = append(r.Digests, doc.Fragment.Digest)
				r.StoredSizes = append(r.StoredSizes, doc.Fragment.StoredSize)
				r.DecodedSizes = append(r.DecodedSizes, doc.Fragment.DecodedSize)
				for _, f := range sortFields(doc.Extraction) {
					v := sorts[f.Field]
					if v == nil {
						v = &format.SortValues{Profile: pr, Field: f.Field, Type: f.Type}
						sorts[f.Field] = v
					}
					if v.Type != f.Type {
						return &Error{CodeSortTypeConflict, fmt.Errorf("sort field %q mixes types", f.Field)}
					}
					v.Values = append(v.Values, f.Value)
					sortIDs[f.Field] = append(sortIDs[f.Field], id)
				}
			}
			var err error
			if oldStats != nil {
				if p.cand.QueryStats[pr][b], err = emit(stats, ids, oldStats[pr][b]); err != nil {
					return err
				}
			}
			if p.cand.QueryValues[pr][b], err = emit(q, ids, oldQ[pr][b]); err != nil {
				return err
			}
			if p.cand.FragmentRefs[pr][b], err = emit(r, ids, oldR[pr][b]); err != nil {
				return err
			}
			for _, field := range sortedKeys(sorts) {
				v, sids := sorts[field], sortIDs[field]
				prev = 0
				for _, id := range sids {
					v.Docs = append(v.Docs, id-prev)
					prev = id
				}
				if p.cand.SortValues == nil {
					p.cand.SortValues = map[string]map[string]map[uint32]format.DirEntry{}
				}
				if p.cand.SortValues[pr] == nil {
					p.cand.SortValues[pr] = map[string]map[uint32]format.DirEntry{}
				}
				if p.cand.SortValues[pr][field] == nil {
					p.cand.SortValues[pr][field] = map[uint32]format.DirEntry{}
				}
				if p.cand.SortValues[pr][field][b], err = emit(v, sids, oldS[pr][field][b]); err != nil {
					return err
				}
			}
		}
	}
	p.cand.DocValues = map[uint32]format.DirEntry{}
	return nil
}

func bucketKeys[V any](m map[uint32]V) []uint32 {
	keys := make([]uint32, 0, len(m))
	for b := range m {
		keys = append(keys, b)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}

// columnDirectory groups by logical bucket rather than ordinal position.
// Sparse high IDs create only occupied groups at each level.
func (p *preparer) columnDirectory(leaves map[uint32]format.DirEntry) (format.Descriptor, error) {
	if len(leaves) == 0 {
		return format.Descriptor{}, fmt.Errorf("build: empty column tree")
	}
	nodes := leaves
	fan := uint32(p.cand.Options.Fanout)
	for {
		keys := bucketKeys(nodes)
		if keys[len(keys)-1] < fan {
			es := make([]format.DirEntry, 0, len(keys))
			for _, k := range keys {
				es = append(es, nodes[k])
			}
			p.plan.Counters.DirectoriesEncoded++
			return p.encode(&format.Directory{Entries: es})
		}
		groups := map[uint32][]format.DirEntry{}
		for _, k := range keys {
			groups[k/fan] = append(groups[k/fan], nodes[k])
		}
		parents := map[uint32]format.DirEntry{}
		for _, k := range bucketKeys(groups) {
			es := groups[k]
			d, err := p.encode(&format.Directory{Entries: es})
			if err != nil {
				return d, err
			}
			p.plan.Counters.DirectoriesEncoded++
			parents[k] = entry(es[0].Low, es[len(es)-1].High, d)
		}
		nodes = parents
	}
}

// CheckColumns validates column membership and values against live records and
// returns the query, fragment-reference and per-field sort directory roots.
// Retained v1 states return empty maps.
func CheckColumns(st *state.State) (query, refs map[string]format.Descriptor, sorts map[string]map[string]format.Descriptor, err error) {
	query, refs = map[string]format.Descriptor{}, map[string]format.Descriptor{}
	sorts = map[string]map[string]format.Descriptor{}
	if err = st.Validate(); err != nil {
		return nil, nil, nil, &Error{CodeInvalidState, err}
	}
	if st.QueryValues == nil {
		return query, refs, sorts, nil
	}
	if _, err = SortTypes(st.Docs); err != nil {
		return nil, nil, nil, err
	}
	p := validationPreparer(st)
	query, refs, sorts, err = checkColumns(p, st)
	if err != nil {
		return nil, nil, nil, err
	}
	if err = p.checkEncodedInventory(); err != nil {
		return nil, nil, nil, err
	}
	return query, refs, sorts, nil
}

// checkColumns derives leaves into scratch maps; documents and inventory stay read-only.
func checkColumns(p *preparer, st *state.State) (query, refs map[string]format.Descriptor, sorts map[string]map[string]format.Descriptor, err error) {
	query, refs = map[string]format.Descriptor{}, map[string]format.Descriptor{}
	sorts = map[string]map[string]format.Descriptor{}
	if st.QueryValues == nil {
		return query, refs, sorts, nil
	}
	if err = checkDocuments(st); err != nil {
		return nil, nil, nil, err
	}
	if err = p.columns(); err != nil {
		return nil, nil, nil, err
	}
	if !reflect.DeepEqual(p.cand.QueryStats, st.QueryStats) || !reflect.DeepEqual(p.cand.QueryValues, st.QueryValues) || !reflect.DeepEqual(p.cand.FragmentRefs, st.FragmentRefs) || !reflect.DeepEqual(p.cand.SortValues, st.SortValues) {
		return nil, nil, nil, &Error{CodeInvalidState, fmt.Errorf("column leaves do not match live records")}
	}
	p.statsRoots = map[string]format.Descriptor{}
	for _, pr := range sortedKeys(st.QueryStats) {
		if p.statsRoots[pr], err = p.columnDirectory(st.QueryStats[pr]); err != nil {
			return nil, nil, nil, err
		}
	}
	for _, pr := range sortedKeys(st.QueryValues) {
		if query[pr], err = p.columnDirectory(st.QueryValues[pr]); err != nil {
			return nil, nil, nil, err
		}
		if refs[pr], err = p.columnDirectory(st.FragmentRefs[pr]); err != nil {
			return nil, nil, nil, err
		}
		if len(st.SortValues[pr]) > 0 {
			sorts[pr] = map[string]format.Descriptor{}
			for _, field := range sortedKeys(st.SortValues[pr]) {
				if sorts[pr][field], err = p.columnDirectory(st.SortValues[pr][field]); err != nil {
					return nil, nil, nil, err
				}
			}
		}
	}
	return query, refs, sorts, nil
}

// Recomputed directories remain live even when their root was reused.
func (p *preparer) checkEncodedInventory() error {
	for path, b := range p.encoded {
		if size, ok := p.cand.Inventory[path]; !ok || size != uint32(len(b)) {
			return &Error{CodeInvalidState, fmt.Errorf("reachable rebuilt object %s missing or mis-sized in inventory", path)}
		}
	}
	return nil
}

// checkExactInventory requires checkPostings's rebuilt callback to return true
// for every leaf, after complete posting/column/root derivation.
func (p *preparer) checkExactInventory() error {
	st := p.cand
	want := make(map[string]uint32, len(p.encoded)+len(st.Docs)+len(st.Client)+1)
	for path, data := range p.encoded {
		want[path] = uint32(len(data))
	}
	for _, document := range st.Docs {
		want[document.Fragment.Path()] = document.Fragment.StoredSize
	}
	for _, asset := range st.Client {
		want[asset.Path] = asset.Size
	}
	want[st.Manifest.Path] = st.Manifest.Size
	if len(want) != len(st.Inventory) {
		return &Error{CodeInvalidState, fmt.Errorf("inventory contains %d paths, complete live closure %d", len(st.Inventory), len(want))}
	}
	for path, size := range want {
		if st.Inventory[path] != size {
			return &Error{CodeInvalidState, fmt.Errorf("inventory dependency %s absent or wrongly sized", path)}
		}
	}
	return nil
}

func checkDocuments(st *state.State) error {
	for id, d := range st.Docs {
		u := &Upsert{SourceKey: d.SourceKey, URL: d.URL, Title: d.Title, Extraction: d.Extraction}
		if d.Fingerprint != Fingerprint(*u) {
			return &Error{CodeInvalidState, fmt.Errorf("document %d fingerprint", id)}
		}
		_, frag, err := format.Encode(fragment(id, u))
		if err != nil || frag != d.Fragment || st.Inventory[frag.Path()] != frag.StoredSize {
			return &Error{CodeInvalidState, fmt.Errorf("document %d fragment does not match its record: %v", id, err)}
		}
	}
	return nil
}
