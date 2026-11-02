// Package index assembles public collections on the shared tree implementation.
package index

import (
	"context"
	"math"
	"slices"
	"sort"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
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
	surfaces  map[string]struct{}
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

// BuildTerms emits the complete terms/postings closure for a field. It never
// analyses a document or changes the caller's analyses. Incremental callers
// must route affected terms instead of rebuilding an unchanged field.
func BuildTerms(ctx context.Context, profile, field string, documents []FieldDocument) (tree.Result, error) {
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	if profile == "" || field == "" || !utf8.ValidString(profile) || !utf8.ValidString(field) {
		return tree.Result{}, invalid(format.CodeInvalid, "invalid field context")
	}
	if uint64(len(documents)) > math.MaxUint32 {
		return tree.Result{}, invalid(format.CodeOverflow, "too many documents")
	}
	groups := make(map[string]*termGroup)
	ids := make(map[uint32]struct{}, len(documents))
	for _, doc := range documents {
		if err := ctx.Err(); err != nil {
			return tree.Result{}, err
		}
		if _, exists := ids[doc.ID]; exists {
			return tree.Result{}, invalid(format.CodeDuplicate, "duplicate document ID")
		}
		ids[doc.ID] = struct{}{}
		if doc.Analysis.Version != format.Analyser || doc.Analysis.Profile != profile {
			return tree.Result{}, invalid(format.CodeAnalyser, "analysis differs from field context")
		}
		for _, term := range doc.Analysis.Terms {
			if err := ctx.Err(); err != nil {
				return tree.Result{}, err
			}
			if term.Key == "" || term.Surface == "" || !utf8.ValidString(term.Key) || !utf8.ValidString(term.Surface) {
				return tree.Result{}, invalid(format.CodeInvalid, "invalid retrieval key or surface")
			}
			if term.Position >= doc.Analysis.WordCount {
				return tree.Result{}, invalid(format.CodeInvalidSpan, "term position outside field")
			}
			if _, err := termFlags(term); err != nil {
				return tree.Result{}, err
			}
			group := groups[term.Key]
			if group == nil {
				group = &termGroup{surfaces: make(map[string]struct{}), documents: make(map[uint32]*termDocument)}
				groups[term.Key] = group
			}
			group.surfaces[term.Surface] = struct{}{}
			entry := group.documents[doc.ID]
			if entry == nil {
				entry = &termDocument{words: doc.Analysis.WordCount}
				group.documents[doc.ID] = entry
			}
			entry.terms = append(entry.terms, term)
		}
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field}}
	items := make([]tree.Item, 0, len(keys))
	objects := make(map[format.Digest]tree.Object)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return tree.Result{}, err
		}
		term, emitted, err := assembleTerm(ctx, profile, field, key, groups[key])
		if err != nil {
			return tree.Result{}, err
		}
		item, err := collection.Item(term)
		if err != nil {
			return tree.Result{}, err
		}
		items = append(items, item)
		for _, object := range emitted {
			objects[object.Descriptor.Digest] = object
		}
	}
	result, err := tree.Build(ctx, collection, items)
	if err != nil {
		return tree.Result{}, err
	}
	for _, object := range result.Objects {
		objects[object.Descriptor.Digest] = object
	}
	digests := make([]format.Digest, 0, len(objects))
	for digest := range objects {
		digests = append(digests, digest)
	}
	slices.Sort(digests)
	result.Objects = make([]tree.Object, 0, len(digests))
	for _, digest := range digests {
		result.Objects = append(result.Objects, objects[digest])
	}
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	return result, nil
}

type runKey struct {
	weight, flags uint8
	surface       uint32
}

func assembleTerm(ctx context.Context, profile, field, key string, group *termGroup) (format.Term, []tree.Object, error) {
	if uint64(len(group.surfaces)) > math.MaxUint32 {
		return format.Term{}, nil, invalid(format.CodeOverflow, "too many surfaces")
	}
	surfaces := make([]string, 0, len(group.surfaces))
	for surface := range group.surfaces {
		surfaces = append(surfaces, surface)
	}
	sort.Strings(surfaces)
	dictionary := make(map[string]uint32, len(surfaces))
	for i, surface := range surfaces {
		dictionary[surface] = uint32(i)
	}
	ids := make([]uint32, 0, len(group.documents))
	for id := range group.documents {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	postings := make([]format.Posting, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return format.Term{}, nil, err
		}
		doc := group.documents[id]
		positions := make(map[runKey][]uint32)
		for _, term := range doc.terms {
			flags, err := termFlags(term)
			if err != nil {
				return format.Term{}, nil, err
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
		posting := format.Posting{DocDelta: id, WordCount: doc.words, Runs: make([]format.Run, 0, len(runs))}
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
		postings = append(postings, posting)
	}
	inline := append([]format.Posting{}, postings...)
	var previous uint32
	for i := range inline {
		absolute := inline[i].DocDelta
		inline[i].DocDelta = absolute - previous
		previous = absolute
	}
	term := format.Term{Key: key, Surfaces: surfaces, DF: uint32(len(ids)), Body: format.PostingBody{Postings: inline}}
	raw, err := term.Body.MarshalCBOR()
	if err != nil {
		return format.Term{}, nil, err
	}
	if len(raw) <= tree.InlineLimit {
		return term, nil, nil
	}
	surfaceCount := uint32(len(surfaces))
	collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: profile, Field: field, Key: key, SurfaceCount: &surfaceCount}}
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
