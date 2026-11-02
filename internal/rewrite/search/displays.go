package search

import (
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

// FieldDisplay uses plain text and display-token coordinates local to one field.
type FieldDisplay struct {
	Field string        `json:"field"`
	Text  string        `json:"text"`
	Spans []format.Span `json:"-"`
}

// FieldDisplays returns owned displays for strictly ordered matched fields.
func FieldDisplays(f *format.Fragment, locs []FieldLocation, profile string) ([]FieldDisplay, error) {
	bad := func(message string) ([]FieldDisplay, error) {
		return nil, failure("fragment", format.CodeInvalid, message)
	}
	if f == nil {
		return bad("missing fragment")
	}
	if err := format.CheckRecord(f); err != nil {
		return nil, wrap("fragment", err)
	}
	out := make([]FieldDisplay, 0, len(locs))
	for i, loc := range locs {
		if i > 0 && locs[i-1].Field >= loc.Field || len(loc.Positions) == 0 || len(loc.Positions) != len(loc.Weights) {
			return bad("invalid field locations")
		}
		if !validWeights(loc.Positions, loc.Weights) {
			return bad("invalid field weights")
		}
		for j, p := range loc.Positions {
			if p >= loc.WordCount || j > 0 && loc.Positions[j-1] >= p {
				return bad("invalid field positions")
			}
		}
		d := FieldDisplay{Field: strings.Clone(loc.Field)}
		switch {
		case loc.Field == "body":
			d.Text = strings.Clone(f.Text)
			d.Spans = ownedSlice(f.Spans)
		default:
			value := ""
			found := false
			if loc.Field == "title" {
				value = f.Title
				found = true
			} else if strings.HasPrefix(loc.Field, "meta:") {
				for _, m := range f.Meta {
					if m.Key == strings.TrimPrefix(loc.Field, "meta:") {
						value = m.Value
						found = true
						break
					}
				}
			}
			if !found {
				return bad("missing matched field display")
			}
			extracted, err := analysis.ExtractText(value, profile, 24)
			if err != nil {
				return nil, wrap("fragment", err)
			}
			d.Text = extracted.DisplayText
			d.Spans = make([]format.Span, len(extracted.Tokens))
			for j, t := range extracted.Tokens {
				d.Spans[j] = format.Span{Start: t.Start, End: t.End}
			}
		}
		if uint64(len(d.Spans)) != uint64(loc.WordCount) {
			return bad("field display length differs from reference")
		}
		out = append(out, d)
	}
	return out, nil
}
