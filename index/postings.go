// Package index builds Tsuri index objects from analysed documents.
package index

import (
	"fmt"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// Analysed is one document's ID and analysis.
type Analysed struct {
	ID       uint32
	Analysis analysis.Analysis
}

type occurrence struct {
	weight, flags uint8
	surface       string
	position      uint32
}

// Postings converts documents analysed under one analyser version and
// profile to postings terms in key order. Every term occurrence is kept;
// only occurrences equal in key, document, position, weight, flags and
// surface are merged.
func Postings(docs []Analysed) ([]format.TermPostings, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	version, profile := docs[0].Analysis.Version, docs[0].Analysis.Profile
	byKey := map[string]map[uint32]map[occurrence]bool{}
	seen := map[uint32]bool{}
	for _, d := range docs {
		if d.Analysis.Version != version || d.Analysis.Profile != profile {
			return nil, fmt.Errorf("document %d analysed as %s/%s, others as %s/%s", d.ID, d.Analysis.Version, d.Analysis.Profile, version, profile)
		}
		if seen[d.ID] {
			return nil, fmt.Errorf("duplicate document ID %d", d.ID)
		}
		seen[d.ID] = true
		for _, t := range d.Analysis.Terms {
			flags, err := termFlags(t)
			if err != nil {
				return nil, fmt.Errorf("document %d: %w", d.ID, err)
			}
			if t.Position >= d.Analysis.WordCount {
				return nil, fmt.Errorf("document %d: position %d outside %d words", d.ID, t.Position, d.Analysis.WordCount)
			}
			if byKey[t.Key] == nil {
				byKey[t.Key] = map[uint32]map[occurrence]bool{}
			}
			if byKey[t.Key][d.ID] == nil {
				byKey[t.Key][d.ID] = map[occurrence]bool{}
			}
			byKey[t.Key][d.ID][occurrence{t.Weight, flags, t.Surface, t.Position}] = true
		}
	}
	wordCount := map[uint32]uint32{}
	for _, d := range docs {
		wordCount[d.ID] = d.Analysis.WordCount
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]format.TermPostings, 0, len(keys))
	for _, k := range keys {
		out = append(out, term(k, byKey[k], wordCount))
	}
	return out, nil
}

func term(key string, docs map[uint32]map[occurrence]bool, wordCount map[uint32]uint32) format.TermPostings {
	surfaceSet := map[string]bool{}
	ids := make([]uint32, 0, len(docs))
	for id, occ := range docs {
		ids = append(ids, id)
		for o := range occ {
			surfaceSet[o.surface] = true
		}
	}
	surfaces := make([]string, 0, len(surfaceSet))
	for s := range surfaceSet {
		surfaces = append(surfaces, s)
	}
	sort.Strings(surfaces)
	index := map[string]uint32{}
	for i, s := range surfaces {
		index[s] = uint32(i)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	t := format.TermPostings{Key: key, Surfaces: surfaces}
	var prev uint32
	for _, id := range ids {
		type runKey struct {
			weight, flags uint8
			surface       uint32
		}
		groups := map[runKey][]uint32{}
		for o := range docs[id] {
			rk := runKey{o.weight, o.flags, index[o.surface]}
			groups[rk] = append(groups[rk], o.position)
		}
		runs := make([]format.Run, 0, len(groups))
		for rk, pos := range groups {
			sort.Slice(pos, func(i, j int) bool { return pos[i] < pos[j] })
			deltas := make([]uint32, len(pos))
			var p uint32
			for i, v := range pos {
				deltas[i] = v - p
				p = v
			}
			runs = append(runs, format.Run{Weight: rk.weight, Flags: rk.flags, Surface: rk.surface, Positions: deltas})
		}
		sort.Slice(runs, func(i, j int) bool {
			a, b := runs[i], runs[j]
			if a.Weight != b.Weight {
				return a.Weight < b.Weight
			}
			if a.Flags != b.Flags {
				return a.Flags < b.Flags
			}
			return a.Surface < b.Surface
		})
		t.Docs = append(t.Docs, format.DocPosting{DocDelta: id - prev, WordCount: wordCount[id], Runs: runs})
		prev = id
	}
	return t
}

func termFlags(t analysis.Term) (uint8, error) {
	var f uint8
	switch t.Origin {
	case "body":
		f = format.OriginBody
	case "heading":
		f = format.OriginHeading
	case "attribute":
		f = format.OriginAttribute
	default:
		return 0, fmt.Errorf("unknown origin %q", t.Origin)
	}
	switch t.Kind {
	case analysis.KindWord:
		f |= format.KindWordFlag
	case analysis.KindCompound:
		f |= format.KindCompoundFlag
	case analysis.KindEmoji:
		f |= format.KindEmojiFlag
	default:
		return 0, fmt.Errorf("unknown kind %q", t.Kind)
	}
	if t.Variant {
		f |= format.VariantFlag
	}
	return f, nil
}
