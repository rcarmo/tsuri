package analysis

import (
	"fmt"
	"testing"
)

func TestDocumentAnalysisAllocation(t *testing.T) {
	e := Extraction{Language: "en"}
	for i := 0; i < 300; i++ {
		e.Tokens = append(e.Tokens, Token{Text: fmt.Sprintf("word%d", i), Position: uint32(i), Weight: 24, Origin: "body"})
	}
	var a Analysis
	measured := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			a = AnalyseDocument(e)
		}
	})
	if a.WordCount != 300 || len(a.Terms) != 300 || a.Profile != "en" || a.Version != AnalyserVersion {
		t.Fatalf("A-SC029-055 lost analysis: %+v", a)
	}
	for i, term := range a.Terms {
		if term.Key != fmt.Sprintf("word%d", i) || term.Surface != e.Tokens[i].Text || term.Position != uint32(i) || term.Weight != 24 || term.Origin != "body" || term.Kind != KindWord || term.Variant {
			t.Fatalf("A-SC029-055 changed term%d: %+v", i, term)
		}
	}
	a.Terms[0].Key = "changed"
	if e.Tokens[0].Text != "word0" || AnalyseDocument(e).Terms[0].Key != "word0" {
		t.Fatal("A-SC029-055 analysis aliases input or later output")
	}
	t.Logf("analysis %d bytes/op", measured.AllocedBytesPerOp())
	if measured.AllocedBytesPerOp() > 96<<10 {
		t.Fatalf("A-SC029-055 allocated%d;want<=96KiB", measured.AllocedBytesPerOp())
	}
}
