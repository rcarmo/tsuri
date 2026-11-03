//go:build bdd

package bdd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gitea.local/rcarmo/tsuri/analysis"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

type extractionWorld struct {
	root     string
	html     []byte
	expected analysis.Extraction
	actual   analysis.Extraction
}

func (w *extractionWorld) readHTML(path string) error {
	b, err := os.ReadFile(filepath.Join(w.root, path))
	w.html = b
	return err
}

func (w *extractionWorld) readExpected(path string) error {
	b, err := os.ReadFile(filepath.Join(w.root, path))
	if err != nil {
		return err
	}
	return decodeStrict(b, &w.expected)
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (w *extractionWorld) extract() error {
	var err error
	w.actual, err = analysis.ExtractHTML(w.expected.SourceKey, w.html)
	return err
}

func (w *extractionWorld) equalsExpected() error {
	if !reflect.DeepEqual(w.actual, w.expected) {
		got, _ := json.MarshalIndent(w.actual, "", "  ")
		want, _ := json.MarshalIndent(w.expected, "", "  ")
		return fmt.Errorf("A-SC023-001 extraction mismatch\nwant:\n%s\ngot:\n%s", want, got)
	}
	return nil
}

func (w *extractionWorld) excludesHiddenText() error {
	for _, banned := range []string{"script", "secret", "hidden", "ignored", "local", "color", "red", "window", "title", "menu", "link", "diagram", "label"} {
		if strings.Contains(strings.ToLower(w.actual.DisplayText), banned) {
			return fmt.Errorf("A-SC023-002 display text contains excluded text %q", banned)
		}
		for _, token := range w.actual.Tokens {
			if strings.Contains(strings.ToLower(token.Text), banned) {
				return fmt.Errorf("A-SC023-002 token contains excluded text %q", banned)
			}
		}
	}
	return nil
}
