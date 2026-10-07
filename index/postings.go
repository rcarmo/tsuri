// Package index builds Tsuri index objects from analysed documents.
package index

import (
	"fmt"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// Analysed is one document's ID and analysis.
type Analysed struct {
	ID       uint32
	Analysis analysis.Analysis
}

type postingOccurrence struct {
	id, words     uint32
	weight, flags uint8
	surface       string
	position      uint32
}

// Postings preserves every distinct occurrence; only fully identical rows merge.
func Postings(docs []Analysed) ([]format.TermPostings, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	version, profile := docs[0].Analysis.Version, docs[0].Analysis.Profile
	byKey := map[string][]postingOccurrence{}
	seen := map[uint32]bool{}
	for _, d := range docs {
		if d.Analysis.Version != version || d.Analysis.Profile != profile {
			return nil, fmt.Errorf("document %d analysed as %s/%s, others as %s/%s", d.ID, d.Analysis.Version, d.Analysis.Profile, version, profile)
		}
		if seen[d.ID] {
			return nil, fmt.Errorf("duplicate document ID %d", d.ID)
		}
		seen[d.ID] = true
		for _, term := range d.Analysis.Terms {
			flags, err := termFlags(term)
			if err != nil {
				return nil, fmt.Errorf("document %d: %w", d.ID, err)
			}
			if term.Position >= d.Analysis.WordCount {
				return nil, fmt.Errorf("document %d: position %d outside %d words", d.ID, term.Position, d.Analysis.WordCount)
			}
			byKey[term.Key] = append(byKey[term.Key], postingOccurrence{id: d.ID, words: d.Analysis.WordCount, weight: term.Weight, flags: flags, surface: term.Surface, position: term.Position})
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]format.TermPostings, 0, len(keys))
	for _, key := range keys {
		out = append(out, postingTerm(key, byKey[key]))
	}
	return out, nil
}

func postingTerm(key string, rows []postingOccurrence) format.TermPostings {
	slices.SortFunc(rows, func(a, b postingOccurrence) int {
		if a.id != b.id {
			if a.id < b.id {
				return -1
			}
			return 1
		}
		if a.weight != b.weight {
			return int(a.weight) - int(b.weight)
		}
		if a.flags != b.flags {
			return int(a.flags) - int(b.flags)
		}
		if a.surface != b.surface {
			if a.surface < b.surface {
				return -1
			}
			return 1
		}
		if a.position < b.position {
			return -1
		}
		if a.position > b.position {
			return 1
		}
		return 0
	})
	rows = slices.Compact(rows)
	surfaceSet := map[string]bool{}
	for _, row := range rows {
		surfaceSet[row.surface] = true
	}
	surfaces := make([]string, 0, len(surfaceSet))
	for surface := range surfaceSet {
		surfaces = append(surfaces, surface)
	}
	sort.Strings(surfaces)
	surfaceIndex := map[string]uint32{}
	for i, surface := range surfaces {
		surfaceIndex[surface] = uint32(i)
	}
	documentCount := 0
	for i, row := range rows {
		if i == 0 || row.id != rows[i-1].id {
			documentCount++
		}
	}
	term := format.TermPostings{Key: key, Surfaces: surfaces, Docs: make([]format.DocPosting, 0, documentCount)}
	var previousID uint32
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && rows[end].id == rows[start].id {
			end++
		}
		doc := format.DocPosting{DocDelta: rows[start].id - previousID, WordCount: rows[start].words}
		for runStart := start; runStart < end; {
			runEnd := runStart + 1
			first := rows[runStart]
			for runEnd < end && rows[runEnd].weight == first.weight && rows[runEnd].flags == first.flags && rows[runEnd].surface == first.surface {
				runEnd++
			}
			positions := make([]uint32, runEnd-runStart)
			var previous uint32
			for i, row := range rows[runStart:runEnd] {
				positions[i] = row.position - previous
				previous = row.position
			}
			doc.Runs = append(doc.Runs, format.Run{Weight: first.weight, Flags: first.flags, Surface: surfaceIndex[first.surface], Positions: positions})
			runStart = runEnd
		}
		term.Docs = append(term.Docs, doc)
		previousID = rows[start].id
		start = end
	}
	return term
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
