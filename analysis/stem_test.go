package analysis

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSnowballConformance compares all 11 generated stemmers with outputs from
// the Snowball project's reference data. See testdata/snowball/README.md.
func TestSnowballConformance(t *testing.T) {
	samples := map[string]string{
		"english.sample.txt":    "en",
		"portuguese.sample.txt": "pt",
		"german.sample.txt":     "de",
		"spanish.sample.txt":    "es",
		"french.sample.txt":     "fr",
		"italian.sample.txt":    "it",
		"dutch.sample.txt":      "nl",
		"swedish.sample.txt":    "sv",
		"norwegian.sample.txt":  "no",
		"danish.sample.txt":     "da",
		"finnish.sample.txt":    "fi",
	}
	for file, lang := range samples {
		f, err := os.Open(filepath.Join("..", "testdata", "snowball", file))
		if err != nil {
			t.Fatal(err)
		}
		p := ProfileFor(lang)
		n := 0
		s := bufio.NewScanner(f)
		for s.Scan() {
			word, want, ok := strings.Cut(s.Text(), " ")
			if !ok {
				t.Fatalf("%s: malformed line %q", file, s.Text())
			}
			if got := p.Stem(word); got != want {
				t.Errorf("%s: Stem(%q) = %q, want %q", lang, word, got, want)
			}
			n++
		}
		f.Close()
		if err := s.Err(); err != nil || n < 500 {
			t.Fatalf("%s: read %d lines: %v", file, n, err)
		}
	}
}

func TestProfileFor(t *testing.T) {
	wantMap := map[string]string{
		"en": "en", "EN-gb": "en",
		"pt-BR": "pt", "pt": "pt",
		"de-DE": "de", "es-ES": "es", "fr-FR": "fr", "it": "it",
		"nl": "nl", "sv": "sv", "no": "no", "nb-NO": "no", "nn": "no", "da": "da", "fi": "fi",
		"zh-CN": "zh", "zh-TW": "zh", "ja": "ja", "ko": "ko",
		"pl": "unknown", "": "unknown", "unknown": "unknown",
	}
	for tag, want := range wantMap {
		if got := ProfileFor(tag).Name; got != want {
			t.Errorf("ProfileFor(%q) = %q, want %q", tag, got, want)
		}
	}
	if got := ProfileFor("pl").Stem("fishing"); got != "fishing" {
		t.Errorf("unknown profile stemmed: %q", got)
	}
}
