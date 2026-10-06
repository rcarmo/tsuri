package index

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// FieldAnalysis contains one independently positioned analysed field.
type FieldAnalysis struct {
	Name     string
	Analysis analysis.Analysis
}

// FieldDocument groups a stable document's explicit searchable fields.
type FieldDocument struct {
	ID     uint32
	Fields []FieldAnalysis
}

// FieldLength includes empty fields without allocating by maximum document ID.
type FieldLength struct{ ID, Words uint32 }

// FieldPostings preserves field identity outside the lexical retrieval key.
type FieldPostings struct {
	Name     string
	Analyser string
	Profile  string
	Lengths  []FieldLength
	Terms    []format.TermPostings
}

// PostingsByField assembles independent field-local terms without public output.
func PostingsByField(docs []FieldDocument) ([]FieldPostings, error) {
	byField := map[string][]Analysed{}
	seen := map[uint32]bool{}
	var version, profile string
	for _, doc := range docs {
		if seen[doc.ID] {
			return nil, fmt.Errorf("duplicate field document %d", doc.ID)
		}
		seen[doc.ID] = true
		fields := map[string]bool{}
		for _, field := range doc.Fields {
			name := field.Name
			if !format.SearchFieldName(name) {
				return nil, fmt.Errorf("document %d invalid field %q", doc.ID, name)
			}
			if fields[name] {
				return nil, fmt.Errorf("document %d duplicate field %q", doc.ID, name)
			}
			fields[name] = true
			a := field.Analysis
			if a.Version == "" || a.Profile == "" {
				return nil, fmt.Errorf("document %d field %q missing analysis identity", doc.ID, name)
			}
			if version == "" {
				version, profile = a.Version, a.Profile
			}
			if a.Version != version || a.Profile != profile {
				return nil, fmt.Errorf("document %d field %q incompatible analysis", doc.ID, name)
			}
			for _, term := range a.Terms {
				if term.Key == "" || term.Surface == "" || !utf8.ValidString(term.Key) || !utf8.ValidString(term.Surface) || strings.ContainsRune(term.Key, 0) || strings.ContainsRune(term.Surface, 0) {
					return nil, fmt.Errorf("document %d field %q invalid occurrence identity", doc.ID, name)
				}
			}
			byField[name] = append(byField[name], Analysed{ID: doc.ID, Analysis: a})
		}
	}
	names := make([]string, 0, len(byField))
	for name := range byField {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]FieldPostings, 0, len(names))
	for _, name := range names {
		documents := byField[name]
		sort.Slice(documents, func(i, j int) bool { return documents[i].ID < documents[j].ID })
		terms, err := Postings(documents)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", name, err)
		}
		field := FieldPostings{Name: name, Analyser: version, Profile: profile, Terms: terms, Lengths: make([]FieldLength, 0, len(documents))}
		for _, doc := range documents {
			field.Lengths = append(field.Lengths, FieldLength{ID: doc.ID, Words: doc.Analysis.WordCount})
		}
		out = append(out, field)
	}
	return out, nil
}
