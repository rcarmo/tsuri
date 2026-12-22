// Package index assembles public collections on the shared tree implementation.
package index

import (
	"context"
	"math"
	"slices"
	"sort"
	"strconv"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// FieldDocument is an assigned document's analysis for one searchable field.
type FieldDocument struct {
	ID       uint32
	Analysis analysis.Analysis
}

type termDocument struct {
	words uint32
	terms []analysis.Term
}
type termGroup struct {
	documents map[uint32]*termDocument
}

func invalid(code format.Code, message string) error {
	return &format.Error{Code: code, Message: message}
}

func termFlags(term analysis.Term) (uint8, error) {
	var flags uint8
	switch term.Origin {
	case "body":
		flags = format.OriginBody
	case "heading":
		flags = format.OriginHeading
	case "attribute":
		flags = format.OriginAttribute
	default:
		return 0, invalid(format.CodeInvalid, "unknown term origin")
	}
	switch term.Kind {
	case analysis.KindWord:
		flags |= format.KindWord
	case analysis.KindCompound:
		flags |= format.KindCompound
	case analysis.KindEmoji:
		flags |= format.KindEmoji
	default:
		return 0, invalid(format.CodeInvalid, "unknown term kind")
	}
	if term.Variant {
		flags |= format.FlagVariant
	}
	return flags, nil
}

// FieldDocuments is one searchable field's documents in a profile build.
type FieldDocuments struct {
	Field     uint8
	Documents []FieldDocument
}

// TermsCollection is a profile's terms tree. All fields share it.
func TermsCollection(profile string) tree.Collection {
	return tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: profile}}
}

// BuildTerms emits the complete terms/postings closure for a single field index.
func BuildTerms(ctx context.Context, profile string, field uint8, documents []FieldDocument) (tree.Result, error) {
	return BuildProfileTerms(ctx, profile, []FieldDocuments{{Field: field, Documents: documents}})
}

type occurrenceRef struct{ field, document, term uint32 }

// BuildProfileTerms emits the complete terms/postings closure for every field of a profile.
func BuildProfileTerms(ctx context.Context, profile string, fields []FieldDocuments) (tree.Result, error) {
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	if !validName(profile) || uint64(len(fields)) > 256 {
		return tree.Result{}, invalid(format.CodeInvalid, "invalid field context")
	}
	seen := make(map[uint8]bool, len(fields))
	var count uint64
	for _, f := range fields {
		if seen[f.Field] {
			return tree.Result{}, invalid(format.CodeInvalid, "invalid field context")
		}
		seen[f.Field] = true
		if uint64(len(f.Documents)) > math.MaxUint32 {
			return tree.Result{}, invalid(format.CodeOverflow, "too many documents")
		}
		ids := make(map[uint32]bool, len(f.Documents))
		for _, doc := range f.Documents {
			if err := ctx.Err(); err != nil {
				return tree.Result{}, err
			}
			if ids[doc.ID] {
				return tree.Result{}, invalid(format.CodeDuplicate, "duplicate document ID")
			}
			ids[doc.ID] = true
			if doc.Analysis.Version != format.Analyser || doc.Analysis.Profile != profile {
				return tree.Result{}, invalid(format.CodeAnalyser, "analysis differs from field context")
			}
			if uint64(len(doc.Analysis.Terms)) > math.MaxUint32 {
				return tree.Result{}, invalid(format.CodeOverflow, "too many occurrences")
			}
			count += uint64(len(doc.Analysis.Terms))
		}
	}
	if count > uint64(int(^uint(0)>>1))/12 {
		return tree.Result{}, invalid(format.CodeOverflow, "occurrence references exceed address space")
	}
	refs := make([]occurrenceRef, 0, int(count))
	for f, field := range fields {
		for d, doc := range field.Documents {
			for t := range doc.Analysis.Terms {
				if err := ctx.Err(); err != nil {
					return tree.Result{}, err
				}
				refs = append(refs, occurrenceRef{uint32(f), uint32(d), uint32(t)})
			}
		}
	}
	occurrence := func(ref occurrenceRef) TermOccurrence {
		field := &fields[ref.field]
		doc := &field.Documents[ref.document]
		return TermOccurrence{ID: doc.ID, WordCount: doc.Analysis.WordCount, Field: field.Field, Term: doc.Analysis.Terms[ref.term]}
	}
	return buildTermReferences(ctx, profile, refs, occurrence)
}

