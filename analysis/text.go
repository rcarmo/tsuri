package analysis

import (
	"errors"
	"unicode/utf8"
)

// TextProfile identifies plain-text field extraction, without HTML parsing.
const TextProfile = "tsuri-text-v1"

// ErrInvalidText reports malformed UTF-8 before any field output is produced.
var ErrInvalidText = errors.New("analysis: field text is not valid UTF-8")

// AnalyseText analyses a plain-text field using field-local display coordinates.
func AnalyseText(value, language string, weight uint8) (Extraction, Analysis, error) {
	e, err := ExtractText(value, language, weight)
	if err != nil {
		return Extraction{}, Analysis{}, err
	}
	return e, AnalyseDocument(e), nil
}

// ExtractText derives field-local display coordinates without term analysis.
func ExtractText(value, language string, weight uint8) (Extraction, error) {
	if !utf8.ValidString(value) {
		return Extraction{}, ErrInvalidText
	}
	e := Extraction{Profile: TextProfile, Language: language}
	var t text
	t.add(value, style{weight: weight, origin: originBody})
	t.finish(&e)
	return e, nil
}
