package index

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
)

// AnalyseDocumentFields derives independently analysed body, title and selected metadata.
func AnalyseDocumentFields(doc Document, metadata []string) (FieldDocument, error) {
	names := append([]string(nil), metadata...)
	sort.Strings(names)
	for i, name := range names {
		if name == "" || name == "title" || !utf8.ValidString(name) || strings.ContainsRune(name, 0) || (i > 0 && names[i-1] == name) {
			return FieldDocument{}, fmt.Errorf("index: invalid searchable metadata name %q", name)
		}
	}
	body := analysis.AnalyseDocument(doc.Extraction)
	out := FieldDocument{ID: doc.ID, Fields: []FieldAnalysis{{Name: "body", Analysis: body}}}
	title := doc.Title
	var meta map[string]string
	if doc.Extraction.Fields != nil {
		meta = doc.Extraction.Fields.Meta
		if value := meta["title"]; value != "" {
			title = value
		}
	}
	add := func(name, value string, weight uint8) error {
		_, a, err := analysis.AnalyseText(value, doc.Extraction.Language, weight)
		if err != nil {
			return fmt.Errorf("index: field %q: %w", name, err)
		}
		out.Fields = append(out.Fields, FieldAnalysis{Name: name, Analysis: a})
		return nil
	}
	for _, name := range names {
		if value, ok := meta[name]; ok {
			if err := add("meta:"+name, value, 24); err != nil {
				return FieldDocument{}, err
			}
		}
	}
	if err := add("title", title, 48); err != nil {
		return FieldDocument{}, err
	}
	return out, nil
}
