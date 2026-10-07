package index

import (
	"fmt"
	"reflect"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
)

// PostingBlock is one independently owned, encoded single-key postings record.
// Low and High are its actual inclusive document-ID bounds, not bucket edges.
type PostingBlock struct {
	Low, High  uint32
	Leaf       *format.PostingsLeaf
	Descriptor format.Descriptor
	Stored     []byte
	reused     bool
}

// PartitionPostings prepares hot-key records; callers must separately publish
// the schema-gated wrapper and directory. It does not modify caller data.
func PartitionPostings(analyser, profile string, term format.TermPostings, leafBytes, docsPerLeaf int) ([]PostingBlock, error) {
	return partitionPostingsReuse(analyser, profile, term, leafBytes, docsPerLeaf, nil)
}

func partitionPostingsReuse(analyser, profile string, term format.TermPostings, leafBytes, docsPerLeaf int, previous map[uint32]PostingBlock) ([]PostingBlock, error) {
	if leafBytes <= 0 || leafBytes > format.MaxDecodedSize || docsPerLeaf <= 0 || docsPerLeaf > 65536 {
		return nil, fmt.Errorf("index: invalid postings partition options")
	}
	whole := &format.PostingsLeaf{Analyser: analyser, Profile: profile, Terms: []format.TermPostings{term}}
	if err := whole.Validate(); err != nil {
		return nil, err
	}
	ids := make([]uint32, len(term.Docs))
	var id uint32
	for i, d := range term.Docs {
		id += d.DocDelta
		ids[i] = id
	}
	var blocks []PostingBlock
	var split func(start, end int, low, high uint64) error
	split = func(start, end int, low, high uint64) error {
		if start == end {
			return nil
		}
		leaf := localPostingLeaf(analyser, profile, term, ids, start, end)
		size, err := format.PayloadSize(leaf)
		if err != nil {
			return err
		}
		if size <= leafBytes || end-start == 1 {
			if old, ok := previous[ids[start]]; ok && old.High == ids[end-1] && reflect.DeepEqual(old.Leaf, leaf) {
				blocks = append(blocks, PostingBlock{Low: ids[start], High: ids[end-1], Leaf: leaf, Descriptor: old.Descriptor, Stored: slices.Clone(old.Stored), reused: true})
				return nil
			}
			stored, desc, encodeErr := format.Encode(leaf)
			if encodeErr == nil {
				blocks = append(blocks, PostingBlock{Low: ids[start], High: ids[end-1], Leaf: leaf, Descriptor: desc, Stored: stored})
				return nil
			}
			if end-start == 1 {
				return fmt.Errorf("index: postings profile %s key %q document %d: %w", profile, term.Key, ids[start], encodeErr)
			}
			if format.CodeOf(encodeErr) != format.CodeSize {
				return encodeErr
			}
		}
		// Numeric interval midpoints preserve layout when occupied ordinals shift.
		mid := low + (high-low)/2
		cut := start + sort.Search(end-start, func(i int) bool { return uint64(ids[start+i]) >= mid })
		if err := split(start, cut, low, mid); err != nil {
			return err
		}
		return split(cut, end, mid, high)
	}
	width := uint64(docsPerLeaf)
	for start := 0; start < len(ids); {
		bucket := uint64(ids[start]) / width
		end := start + 1
		for end < len(ids) && uint64(ids[end])/width == bucket {
			end++
		}
		low, high := bucket*width, (bucket+1)*width
		if high > 1<<32 {
			high = 1 << 32
		}
		if err := split(start, end, low, high); err != nil {
			return nil, err
		}
		start = end
	}
	return blocks, nil
}

func localPostingLeaf(analyser, profile string, term format.TermPostings, ids []uint32, start, end int) *format.PostingsLeaf {
	used := map[uint32]bool{}
	for _, d := range term.Docs[start:end] {
		for _, r := range d.Runs {
			used[r.Surface] = true
		}
	}
	indices := make([]uint32, 0, len(used))
	for i := range used {
		indices = append(indices, i)
	}
	slices.Sort(indices)
	remap := make(map[uint32]uint32, len(indices))
	t := format.TermPostings{Key: term.Key, Surfaces: make([]string, len(indices)), Docs: make([]format.DocPosting, end-start)}
	for i, old := range indices {
		t.Surfaces[i] = term.Surfaces[old]
		remap[old] = uint32(i)
	}
	var previous uint32
	for i, source := range term.Docs[start:end] {
		d := source
		d.DocDelta = ids[start+i] - previous
		previous = ids[start+i]
		d.Runs = make([]format.Run, len(source.Runs))
		for j, r := range source.Runs {
			r.Surface = remap[r.Surface]
			r.Positions = slices.Clone(r.Positions)
			d.Runs[j] = r
		}
		t.Docs[i] = d
	}
	return &format.PostingsLeaf{Analyser: analyser, Profile: profile, Terms: []format.TermPostings{t}}
}