func buildTermReferences(ctx context.Context, profile string, refs []occurrenceRef, occurrence func(occurrenceRef) TermOccurrence) (tree.Result, error) {
	sort.Slice(refs, func(i, j int) bool {
		a, b := occurrence(refs[i]), occurrence(refs[j])
		c := compareOccurrences(a, b)
		return c < 0 || c == 0 && a.ID < b.ID
	})
	objects := make(map[format.Digest]tree.Object)
	at := 0
	root, err := BuildTermsStream(ctx, profile, func() (TermOccurrence, bool, error) {
		if at == len(refs) {
			return TermOccurrence{}, false, nil
		}
		row := occurrence(refs[at])
		at++
		return row, true, nil
	}, func(object tree.Object) error { objects[object.Descriptor.Digest] = object; return nil })
	if err != nil {
		return tree.Result{}, err
	}
	return tree.Result{Root: root, Objects: objectList(objects)}, nil
}

func collectFieldTerms(ctx context.Context, profile string, documents []FieldDocument) (map[string]*termGroup, error) {
	groups := make(map[string]*termGroup)
	ids := make(map[uint32]struct{}, len(documents))
	for _, doc := range documents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, exists := ids[doc.ID]; exists {
			return nil, invalid(format.CodeDuplicate, "duplicate document ID")
		}
		ids[doc.ID] = struct{}{}
		if doc.Analysis.Version != format.Analyser || doc.Analysis.Profile != profile {
			return nil, invalid(format.CodeAnalyser, "analysis differs from field context")
		}
		for _, term := range doc.Analysis.Terms {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !validName(term.Key) || !validName(term.Surface) {
				return nil, invalid(format.CodeInvalid, "invalid retrieval key or surface")
			}
			if term.Position >= doc.Analysis.WordCount {
				return nil, invalid(format.CodeInvalidSpan, "term position outside field")
			}
			if _, err := termFlags(term); err != nil {
				return nil, err
			}
			group := groups[term.Key]
			if group == nil {
				group = &termGroup{documents: make(map[uint32]*termDocument)}
				groups[term.Key] = group
			}
			entry := group.documents[doc.ID]
			if entry == nil {
				entry = &termDocument{words: doc.Analysis.WordCount}
				group.documents[doc.ID] = entry
			}
			entry.terms = append(entry.terms, term)
		}
	}
	return groups, nil
}

type docRunKey struct {
	weight, flags uint8
	surface       string
}

func assembleTerm(ctx context.Context, profile string, field uint8, key string, group *termGroup) (format.Term, []tree.Object, error) {
	ids := make([]uint32, 0, len(group.documents))
	singletons := 0
	for id, doc := range group.documents {
		ids = append(ids, id)
		if len(doc.terms) == 1 {
			singletons++
		}
	}
	slices.Sort(ids)
	postings := make([]format.DocPosting, 0, len(ids))
	runs := make([]format.DocRun, singletons)
	positions := make([]uint32, singletons)
	single := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return format.Term{}, nil, err
		}
		doc := group.documents[id]
		observePosting(ctx, profile, field, id)
		if len(doc.terms) == 1 {
			term := doc.terms[0]
			flags, err := termFlags(term)
			if err != nil {
				return format.Term{}, nil, err
			}
			positions[single] = term.Position
			runs[single] = format.DocRun{Weight: term.Weight, Flags: flags, Surface: term.Surface, Positions: positions[single : single+1 : single+1]}
			postings = append(postings, format.DocPosting{DocID: id, Runs: runs[single : single+1 : single+1]})
			single++
			continue
		}
		posting, err := assembleDocPosting(id, key, doc)
		if err != nil {
			return format.Term{}, nil, err
		}
		postings = append(postings, posting)
	}
	return termFromDocPostings(ctx, profile, field, key, postings)
}

