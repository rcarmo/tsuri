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

// Document has an assigned ID; this package does not allocate document IDs.
type Document struct {
	ID         uint32
	URL, Title string
	Extraction analysis.Extraction
}
type FieldAnalysis struct {
	Name     string
	Analysis analysis.Analysis
}

// Contribution holds keys and descriptors, never extraction text.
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
	Profile       format.Profile
	Objects       []tree.Object
	Contributions []Contribution
}

// BuildProfile assembles one live profile. All counters are derived from the
// statistics root. Empty generations must omit profiles instead of calling it.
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
	p := format.Profile{Name: name, Fields: make([]format.Field, len(names)), Sorts: []format.SortRoot{}}
	indices := make(map[string]uint8, len(names))
	for i, field := range names {
		indices[field] = uint8(i)
	}
	fieldDocs := make([][]packedFieldDocument, len(names))
	statCollection := tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: name}, FieldCount: uint32(len(names))}
	valueCollection := tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: name}}
	stats := make([]tree.Item, 0, len(docs))
	values := make([]tree.Item, 0, len(docs))
	pages := make([]PageChange, 0, len(docs))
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
		row := format.StatRow{DocDelta: doc.ID, Fields: make([]format.FieldWords, 0, len(analysed.Fields))}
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
			row.Fields = append(row.Fields, format.FieldWords{Field: index, Words: field.Analysis.WordCount})
		}
		item, err := statCollection.Item(row)
		if err != nil {
			return ProfileResult{}, err
		}
		stats = append(stats, item)
		item, err = valueCollection.Item(format.ValueRow{DocDelta: doc.ID, URL: doc.URL, Fragment: analysed.Fragment.Descriptor})
		if err != nil {
			return ProfileResult{}, err
		}
		values = append(values, item)
		fragment := analysed.Fragment.Descriptor
		pages = append(pages, PageChange{ID: doc.ID, Fragment: &fragment})
		filter := FilterDocument{ID: doc.ID, Filters: make(map[string][]string, len(analysed.Contribution.Filters))}
		for _, entry := range analysed.Contribution.Filters {
			filter.Filters[entry.Field] = entry.Values
		}
		filters = append(filters, filter)
		for _, entry := range analysed.Contribution.Sorts {
			sortRows[entry.Field] = append(sortRows[entry.Field], format.SortRow{DocDelta: doc.ID, Value: entry.Value})
		}
	}
	statResult, err := finishCollection(ctx, statCollection, stats, nil)
	if err != nil {
		return ProfileResult{}, err
	}
	p.Stats = statResult.Root
	addObjects(statResult.Objects)
	valueResult, err := finishCollection(ctx, valueCollection, values, nil)
	if err != nil {
		return ProfileResult{}, err
	}
	p.Values = valueResult.Root
	addObjects(valueResult.Objects)
	if p.Pages, err = EditPages(nil, pages); err != nil {
		return ProfileResult{}, err
	}
	filterResult, err := BuildFilters(ctx, name, filters)
	if err != nil {
		return ProfileResult{}, err
	}
	p.Filters = filterResult.Root
	addObjects(filterResult.Objects)
	count, aggregate, err := tree.Totals(p.Stats)
	if err != nil {
		return ProfileResult{}, err
	}
	if count != uint32(len(docs)) || len(aggregate) != 2*len(names) {
		return ProfileResult{}, invalid(format.CodeInvalid, "statistics totals differ from profile")
	}
	p.Documents = count
	for i, field := range names {
		if aggregate[2*i] > math.MaxUint32 {
			return ProfileResult{}, invalid(format.CodeOverflow, "field document count overflow")
		}
		p.Fields[i] = format.Field{Name: field, Documents: uint32(aggregate[2*i]), TotalWords: aggregate[2*i+1]}
	}
	terms, err := buildPackedProfileTerms(ctx, name, names, fieldDocs)
	if err != nil {
		return ProfileResult{}, err
	}
	addObjects(terms.Objects)
	p.Terms = terms.Root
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
		p.Sorts = append(p.Sorts, format.SortRoot{Field: field, Type: kind, Root: result.Root})
	}
	result := ProfileResult{Profile: p, Objects: objectList(objects), Contributions: contributions}
	if err := ctx.Err(); err != nil {
		return ProfileResult{}, err
	}
	return result, nil
}
