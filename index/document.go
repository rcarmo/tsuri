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

// FieldNames returns the ordered field table ("body", "title", then sorted "meta:<key>").
func FieldNames(metadata []string) ([]string, error) {
	return fieldNames(metadata)
}

func fieldNames(metadata []string) ([]string, error) {
	if len(metadata) > 254 {
		return nil, invalid(format.CodeOverflow, "metadata field indices exceed uint8")
	}
	names := []string{"body", "title"}
	for i, key := range metadata {
		if key == "title" || !validName(key) || i > 0 && metadata[i-1] >= key {
			return nil, invalid(format.CodeInvalid, "metadata selection requires ordered unique non-reserved names")
		}
		names = append(names, "meta:"+key)
	}
	return names, nil
}
func mapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortContributions(profile string, doc Document) ([]format.DocSort, error) {
	rows := []format.DocSort{}
	if doc.Extraction.Fields == nil {
		return rows, nil
	}
	for _, key := range mapKeys(doc.Extraction.Fields.Sorts) {
		value := doc.Extraction.Fields.Sorts[key]
		var kind uint8
		switch value.Type {
		case analysis.SortNumber:
			kind = 0
		case analysis.SortString:
			kind = 1
		default:
			return nil, invalid(format.CodeInvalid, "unknown sort type")
		}
		collection := tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: profile, Field: key}, SortType: kind}
		if _, err := collection.Item(format.SortRow{DocDelta: doc.ID, Value: value.Value}); err != nil {
			return nil, err
		}
		rows = append(rows, format.DocSort{Field: key, Type: kind, Value: value.Value})
	}
	return rows, nil
}

// AnalyseDocument derives public field analyses and a text-free contribution
// summary. It neither assigns IDs nor reads or writes a private store.
func AnalyseDocument(ctx context.Context, profile string, metadata []string, doc Document) (DocumentAnalysis, error) {
	if err := ctx.Err(); err != nil {
		return DocumentAnalysis{}, err
	}
	if !validName(profile) {
		return DocumentAnalysis{}, invalid(format.CodeInvalid, "invalid analysis profile")
	}
	if _, err := fieldNames(metadata); err != nil {
		return DocumentAnalysis{}, err
	}
	e := doc.Extraction
	if e.Profile != analysis.ExtractionProfile && e.Profile != analysis.TextProfile || analysis.ProfileFor(e.Language).Name != profile {
		return DocumentAnalysis{}, invalid(format.CodeAnalyser, "extraction differs from requested profile")
	}
	if uint64(len(e.Tokens)) > math.MaxUint32 {
		return DocumentAnalysis{}, invalid(format.CodeOverflow, "too many display tokens")
	}
	sorts, err := sortContributions(profile, doc)
	if err != nil {
		return DocumentAnalysis{}, err
	}
	titleText := doc.Title
	if e.Fields != nil && e.Fields.Meta["title"] != "" {
		titleText = e.Fields.Meta["title"]
	}
	fragment := format.Fragment{DocID: doc.ID, URL: doc.URL, Title: titleText, Text: e.DisplayText, Spans: make([]format.Span, 0, len(e.Tokens)), Anchors: make([]format.Anchor, 0, len(e.Anchors)), Meta: []format.Meta{}, Filters: []format.Filter{}}
	for i, token := range e.Tokens {
		if token.Position != uint32(i) || token.Start >= token.End || uint64(token.End) > uint64(len(e.DisplayText)) || token.Text != e.DisplayText[token.Start:token.End] {
			return DocumentAnalysis{}, invalid(format.CodeInvalidSpan, "display token does not match its coordinates")
		}
		switch token.Origin {
		case "body", "heading", "attribute":
		default:
			return DocumentAnalysis{}, invalid(format.CodeInvalid, "unknown token origin")
		}
		fragment.Spans = append(fragment.Spans, format.Span{Start: token.Start, End: token.End})
	}
	for _, anchor := range e.Anchors {
		fragment.Anchors = append(fragment.Anchors, format.Anchor{ID: anchor.ID, Element: anchor.Element, Text: anchor.Text, Start: anchor.StartPosition, End: anchor.EndPosition})
	}
	if e.Fields != nil {
		for _, key := range mapKeys(e.Fields.Meta) {
			if key == "title" && e.Fields.Meta[key] == "" {
				continue
			}
			fragment.Meta = append(fragment.Meta, format.Meta{Key: key, Value: e.Fields.Meta[key]})
		}
		for _, key := range mapKeys(e.Fields.Filters) {
			// An empty set contributes no row, but its field name must still be valid.
			if !validName(key) {
				return DocumentAnalysis{}, invalid(format.CodeInvalid, "invalid filter field")
			}
			values := append([]string{}, e.Fields.Filters[key]...)
			sort.Strings(values)
			values = slices.Compact(values)
			if len(values) != 0 {
				fragment.Filters = append(fragment.Filters, format.Filter{Field: key, Values: values})
			}
		}
	}
	stored, descriptor, err := format.Encode(fragment)
	if err != nil {
		return DocumentAnalysis{}, err
	}
	_, title, err := analysis.AnalyseText(titleText, e.Language, 48)
	if err != nil {
		return DocumentAnalysis{}, err
	}
	fields := []FieldAnalysis{{Name: "body", Analysis: analysis.AnalyseDocument(e)}, {Name: "title", Analysis: title}}
	if e.Fields != nil {
		for _, key := range metadata {
			if value, exists := e.Fields.Meta[key]; exists {
				_, analysed, err := analysis.AnalyseText(value, e.Language, 24)
				if err != nil {
					return DocumentAnalysis{}, err
				}
				fields = append(fields, FieldAnalysis{Name: "meta:" + key, Analysis: analysed})
			}
		}
	}
	contribution := Contribution{DocID: doc.ID, Fragment: descriptor, Filters: fragment.Filters, Sorts: sorts, FieldKeys: make([]format.FieldKeys, 0, len(fields))}
	for _, field := range fields {
		keys := make(map[string]struct{})
		for _, term := range field.Analysis.Terms {
			keys[term.Key] = struct{}{}
		}
		contribution.FieldKeys = append(contribution.FieldKeys, format.FieldKeys{Field: field.Name, Keys: mapKeys(keys)})
	}
	if err := ctx.Err(); err != nil {
		return DocumentAnalysis{}, err
	}
	return DocumentAnalysis{Fields: fields, Fragment: tree.Object{Descriptor: descriptor, Stored: stored}, Contribution: contribution}, nil
}
