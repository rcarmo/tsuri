// Package analysis defines versioned document analysis with explicit surface
// occurrences and display text.
package analysis

// ExtractionProfile identifies the HTML extraction rules used by ExtractHTML.
const ExtractionProfile = "tsuri-extraction-v0"

// Extraction is the searchable record produced from one HTML document.
type Extraction struct {
	SourceKey   string       `json:"source_key"`
	Profile     string       `json:"profile"`
	Language    string       `json:"language"`
	DisplayText string       `json:"display_text"`
	Anchors     []Anchor     `json:"anchors"`
	Occurrences []Occurrence `json:"occurrences"`
}

// Anchor identifies a heading section by display-token positions.
// EndPosition is exclusive.
type Anchor struct {
	ID            string `json:"id"`
	Text          string `json:"text"`
	StartPosition uint32 `json:"start_position"`
	EndPosition   uint32 `json:"end_position"`
}

// Occurrence is one searchable term at a display-token position.
type Occurrence struct {
	Term     string `json:"term"`
	Position uint32 `json:"position"`
	Weight   uint8  `json:"weight"`
	Origin   string `json:"origin"`
}

// ExtractHTML extracts searchable text from a complete HTML document.
func ExtractHTML(sourceKey string, document []byte) (Extraction, error) {
	return Extraction{SourceKey: sourceKey, Profile: ExtractionProfile}, nil
}
