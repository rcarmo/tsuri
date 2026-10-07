package build

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordTermPlan struct {
	Delta                                        state.RecordDelta
	Documents                                    RecordDocumentReport
	TermsRebuilt, DocumentsLoaded, BlocksEncoded uint64
	Files                                        map[string][]byte
	Cost                                         state.RecordCost
}

func termRecordKey(r state.RecordRoute) string {
	part := func(s string) string { return hex.EncodeToString([]byte(s)) }
	return "term/" + part(r.Profile) + "/" + part(r.Field) + "/" + part(r.Term)
}

// LoadRecordTerm checks checkpoint identity and decodes its canonical blocks.
// The assembler validates block bounds and rebuilds the wrapper before reuse.
func LoadRecordTerm(ctx context.Context, store state.RecordStore, root string, route state.RecordRoute, opt index.Options) (*index.HotPostingCheckpoint, state.RecordCost, error) {
	b, cost, err := store.Get(ctx, root, termRecordKey(route))
	if err != nil {
		return nil, cost, err
	}
	var c index.HotPostingCheckpoint
	if err = json.Unmarshal(b, &c); err != nil {
		return nil, cost, err
	}
	if c.Options != opt || c.Analyser != analysis.AnalyserVersion || c.Profile != route.Profile || c.Key != route.Term || c.Tree == nil || len(c.Blocks) == 0 {
		return nil, cost, fmt.Errorf("incompatible private term checkpoint")
	}
	// Decode persisted bytes rather than trust JSON's reconstructed codec markers.
	for i := range c.Blocks {
		block := &c.Blocks[i]
		decoded, e := format.DecodeRecord(block.Descriptor, block.Stored)
		if e != nil {
			return nil, cost, e
		}
		leaf, ok := decoded.(*format.PostingsLeaf)
		if !ok {
			return nil, cost, fmt.Errorf("private term block kind")
		}
		block.Leaf = leaf
	}
	return &c, cost, nil
}

// PrepareRecordTerms is an intermediate term-only preparation path, not a
// complete public generation. It does not publish or rebuild unrelated terms.
func PrepareRecordTerms(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options) (RecordTermPlan, error) {
	plan := RecordTermPlan{Files: map[string][]byte{}}
	if opt.LeafBytes < 1 || opt.LeafBytes > format.MaxDecodedSize || opt.DocsPerLeaf < 1 || opt.DocsPerLeaf > 1<<16 || opt.Fanout < 2 || opt.Fanout > 4096 {
		return plan, fmt.Errorf("invalid routed term options")
	}
	config, _ := json.Marshal(opt)
	prior, cost, err := store.Get(ctx, parent.Root(), "config/term-options")
	plan.Cost = cost
	if err == nil && !bytes.Equal(prior, config) {
		return plan, fmt.Errorf("term options require migration")
	}
	if err != nil && !errors.Is(err, state.ErrRecordMissing) {
		return plan, err
	}
	if errors.Is(err, state.ErrRecordMissing) && parent.Root() != "" {
		return plan, fmt.Errorf("term configuration missing; explicit migration required")
	}
	delta, report, err := PrepareRecordDocuments(ctx, store, parent, changes, metadata)
	plan.Documents = report
	if err != nil {
		return plan, err
	}
	updates := []state.RecordChange{{Key: "config/term-options", Value: config}}
	for _, route := range report.Routing.Routes {
		if route.Term == "" {
			continue
		}
		if err = ctx.Err(); err != nil {
			return plan, err
		}
		previous, c, e := LoadRecordTerm(ctx, store, parent.Root(), route, opt)
		plan.Cost.NodesRead += c.NodesRead
		if e != nil && !errors.Is(e, state.ErrRecordMissing) {
			return plan, e
		}
		docs, reads, e := LoadRecordRoute(ctx, store, delta.Root(), route, metadata)
		plan.Cost.NodesRead += reads.Cost.NodesRead
		plan.DocumentsLoaded += reads.DocumentsRead
		if e != nil {
			return plan, e
		}
		if len(docs) == 0 {
			updates = append(updates, state.RecordChange{Key: termRecordKey(route), Delete: true})
			continue
		}
		selected := make([]index.Analysed, 0, len(docs))
		for _, d := range docs {
			for _, f := range d.Fields {
				if f.Name == route.Field {
					selected = append(selected, index.Analysed{ID: d.ID, Analysis: f.Analysis})
				}
			}
		}
		terms, e := index.Postings(selected)
		if e != nil {
			return plan, e
		}
		var matched *format.TermPostings
		for i := range terms {
			if terms[i].Key == route.Term {
				matched = &terms[i]
				break
			}
		}
		if matched == nil {
			return plan, fmt.Errorf("reverse member has no matching term")
		}
		checkpoint, e := index.AssemblePostingsIncremental(analysis.AnalyserVersion, route.Profile, *matched, opt, previous)
		if e != nil {
			return plan, e
		}
		for path, data := range checkpoint.Tree.Files {
			plan.Files[path] = data
		}
		plan.TermsRebuilt++
		plan.BlocksEncoded += uint64(checkpoint.BlocksEncoded)
		// Retain immutable canonical blocks; newly staged Files are not durable state.
		checkpoint.Tree = &index.PostingTree{Root: checkpoint.Tree.Root}
		checkpoint.BlocksEncoded = 0
		b, e := json.Marshal(checkpoint)
		if e != nil {
			return plan, e
		}
		updates = append(updates, state.RecordChange{Key: termRecordKey(route), Value: b})
	}
	plan.Delta, cost, err = store.ExtendDelta(ctx, delta, updates)
	plan.Cost.NodesRead += cost.NodesRead
	plan.Cost.NodesWritten += cost.NodesWritten
	return plan, err
}
