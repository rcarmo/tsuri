package index

import (
	"context"
	"math"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// A full build owns these compact occurrences instead of retaining the public
// analysis structs (which repeat origin/kind strings). Strings remain immutable;
// the packed arrays own all mutable storage and do not borrow caller slices.
type packedTerm struct {
	key, surface  string
	position      uint32
	weight, flags uint8
}
type packedFieldDocument struct {
	id, words uint32
	terms     []packedTerm
}

func packFieldDocument(id uint32, a analysis.Analysis) (packedFieldDocument, error) {
	if uint64(len(a.Terms)) > math.MaxUint32 {
		return packedFieldDocument{}, invalid(format.CodeOverflow, "too many occurrences")
	}
	p := packedFieldDocument{id: id, words: a.WordCount, terms: make([]packedTerm, len(a.Terms))}
	for i, t := range a.Terms {
		flags, err := termFlags(t)
		if err != nil {
			return packedFieldDocument{}, err
		}
		p.terms[i] = packedTerm{key: t.Key, surface: t.Surface, position: t.Position, weight: t.Weight, flags: flags}
	}
	return p, nil
}

func (t packedTerm) analysisTerm() analysis.Term {
	origin := "body"
	switch t.flags & 3 {
	case format.OriginHeading:
		origin = "heading"
	case format.OriginAttribute:
		origin = "attribute"
	}
	kind := analysis.KindWord
	switch t.flags & 12 {
	case format.KindCompound:
		kind = analysis.KindCompound
	case format.KindEmoji:
		kind = analysis.KindEmoji
	}
	return analysis.Term{Key: t.key, Surface: t.surface, Position: t.position, Weight: t.weight, Origin: origin, Kind: kind, Variant: t.flags&format.FlagVariant != 0}
}

func buildPackedProfileTerms(ctx context.Context, profile string, names []string, fields [][]packedFieldDocument) (tree.Result, error) {
	var count uint64
	for _, field := range fields {
		for _, doc := range field {
			count += uint64(len(doc.terms))
		}
	}
	if count > uint64(int(^uint(0)>>1))/12 {
		return tree.Result{}, invalid(format.CodeOverflow, "occurrence references exceed address space")
	}
	refs := make([]occurrenceRef, 0, int(count))
	for f, field := range fields {
		for d, doc := range field {
			for t := range doc.terms {
				if err := ctx.Err(); err != nil {
					return tree.Result{}, err
				}
				refs = append(refs, occurrenceRef{uint32(f), uint32(d), uint32(t)})
			}
		}
	}
	return buildTermReferences(ctx, profile, refs, func(ref occurrenceRef) TermOccurrence {
		doc := &fields[ref.field][ref.document]
		return TermOccurrence{ID: doc.id, WordCount: doc.words, Field: names[ref.field], Term: doc.terms[ref.term].analysisTerm()}
	})
}

// A bounded, profile-local dictionary shares immutable frequent words. Clearing
// a full dictionary bounds scratch even when the input vocabulary is all unique.
// Output references remain valid after eviction; only mutable arrays are owned
// separately by each document/field.
type termInterner map[string]string

const internedTermsLimit = 4096

func (words termInterner) intern(value string) string {
	if old, ok := words[value]; ok {
		return old
	}
	if len(words) == internedTermsLimit {
		clear(words)
	}
	words[value] = value
	return value
}
