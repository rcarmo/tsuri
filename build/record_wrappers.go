package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordWrapper struct {
	Root      format.Descriptor
	Directory format.Descriptor
	DF        uint32
}
type RecordWrapperPlan struct {
	Buckets        RecordBucketPlan
	Delta          state.RecordDelta
	Files          map[string][]byte
	DirectoryReads uint64
}

func wrapperKey(route state.RecordRoute) string { return "wrapper/" + termRecordKey(route) }

// PrepareRecordWrappers assembles complete term closures from bucket changes.
// source must read previously staged/published immutable directory objects.
func PrepareRecordWrappers(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, source index.NumericObjectSource) (RecordWrapperPlan, error) {
	p := RecordWrapperPlan{}
	b, err := PrepareRecordBuckets(ctx, store, parent, changes, metadata, opt)
	p.Buckets = b
	p.Files = b.Files
	if err != nil {
		return p, err
	}
	grouped := map[state.RecordRoute][]RecordBucketChange{}
	for _, c := range b.BucketChanges {
		grouped[c.Route] = append(grouped[c.Route], c)
	}
	updates := []state.RecordChange{}
	for route, changed := range grouped {
		prior := RecordWrapper{}
		data, _, e := store.Get(ctx, parent.Root(), wrapperKey(route))
		if e == nil {
			if e = json.Unmarshal(data, &prior); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		df := int64(prior.DF)
		entries := map[uint32]*format.DirEntry{}
		for _, c := range changed {
			for _, block := range c.Old {
				entries[block.Low] = nil
				df -= int64(len(block.Leaf.Terms[0].Docs))
			}
			for _, block := range c.New {
				d := block.Descriptor
				entry := format.DirEntry{Low: index.DocKey(block.Low), High: index.DocKey(block.High), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
				entries[block.Low] = &entry
				df += int64(len(block.Leaf.Terms[0].Docs))
			}
		}
		if df < 0 || df > math.MaxUint32 {
			return p, fmt.Errorf("invalid delta DF")
		}
		next, e := index.UpdateNumericDirectory(ctx, prior.Directory, entries, opt.Fanout, source)
		if e != nil {
			return p, e
		}
		p.DirectoryReads += next.NodesRead
		if df == 0 {
			if next.Root.Digest != "" {
				return p, fmt.Errorf("nonempty zero-DF tree")
			}
			updates = append(updates, state.RecordChange{Key: wrapperKey(route), Delete: true})
			continue
		}
		if next.Root.Digest == "" {
			return p, fmt.Errorf("missing positive-DF directory")
		}
		for path, data := range next.Files {
			p.Files[path] = data
		}
		d := next.Root
		bytes, root, e := format.Encode(&format.PostingsRoot{Analyser: analysis.AnalyserVersion, Profile: route.Profile, Key: route.Term, DF: uint32(df), Blocks: format.PostingsDirectory{Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}})
		if e != nil {
			return p, e
		}
		if root != prior.Root {
			p.Files[root.Path()] = bytes
		}
		record, e := json.Marshal(RecordWrapper{Root: root, Directory: d, DF: uint32(df)})
		if e != nil {
			return p, e
		}
		updates = append(updates, state.RecordChange{Key: wrapperKey(route), Value: record})
	}
	p.Delta, _, err = store.ExtendDelta(ctx, b.Delta, updates)
	return p, err
}
