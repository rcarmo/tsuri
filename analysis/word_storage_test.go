package analysis

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestASCIIFoldDoesNotAllocate(t *testing.T) {
	for _, word := range []string{"heron", "word123", "HTTP", "", "one-two"} {
		n := testing.AllocsPerRun(30, func() {
			if Fold(word) != word {
				t.Fatal("ASCII fold changed bytes")
			}
		})
		if n != 0 {
			t.Fatalf("ASCII fold(%q) allocates %.0f times", word, n)
		}
	}
}

func TestRepeatedWordAnalysisStorage(t *testing.T) {
	e, err := ExtractText(strings.Repeat("heron fishing water ", 1000), "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	var got Analysis
	measured := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			got = AnalyseDocument(e)
		}
	})
	if got.WordCount != 3000 || len(got.Terms) != 3000 {
		t.Fatal("analysis lost occurrences")
	}
	for i, term := range got.Terms {
		want := []string{"heron", "fish", "water"}[i%3]
		if term.Key != want || term.Position != uint32(i) || term.Weight != 24 || term.Origin != "body" {
			t.Fatalf("occurrence%d changed %+v", i, term)
		}
	}
	t.Logf("repeated words %d bytes/op %d allocations/op", measured.AllocedBytesPerOp(), measured.AllocsPerOp())
	if measured.AllocedBytesPerOp() > 300<<10 || measured.AllocsPerOp() > 100 {
		t.Fatal("repeated words redo normalisation/stemming")
	}
}

func TestDocumentWordReusePreservesOriginsAndWeights(t *testing.T) {
	e := Extraction{Language: "pt", Tokens: []Token{
		{Text: "vulnerável", Position: 0, Weight: 24, Origin: "body"},
		{Text: "vulnerável", Position: 1, Weight: 168, Origin: "heading"},
		{Text: "vulnerável", Position: 2, Weight: 24, Origin: "attribute"},
		{Text: "HTTPServer🙂", Position: 3, Weight: 48, Origin: "body"},
		{Text: "HTTPServer🙂", Position: 4, Weight: 48, Origin: "heading"},
	}}
	got := AnalyseDocument(e)
	var want []Term
	for _, token := range e.Tokens {
		for _, word := range analyseWord(token.Text, ProfileFor(e.Language), token.Weight) {
			want = append(want, Term{Key: word.key, Surface: word.surface, Kind: word.kind, Variant: word.variant, Weight: word.weight, Position: token.Position, Origin: token.Origin})
		}
	}
	if !reflect.DeepEqual(got.Terms, want) {
		t.Fatalf("word reuse changed field-local data: %+v", got)
	}
	got.Terms[0].Key = "changed"
	if !reflect.DeepEqual(AnalyseDocument(e).Terms, want) {
		t.Fatal("analysis results share mutable storage")
	}
}

func TestWordReuseCollisionsAndEmptyWords(t *testing.T) {
	e := Extraction{Language: "en"}
	words := []string{"--", "a-b", "HTTPServer", "🙂", "vulnerável", "heron"}
	for i := 0; i < 500; i++ {
		raw := words[i%len(words)]
		if i%7 == 0 {
			raw = fmt.Sprintf("word%d", i)
		}
		e.Tokens = append(e.Tokens, Token{Text: raw, Position: uint32(i), Weight: uint8(24 * (1 + i%3)), Origin: []string{"body", "heading", "attribute"}[i%3]})
	}
	got := AnalyseDocument(e)
	var want []Term
	for _, token := range e.Tokens {
		for _, w := range analyseWord(token.Text, ProfileFor(e.Language), token.Weight) {
			want = append(want, Term{Key: w.key, Surface: w.surface, Kind: w.kind, Variant: w.variant, Weight: w.weight, Position: token.Position, Origin: token.Origin})
		}
	}
	if !reflect.DeepEqual(got.Terms, want) {
		t.Fatal("cache collisions or zero-term words changed output")
	}
}

func FuzzDocumentWordReuse(f *testing.F) {
	for _, seed := range []string{"heron heron", "nações vulnerável nações", "HTTPServer🙂 -- HTTPServer🙂", "Cafe\u0301 café", "한국어 한국어"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 8192 {
			return
		}
		for _, lang := range []string{"unknown", "en", "pt"} {
			e := Extraction{Language: lang}
			for i, raw := range strings.Fields(input) {
				e.Tokens = append(e.Tokens, Token{Text: raw, Position: uint32(i), Weight: uint8(24 * (1 + i%3)), Origin: []string{"body", "heading", "attribute"}[i%3]})
			}
			// Repeat enough words to exercise hits, collisions and output growth.
			original := append([]Token(nil), e.Tokens...)
			for round := 0; round < 2; round++ {
				for _, token := range original {
					token.Position = uint32(len(e.Tokens))
					e.Tokens = append(e.Tokens, token)
				}
			}
			got := AnalyseDocument(e)
			want := make([]Term, 0)
			for _, token := range e.Tokens {
				for _, w := range analyseWord(token.Text, ProfileFor(lang), token.Weight) {
					want = append(want, Term{Key: w.key, Surface: w.surface, Kind: w.kind, Variant: w.variant, Weight: w.weight, Position: token.Position, Origin: token.Origin})
				}
			}
			if !reflect.DeepEqual(got.Terms, want) {
				t.Fatalf("word reuse differs for %s", lang)
			}
		}
	})
}
