package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordBucket struct {
	Route   state.RecordRoute
	Low     uint32
	Options index.Options
	Blocks  []index.PostingBlock
}
type RecordBucketChange struct {
	Route    state.RecordRoute
	Old, New []index.PostingBlock
}
type RecordBucketPlan struct {
	BucketChanges                   []RecordBucketChange
	Delta                           state.RecordDelta
	Documents                       RecordDocumentReport
	DocumentsLoaded, BucketsRebuilt uint64
	Files                           map[string][]byte
	Cost                            state.RecordCost
}

func bucketRecordKey(route state.RecordRoute, low uint32) string {
	return fmt.Sprintf("bucket/%s/%08x", termRecordKey(route), low)
}
func LoadRecordBucket(ctx context.Context, store state.RecordStore, root string, route state.RecordRoute, low uint32, opt index.Options) (*RecordBucket, state.RecordCost, error) {
	b, cost, err := store.Get(ctx, root, bucketRecordKey(route, low))
	if err != nil {
		return nil, cost, err
	}
	var c RecordBucket
	if err = json.Unmarshal(b, &c); err != nil {
		return nil, cost, err
	}
	if c.Route != route || c.Low != low || c.Options != opt || len(c.Blocks) == 0 {
		return nil, cost, fmt.Errorf("incompatible bucket checkpoint")
	}
	var last uint32
	for i := range c.Blocks {
		block := &c.Blocks[i]
		decoded, e := format.DecodeRecord(block.Descriptor, block.Stored)
		if e != nil {
			return nil, cost, e
		}
		leaf, ok := decoded.(*format.PostingsLeaf)
		if !ok || leaf.Profile != route.Profile || leaf.Analyser != analysis.AnalyserVersion || len(leaf.Terms) != 1 || leaf.Terms[0].Key != route.Term || len(leaf.Terms[0].Docs) == 0 {
			return nil, cost, fmt.Errorf("invalid bucket block")
		}
		var high uint64
		for _, doc := range leaf.Terms[0].Docs {
			high += uint64(doc.DocDelta)
		}
		if block.Low < low || uint64(block.High) >= uint64(low)+uint64(opt.DocsPerLeaf) || block.Low != leaf.Terms[0].Docs[0].DocDelta || high != uint64(block.High) || (i > 0 && block.Low <= last) {
			return nil, cost, fmt.Errorf("invalid bucket bounds")
		}
		last = block.High
		block.Leaf = leaf
	}
	return &c, cost, nil
}
func recordRouteTerm(docs []index.FieldDocument, route state.RecordRoute) (format.TermPostings, error) {
	selected := make([]index.Analysed, 0, len(docs))
	for _, d := range docs {
		found := false
		for _, f := range d.Fields {
			if f.Name == route.Field {
				selected = append(selected, index.Analysed{ID: d.ID, Analysis: f.Analysis})
				found = true
			}
		}
		if !found {
			return format.TermPostings{}, fmt.Errorf("member field missing")
		}
	}
	terms, err := index.Postings(selected)
	if err != nil {
		return format.TermPostings{}, err
	}
	for _, t := range terms {
		if t.Key == route.Term {
			return t, nil
		}
	}
	return format.TermPostings{}, fmt.Errorf("member term missing")
}

// PrepareRecordBuckets rebuilds only numeric buckets containing changed IDs.
// It returns leaves, not a complete wrapper/directory/manifest generation.
func PrepareRecordBuckets(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options) (RecordBucketPlan, error) {
	p := RecordBucketPlan{Files: map[string][]byte{}}
	if opt.LeafBytes < 1 || opt.LeafBytes > format.MaxDecodedSize || opt.DocsPerLeaf < 1 || opt.DocsPerLeaf > 1<<16 || opt.Fanout < 2 || opt.Fanout > 4096 {
		return p, fmt.Errorf("invalid bucket options")
	}
	config, _ := json.Marshal(opt)
	prior, cost, err := store.Get(ctx, parent.Root(), "config/bucket-options")
	p.Cost = cost
	if err == nil && !bytes.Equal(prior, config) {
		return p, fmt.Errorf("bucket options require migration")
	}
	if err != nil && (!errors.Is(err, state.ErrRecordMissing) || parent.Root() != "") {
		return p, fmt.Errorf("bucket configuration missing or corrupt")
	}
	delta, report, err := PrepareRecordDocuments(ctx, store, parent, changes, metadata)
	p.Documents = report
	if err != nil {
		return p, err
	}
	updates := []state.RecordChange{{Key: "config/bucket-options", Value: config}}
	for _, change := range report.Routing.RouteChanges {
		route := change.Route
		if route.Term == "" {
			continue
		}
		lows := map[uint32]bool{}
		for _, id := range change.IDs {
			lows[id/uint32(opt.DocsPerLeaf)*uint32(opt.DocsPerLeaf)] = true
		}
		ordered := make([]uint32, 0, len(lows))
		for low := range lows {
			ordered = append(ordered, low)
		}
		sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
		for _, low := range ordered {
			previous, c, e := LoadRecordBucket(ctx, store, parent.Root(), route, low, opt)
			p.Cost.NodesRead += c.NodesRead
			if e != nil && !errors.Is(e, state.ErrRecordMissing) {
				return p, e
			}
			high64 := uint64(low) + uint64(opt.DocsPerLeaf) - 1
			if high64 > math.MaxUint32 {
				high64 = math.MaxUint32
			}
			docs, reads, e := loadRecordRouteRange(ctx, store, delta.Root(), route, metadata, low, uint32(high64))
			p.Cost.NodesRead += reads.Cost.NodesRead
			p.DocumentsLoaded += reads.DocumentsRead
			if e != nil {
				return p, e
			}
			p.BucketsRebuilt++
			change := RecordBucketChange{Route: route}
			if previous != nil {
				change.Old = previous.Blocks
			}
			if len(docs) == 0 {
				p.BucketChanges = append(p.BucketChanges, change)
				updates = append(updates, state.RecordChange{Key: bucketRecordKey(route, low), Delete: true})
				continue
			}
			term, e := recordRouteTerm(docs, route)
			if e != nil {
				return p, e
			}
			blocks, e := index.PartitionPostings(analysis.AnalyserVersion, route.Profile, term, opt.LeafBytes, opt.DocsPerLeaf)
			if e != nil {
				return p, e
			}
			change.New = blocks
			p.BucketChanges = append(p.BucketChanges, change)
			old := map[string]bool{}
			if previous != nil {
				for _, block := range previous.Blocks {
					old[block.Descriptor.Path()] = true
				}
			}
			for _, block := range blocks {
				if !old[block.Descriptor.Path()] {
					p.Files[block.Descriptor.Path()] = block.Stored
				}
			}
			data, e := json.Marshal(RecordBucket{Route: route, Low: low, Options: opt, Blocks: blocks})
			if e != nil {
				return p, e
			}
			updates = append(updates, state.RecordChange{Key: bucketRecordKey(route, low), Value: data})
		}
	}
	p.Delta, cost, err = store.ExtendDelta(ctx, delta, updates)
	p.Cost.NodesRead += cost.NodesRead
	p.Cost.NodesWritten += cost.NodesWritten
	return p, err
}
