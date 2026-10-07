package index

import (
	"fmt"
	"slices"

	"gitea.local/rcarmo/tsuri/format"
)

// columns partitions each profile by fixed logical document-ID buckets.
func (b *builder) columns(profile string, values []format.DocValue) (format.Descriptor, format.Descriptor, error) {
	query, refs := map[uint32]format.DirEntry{}, map[uint32]format.DirEntry{}
	for i := 0; i < len(values); {
		bucket := uint32(uint64(values[i].DocID) / uint64(b.opt.DocsPerLeaf))
		end := i + 1
		for end < len(values) && uint32(uint64(values[end].DocID)/uint64(b.opt.DocsPerLeaf)) == bucket {
			end++
		}
		leaf := values[i:end]
		q := &format.QueryValues{Profile: profile}
		r := &format.FragmentRefs{Profile: profile}
		var prev uint32
		for _, v := range leaf {
			delta := v.DocID - prev
			prev = v.DocID
			q.Docs = append(q.Docs, delta)
			q.URLs = append(q.URLs, v.URL)
			q.WordCounts = append(q.WordCounts, v.WordCount)
			r.Docs = append(r.Docs, delta)
			r.Digests = append(r.Digests, v.Fragment)
			r.StoredSizes = append(r.StoredSizes, v.FragStored)
			r.DecodedSizes = append(r.DecodedSizes, v.FragSize)
		}
		low, high := DocKey(leaf[0].DocID), DocKey(leaf[len(leaf)-1].DocID)
		var err error
		if query[bucket], err = b.entry(low, high, q); err != nil {
			return format.Descriptor{}, format.Descriptor{}, err
		}
		if refs[bucket], err = b.entry(low, high, r); err != nil {
			return format.Descriptor{}, format.Descriptor{}, err
		}
		i = end
	}
	q, err := b.columnDirectory(query)
	if err != nil {
		return q, format.Descriptor{}, err
	}
	r, err := b.columnDirectory(refs)
	return q, r, err
}

func (b *builder) queryStats(profile string, values []format.DocValue) (format.Descriptor, error) {
	root, _, _, err := b.queryStatsIncremental(profile, values, nil, nil)
	return root, err
}

func (b *builder) queryStatsIncremental(profile string, values []format.DocValue, previous map[uint32]format.DirEntry, oldLengths []FieldLength) (format.Descriptor, map[uint32]format.DirEntry, int, error) {
	old := map[uint32][]FieldLength{}
	for _, length := range oldLengths {
		bucket := length.ID / uint32(b.opt.DocsPerLeaf)
		old[bucket] = append(old[bucket], length)
	}
	encoded := 0
	nodes := map[uint32]format.DirEntry{}
	for i := 0; i < len(values); {
		bucket := values[i].DocID / uint32(b.opt.DocsPerLeaf)
		end := i + 1
		for end < len(values) && values[end].DocID/uint32(b.opt.DocsPerLeaf) == bucket {
			end++
		}
		lengths := make([]FieldLength, end-i)
		for j, v := range values[i:end] {
			lengths[j] = FieldLength{ID: v.DocID, Words: v.WordCount}
		}
		if prior, ok := previous[bucket]; ok && slices.Equal(lengths, old[bucket]) {
			nodes[bucket] = prior
			i = end
			continue
		}
		q := &format.QueryStats{Profile: profile}
		var prev uint32
		for _, v := range values[i:end] {
			q.Docs = append(q.Docs, v.DocID-prev)
			prev = v.DocID
			q.WordCounts = append(q.WordCounts, v.WordCount)
		}
		entry, err := b.entry(DocKey(values[i].DocID), DocKey(values[end-1].DocID), q)
		if err != nil {
			return format.Descriptor{}, nil, 0, err
		}
		encoded++
		nodes[bucket] = entry
		i = end
	}
	root, err := b.columnDirectory(nodes)
	return root, nodes, encoded, err
}

func columnBucketKeys(nodes map[uint32]format.DirEntry) []uint32 {
	keys := make([]uint32, 0, len(nodes))
	for k := range nodes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// columnDirectory groups occupied logical buckets, without allocating gaps.
// A uint32 bucket needs at most 32 directory levels with fanout two.
func (b *builder) columnDirectory(nodes map[uint32]format.DirEntry) (format.Descriptor, error) {
	return b.numericDirectory(nodes, false)
}

// numericDirectory may promote unary hot-block groups. The root is a directory.
func (b *builder) numericDirectory(nodes map[uint32]format.DirEntry, promoteUnary bool) (format.Descriptor, error) {
	if len(nodes) == 0 {
		return format.Descriptor{}, fmt.Errorf("index: empty column tree")
	}
	fan := uint64(b.opt.Fanout)
	for {
		if promoteUnary && len(nodes) == 1 {
			for _, entry := range nodes {
				return b.put(&format.Directory{Entries: []format.DirEntry{entry}})
			}
		}
		keys := columnBucketKeys(nodes)
		if uint64(keys[len(keys)-1]) < fan {
			entries := make([]format.DirEntry, 0, len(keys))
			for _, k := range keys {
				entries = append(entries, nodes[k])
			}
			return b.put(&format.Directory{Entries: entries})
		}
		groups := map[uint32][]format.DirEntry{}
		for _, k := range keys {
			parent := uint32(uint64(k) / fan)
			groups[parent] = append(groups[parent], nodes[k])
		}
		parents := map[uint32]format.DirEntry{}
		for k, entries := range groups {
			if promoteUnary && len(entries) == 1 {
				parents[k] = entries[0]
				continue
			}
			e, err := b.entry(entries[0].Low, entries[len(entries)-1].High, &format.Directory{Entries: entries})
			if err != nil {
				return format.Descriptor{}, err
			}
			parents[k] = e
		}
		nodes = parents
	}
}
