// Package index assembles public collections on the shared tree implementation.
package index

import (
	"context"
	"math"
	"slices"
	"sort"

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
	Field     string
	Documents []FieldDocument
}

// TermsCollection is a profile's terms tree. All fields share it.
func TermsCollection(profile string) tree.Collection {
	return tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: profile}}
}

// BuildTerms emits the complete terms/postings closure for a profile holding
// only field. Profiles with several fields use BuildProfileTerms.
func BuildTerms(ctx context.Context, profile, field string, documents []FieldDocument) (tree.Result, error) {
	return BuildProfileTerms(ctx, profile, []FieldDocuments{{Field: field, Documents: documents}})
}

// occurrenceRef addresses an existing analysed term without copying its strings
// or retaining a second document/term map. The sort scratch is 12 bytes per
// occurrence, independent of the term's string lengths.
type occurrenceRef struct{ field, document, term uint32 }

// BuildProfileTerms emits the complete terms/postings closure for every field
// of a profile. It never analyses a document or changes the caller's analyses.
// Incremental callers must route affected terms instead of rebuilding.
func BuildProfileTerms(ctx context.Context, profile string, fields []FieldDocuments) (tree.Result, error) {
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	if !validName(profile) || uint64(len(fields)) > math.MaxUint32 {
		return tree.Result{}, invalid(format.CodeInvalid, "invalid field context")
	}
	seen := make(map[string]bool, len(fields))
	var count uint64
	for _, f := range fields {
		if !validName(f.Field) || seen[f.Field] {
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

type runKey struct {
	weight, flags uint8
	surface       uint32
}

func assembleTerm(ctx context.Context, profile, field, key string, group *termGroup) (format.Term, []tree.Object, error) {
	ids := make([]uint32, 0, len(group.documents))
	singletons := 0
	for id, doc := range group.documents {
		ids = append(ids, id)
		if len(doc.terms) == 1 {
			singletons++
		}
	}
	slices.Sort(ids)
	postings := make([]format.Posting, 0, len(ids))
	runs := make([]format.Run, singletons)
	positions := make([]uint32, singletons)
	surfaces := make([]string, singletons)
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
			positions[single], surfaces[single] = term.Position, term.Surface
			runs[single] = format.Run{Weight: term.Weight, Flags: flags, Positions: positions[single : single+1 : single+1]}
			postings = append(postings, format.Posting{DocDelta: id, WordCount: doc.words, Surfaces: surfaces[single : single+1 : single+1], Runs: runs[single : single+1 : single+1]})
			single++
			continue
		}
		posting, err := assemblePosting(id, doc)
		if err != nil {
			return format.Term{}, nil, err
		}
		postings = append(postings, posting)
	}
	return termFromPostings(ctx, profile, field, key, postings)
}

func termFromPostings(ctx context.Context, profile, field, key string, postings []format.Posting) (format.Term, []tree.Object, error) {
	inline := append([]format.Posting{}, postings...)
	var previous uint32
	for i := range inline {
		absolute := inline[i].DocDelta
		inline[i].DocDelta = absolute - previous
		previous = absolute
	}
	term := format.Term{Key: key, Field: field, DF: uint32(len(postings)), Body: format.PostingBody{Postings: inline}}
	raw, err := term.Body.MarshalCBOR()
	if err != nil {
		return format.Term{}, nil, err
	}
	if len(raw) <= tree.InlineLimit {
		return term, nil, nil
	}
	collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field, Key: key}}
	items := make([]tree.Item, 0, len(postings))
	for _, posting := range postings {
		item, err := collection.Item(posting)
		if err != nil {
			return format.Term{}, nil, err
		}
		items = append(items, item)
	}
	result, err := tree.Build(ctx, collection, items)
	if err != nil {
		return format.Term{}, nil, err
	}
	term.Body = format.PostingBody{Chunked: true, Root: result.Root}
	return term, result.Objects, nil
}

func postingForTerm(id, words uint32, term analysis.Term) (format.Posting, error) {
	flags, err := termFlags(term)
	if err != nil {
		return format.Posting{}, err
	}
	return format.Posting{DocDelta: id, WordCount: words, Surfaces: []string{term.Surface}, Runs: []format.Run{{Weight: term.Weight, Flags: flags, Surface: 0, Positions: []uint32{term.Position}}}}, nil
}

func assemblePosting(id uint32, doc *termDocument) (format.Posting, error) {
	if len(doc.terms) == 1 {
		return postingForTerm(id, doc.words, doc.terms[0])
	}
	surfaces := make([]string, 0, len(doc.terms))
	for _, term := range doc.terms {
		surfaces = append(surfaces, term.Surface)
	}
	sort.Strings(surfaces)
	surfaces = slices.Compact(surfaces)
	if uint64(len(surfaces)) > math.MaxUint32 {
		return format.Posting{}, invalid(format.CodeOverflow, "too many surfaces")
	}
	dictionary := make(map[string]uint32, len(surfaces))
	for i, surface := range surfaces {
		dictionary[surface] = uint32(i)
	}
	positions := make(map[runKey][]uint32)
	for _, term := range doc.terms {
		flags, err := termFlags(term)
		if err != nil {
			return format.Posting{}, err
		}
		run := runKey{term.Weight, flags, dictionary[term.Surface]}
		positions[run] = append(positions[run], term.Position)
	}
	runs := make([]runKey, 0, len(positions))
	for run := range positions {
		runs = append(runs, run)
	}
	sort.Slice(runs, func(i, j int) bool {
		a, b := runs[i], runs[j]
		return a.weight < b.weight || a.weight == b.weight && (a.flags < b.flags || a.flags == b.flags && a.surface < b.surface)
	})
	posting := format.Posting{DocDelta: id, WordCount: doc.words, Surfaces: surfaces, Runs: make([]format.Run, 0, len(runs))}
	for _, run := range runs {
		values := positions[run]
		slices.Sort(values)
		values = slices.Compact(values)
		deltas := make([]uint32, len(values))
		var previous uint32
		for i, value := range values {
			deltas[i] = value - previous
			previous = value
		}
		posting.Runs = append(posting.Runs, format.Run{Weight: run.weight, Flags: run.flags, Surface: run.surface, Positions: deltas})
	}
	return posting, nil
}

// AssembleDocumentPostings groups one analysed document field into per-key absolute-ID Postings.
func AssembleDocumentPostings(id uint32, a analysis.Analysis) (map[string]format.Posting, []string, error) {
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
	out := make(map[string]format.Posting, len(byKey))
	for k, doc := range byKey {
		p, err := assemblePosting(id, doc)
		if err != nil {
			return nil, nil, err
		}
		out[k] = p
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return out, keys, nil
}

// AssembleTermFromPostings builds a format.Term (inline or chunked) from ascending absolute-ID Postings.
func AssembleTermFromPostings(ctx context.Context, profile, field, key string, postings []format.Posting) (format.Term, []tree.Object, error) {
	return termFromPostings(ctx, profile, field, key, postings)
}
