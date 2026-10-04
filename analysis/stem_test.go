package analysis

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSnowballConformance compares the generated stemmers with outputs from
// the Snowball project's reference data. See testdata/snowball/README.md.
func TestSnowballConformance(t *testing.T) {
	for file, lang := range map[string]string{"english.sample.txt": "en", "portuguese.sample.txt": "pt"} {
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
	for tag, want := range map[string]string{"en": "en", "EN-gb": "en", "pt-BR": "pt", "pt": "pt", "fr": "unknown", "": "unknown", "unknown": "unknown"} {
		if got := ProfileFor(tag).Name; got != want {
			t.Errorf("ProfileFor(%q) = %q, want %q", tag, got, want)
		}
	}
	if got := ProfileFor("fr").Stem("fishing"); got != "fishing" {
		t.Errorf("unknown profile stemmed: %q", got)
	}
}
