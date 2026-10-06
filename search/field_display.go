package search

import (
	"fmt"
	"math"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// FieldDisplays derives owned field-local display fragments for matched fields.
func FieldDisplays(fragment *format.Fragment, locations []FieldLocation, profile string) (map[string]*format.Fragment, error) {
	if fragment == nil {
		return nil, fmt.Errorf("missing field display fragment")
	}
	out := map[string]*format.Fragment{}
	for i, loc := range locations {
		if !format.SearchFieldName(loc.Field) || (i > 0 && locations[i-1].Field >= loc.Field) || len(loc.Positions) == 0 || len(loc.Positions) != len(loc.Weights) {
			return nil, fmt.Errorf("invalid field display location")
		}
		for j, p := range loc.Positions {
			if p >= loc.WordCount || (j > 0 && loc.Positions[j-1] >= p) || math.IsNaN(loc.Weights[j]) || math.IsInf(loc.Weights[j], 0) || loc.Weights[j] < 0 {
				return nil, fmt.Errorf("invalid field display positions")
			}
		}
		display, err := fieldDisplay(fragment, loc.Field, profile)
		if err != nil {
			return nil, err
		}
		if uint64(len(display.Spans)) != uint64(loc.WordCount) {
			return nil, fmt.Errorf("field display length differs for %q", loc.Field)
		}
		out[loc.Field] = display
	}
	return out, nil
}

func fieldDisplay(fragment *format.Fragment, field, profile string) (*format.Fragment, error) {
		display := &format.Fragment{DocID: fragment.DocID, URL: fragment.URL, Title: fragment.Title}
		if field == "body" {
			display.Text = fragment.Text
			display.Spans = append([]format.Span(nil), fragment.Spans...)
		} else {
			value := ""
			found := false
			key := strings.TrimPrefix(field, "meta:")
			if field == "title" {
				value = fragment.Title
				found = true
				key = "title"
			}
			for _, m := range fragment.Meta {
				if m.Key == key {
					if field != "title" || m.Value != "" {
						value = m.Value
					}
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("missing field display %q", field)
			}
			e, _, err := analysis.AnalyseText(value, profile, 24)
			if err != nil {
				return nil, err
			}
			display.Text = e.DisplayText
			for _, token := range e.Tokens {
				display.Spans = append(display.Spans, format.Span{Start: token.Start, End: token.End})
			}
		}
	return display, nil
}
