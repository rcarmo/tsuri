package index

import (
	"context"
	"errors"
	"math"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// ErrSortTypeConflict denotes incompatible types for a live sort field.
var ErrSortTypeConflict = errors.New("sort_type_conflict")

type Document struct {
	ID         uint32
	URL, Title string
	Extraction analysis.Extraction
}
type FieldAnalysis struct {
	Name     string
	Analysis analysis.Analysis
}

type Contribution struct {
	DocID     uint32
	FieldKeys []format.FieldKeys
	Filters   []format.Filter
	Sorts     []format.DocSort
	Fragment  format.Descriptor
}
type DocumentAnalysis struct {
	Fields       []FieldAnalysis
	Fragment     tree.Object
	Contribution Contribution
}
type ProfileResult struct {
	Ref           format.ProfileRef
	ProfileIndex  format.ProfileIndex
	ProfileObject tree.Object
	Objects       []tree.Object
	Contributions []Contribution
}

// BuildProfile assembles one live profile and encodes its ProfileIndex object.
func BuildProfile(ctx context.Context, name string, metadata []string, documents []Document) (ProfileResult, error) {
	if err := ctx.Err(); err != nil {
		return ProfileResult{}, err
	}
	if !validName(name) || len(documents) == 0 {
		return ProfileResult{}, invalid(format.CodeInvalid, "profile must be named and non-empty")
	}
	if uint64(len(documents)) > math.MaxUint32 {
		return ProfileResult{}, invalid(format.CodeOverflow, "too many profile documents")
	}
	names, err := fieldNames(metadata)
	if err != nil {
		return ProfileResult{}, err
	}
	docs := append([]Document{}, documents...)
	sort.Slice(docs, func(i, j int) bool { return docs[i].ID < docs[j].ID })
	urls := make(map[string]struct{}, len(docs))
	sortTypes := make(map[string]uint8)
	for i, doc := range docs {
		if err := ctx.Err(); err != nil {
			return ProfileResult{}, err
		}
		if i > 0 && docs[i-1].ID == doc.ID {
			return ProfileResult{}, invalid(format.CodeDuplicate, "duplicate profile document ID")
		}
		if _, exists := urls[doc.URL]; exists {
			return ProfileResult{}, invalid(format.CodeDuplicate, "duplicate live URL")
		}
		urls[doc.URL] = struct{}{}
		sorts, err := sortContributions(name, doc)
		if err != nil {
			return ProfileResult{}, err
		}
		for _, value := range sorts {
			if kind, exists := sortTypes[value.Field]; exists && kind != value.Type {
				return ProfileResult{}, ErrSortTypeConflict
			}
			sortTypes[value.Field] = value.Type
		}
	}

	indices := make(map[string]uint8, len(names))
	for i, field := range names {
		indices[field] = uint8(i)
	}
	fieldDocs := make([][]packedFieldDocument, len(names))
	pageInputs := make([]PageInput, 0, len(docs))
	filters := make([]FilterDocument, 0, len(docs))
	sortRows := make(map[string][]format.SortRow)
	contributions := make([]Contribution, 0, len(docs))
	objects := make(map[format.Digest]tree.Object)
	words := make(termInterner)
	addObjects := func(emitted []tree.Object) {
		for _, object := range emitted {
			objects[object.Descriptor.Digest] = object
		}
	}

	// Track optional metadata presence explicitly (even if empty metadata were disallowed,
	// non-empty metadata fields may have 0 searchable word tokens, e.g. punctuation-only).
	metaPresent := make([]uint32, len(names))

	for _, doc := range docs {
		analysed, err := AnalyseDocument(ctx, name, metadata, doc)
		if err != nil {
			return ProfileResult{}, err
		}
		objects[analysed.Fragment.Descriptor.Digest] = analysed.Fragment
		for _, field := range analysed.Contribution.FieldKeys {
			for i, key := range field.Keys {
				field.Keys[i] = words.intern(key)
			}
		}
		contributions = append(contributions, analysed.Contribution)
		docWords := make([]uint32, len(names))
		docPresent := make([]bool, len(names))
		for _, field := range analysed.Fields {
			index, exists := indices[field.Name]
			if !exists {
				return ProfileResult{}, invalid(format.CodeInvalid, "analysis field outside selection")
			}
			packed, err := packFieldDocument(doc.ID, field.Analysis)
			if err != nil {
				return ProfileResult{}, err
			}
			for i := range packed.terms {
				term := &packed.terms[i]
				term.key = words.intern(term.key)
				if term.surface == term.key {
					term.surface = term.key
				} else {
					term.surface = words.intern(term.surface)
				}
			}
			fieldDocs[index] = append(fieldDocs[index], packed)
			docWords[index] = field.Analysis.WordCount
			docPresent[index] = true
			metaPresent[index]++
		}
		pageInputs = append(pageInputs, PageInput{
			ID:       doc.ID,
			URL:      doc.URL,
			Fragment: analysed.Fragment.Descriptor,
			Words:    docWords,
			Present:  docPresent,
		})
		filter := FilterDocument{ID: doc.ID, Filters: make(map[string][]string, len(analysed.Contribution.Filters))}
		for _, entry := range analysed.Contribution.Filters {
			filter.Filters[entry.Field] = entry.Values
		}
		filters = append(filters, filter)
		for _, entry := range analysed.Contribution.Sorts {
			sortRows[entry.Field] = append(sortRows[entry.Field], format.SortRow{DocDelta: doc.ID, Value: entry.Value})
		}
	}

	pagesLayout, err := BuildPagesLayout(ctx, name, names, pageInputs, nil, nil)
	if err != nil {
		return ProfileResult{}, err
	}
	addObjects(pagesLayout.Objects)
	_ = metaPresent

	filterResult, err := BuildFilters(ctx, name, filters)
	if err != nil {
		return ProfileResult{}, err
	}
	addObjects(filterResult.Objects)

	terms, err := buildPackedProfileTerms(ctx, name, fieldDocs)
	if err != nil {
		return ProfileResult{}, err
	}
	addObjects(terms.Objects)

	sorts := make([]format.SortRoot, 0, len(sortRows))
	for _, field := range mapKeys(sortRows) {
		kind := sortTypes[field]
		collection := tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: name, Field: field}, SortType: kind}
		items := make([]tree.Item, 0, len(sortRows[field]))
		for _, row := range sortRows[field] {
			item, err := collection.Item(row)
			if err != nil {
				return ProfileResult{}, err
			}
			items = append(items, item)
		}
		result, err := finishCollection(ctx, collection, items, nil)
		if err != nil {
			return ProfileResult{}, err
		}
		addObjects(result.Objects)
		sorts = append(sorts, format.SortRoot{Field: field, Type: kind, Root: result.Root})
	}

	pi := format.ProfileIndex{
		Analyser:   format.Analyser,
		Ranking:    format.Ranking,
		Name:       name,
		Documents:  uint32(len(docs)),
		Fields:     pagesLayout.Fields,
		Terms:      terms.Root,
		Filters:    filterResult.Root,
		Pages:      pagesLayout.Root,
		Sorts:      sorts,
		DocDeltas:  pagesLayout.DocDeltas,
		URLRanks:   pagesLayout.URLRanks,
		FieldWords: pagesLayout.FieldWords,
	}
	stored, descriptor, err := format.Encode(pi)
	if err != nil {
		return ProfileResult{}, err
	}
	pObj := tree.Object{Descriptor: descriptor, Stored: stored}
	objects[descriptor.Digest] = pObj
	ref := format.ProfileRef{Name: name, Documents: pi.Documents, Index: descriptor}
	result := ProfileResult{
		Ref:           ref,
		ProfileIndex:  pi,
		ProfileObject: pObj,
		Objects:       objectList(objects),
		Contributions: contributions,
	}
	if err := ctx.Err(); err != nil {
		return ProfileResult{}, err
	}
	return result, nil
}