func termFromDocPostings(ctx context.Context, profile string, field uint8, key string, postings []format.DocPosting) (format.Term, []tree.Object, error) {
	surfaces, inline, err := format.PackPostings(key, postings, true)
	if err != nil {
		return format.Term{}, nil, err
	}
	term := format.Term{Key: key, Field: field, DF: uint32(len(postings)), Surfaces: surfaces, Body: format.PostingBody{Postings: inline}}
	sz, err := format.CBORSize(term.Body)
	if err != nil {
		return format.Term{}, nil, err
	}
	if sz <= tree.InlineLimit {
		return term, nil, nil
	}
	collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: strconv.FormatUint(uint64(field), 10), Key: key}}
	items := make([]tree.Item, 0, len(postings))
	for _, posting := range postings {
		item, err := collection.TrustedItem(posting)
		if err != nil {
			return format.Term{}, nil, err
		}
		items = append(items, item)
	}
	result, err := tree.Build(ctx, collection, items)
	if err != nil {
		return format.Term{}, nil, err
	}
	sDocs, sPrim, sVar, err := format.ComputePostingSummary(postings)
	if err != nil {
		return format.Term{}, nil, err
	}
	term.Surfaces = []string{}
	term.Body = format.PostingBody{Chunked: true, Root: result.Root, SummaryDocs: sDocs, SummaryPrimary: sPrim, SummaryVariant: sVar}
	return term, result.Objects, nil
}

func docPostingForTerm(id uint32, term analysis.Term) (format.DocPosting, error) {
	flags, err := termFlags(term)
	if err != nil {
		return format.DocPosting{}, err
	}
	return format.DocPosting{DocID: id, Runs: []format.DocRun{{Weight: term.Weight, Flags: flags, Surface: term.Surface, Positions: []uint32{term.Position}}}}, nil
}

func assembleDocPosting(id uint32, key string, doc *termDocument) (format.DocPosting, error) {
	if len(doc.terms) == 1 {
		return docPostingForTerm(id, doc.terms[0])
	}
	positions := make(map[docRunKey][]uint32, len(doc.terms))
	for _, term := range doc.terms {
		flags, err := termFlags(term)
		if err != nil {
			return format.DocPosting{}, err
		}
		rk := docRunKey{term.Weight, flags, term.Surface}
		positions[rk] = append(positions[rk], term.Position)
	}
	runs := make([]docRunKey, 0, len(positions))
	for rk := range positions {
		runs = append(runs, rk)
	}
	sort.Slice(runs, func(i, j int) bool {
		a, b := runs[i], runs[j]
		if a.weight != b.weight {
			return a.weight < b.weight
		}
		if a.flags != b.flags {
			return a.flags < b.flags
		}
		return format.LessSurface(key, a.surface, b.surface)
	})
	posting := format.DocPosting{DocID: id, Runs: make([]format.DocRun, 0, len(runs))}
	for _, rk := range runs {
		values := positions[rk]
		slices.Sort(values)
		values = slices.Compact(values)
		deltas := make([]uint32, len(values))
		var previous uint32
		for i, value := range values {
			deltas[i] = value - previous
			previous = value
		}
		posting.Runs = append(posting.Runs, format.DocRun{Weight: rk.weight, Flags: rk.flags, Surface: rk.surface, Positions: deltas})
	}
	return posting, nil
}

// AssembleDocumentPostings groups one analysed document field into per-key absolute-ID DocPostings.
func AssembleDocumentPostings(id uint32, a analysis.Analysis) (map[string]format.DocPosting, []string, error) {
	if len(a.Terms) == 0 {
		return nil, nil, nil
	}
	byKey := make(map[string]*termDocument)
	for _, term := range a.Terms {
		if !validName(term.Key) || !validName(term.Surface) {
			return nil, nil, invalid(format.CodeInvalid, "invalid retrieval key or surface")
		}
		if term.Position >= a.WordCount {
			return nil, nil, invalid(format.CodeInvalidSpan, "term position outside field")
		}
		doc := byKey[term.Key]
		if doc == nil {
			doc = &termDocument{words: a.WordCount}
			byKey[term.Key] = doc
		}
		doc.terms = append(doc.terms, term)
	}
	keys := make([]string, 0, len(byKey))
	out := make(map[string]format.DocPosting, len(byKey))
	for k, doc := range byKey {
		p, err := assembleDocPosting(id, k, doc)
		if err != nil {
			return nil, nil, err
		}
		out[k] = p
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return out, keys, nil
}

// AssembleTermFromPostings builds a format.Term (inline or chunked) from ascending absolute-ID DocPostings.
func AssembleTermFromPostings(ctx context.Context, profile string, field uint8, key string, postings []format.DocPosting) (format.Term, []tree.Object, error) {
	return termFromDocPostings(ctx, profile, field, key, postings)
}
