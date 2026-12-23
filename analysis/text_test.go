package analysis

import (
	"reflect"
	"testing"
)

func TestExtractTextMatchesAnalysisCoordinates(t *testing.T) {
	for _, value := range []string{"", "heron  marsh", "ação HTTPServer 👩‍💻", "heron <tag>", string([]byte{0xff})} {
		e, err := ExtractText(value, "pt", 48)
		analysed, _, analysisErr := AnalyseText(value, "pt", 48)
		if (err == nil) != (analysisErr == nil) || !reflect.DeepEqual(e, analysed) {
			t.Fatal("plain extraction coordinates differ")
		}
		if err != nil && !reflect.DeepEqual(e, Extraction{}) {
			t.Fatal("partial invalid extraction")
		}
	}
}

func TestAnalyseTextLocalCoordinates(t *testing.T) {
	fields := []struct {
		text, language, display string
		weight                  uint8
		tokens                  []Token
		terms                   []Term
	}{
		{" \t<b>Herons</b>\u00a0🙂\u200b\u2060\ufeff & ", "en", "<b>Herons</b> 🙂 &", 48,
			[]Token{{Text: "<b>Herons</b>", Start: 0, End: 13, Position: 0, Weight: 48, Origin: "body"}, {Text: "🙂", Start: 14, End: 18, Position: 1, Weight: 48, Origin: "body"}},
			[]Term{{Key: "bheronsb", Surface: "bheronsb", Position: 0, Weight: 48, Origin: "body", Kind: KindWord}, {Key: "heron", Surface: "herons", Position: 0, Weight: 48, Origin: "body", Kind: KindCompound}, {Key: "🙂", Surface: "🙂", Position: 1, Weight: 48, Origin: "body", Kind: KindEmoji}}},
		{"re\u0301sume\u0301\n&\t東京", "unknown", "re\u0301sume\u0301 & 東京", 24,
			[]Token{{Text: "re\u0301sume\u0301", Start: 0, End: 10, Position: 0, Weight: 24, Origin: "body"}, {Text: "東", Start: 13, End: 16, Position: 1, Weight: 24, Origin: "body"}, {Text: "京", Start: 16, End: 19, Position: 2, Weight: 24, Origin: "body"}},
			[]Term{{Key: "resume", Surface: "résumé", Position: 0, Weight: 24, Origin: "body", Kind: KindWord}, {Key: "東", Surface: "東", Position: 1, Weight: 24, Origin: "body", Kind: KindWord}, {Key: "京", Surface: "京", Position: 2, Weight: 24, Origin: "body", Kind: KindWord}}},
	}
	for _, f := range fields {
		e, a, err := AnalyseText(f.text, f.language, f.weight)
		if err != nil {
			t.Fatal(err)
		}
		if e.DisplayText != f.display || e.Profile != "tsuri-text-v1" || e.Language != f.language || e.Fields != nil || len(e.Anchors) != 0 || !reflect.DeepEqual(e.Tokens, f.tokens) {
			t.Fatalf("A-SC029-001 plain text extraction\n got%+v\n want display%q tokens%+v", e, f.display, f.tokens)
		}
		if a.Version != AnalyserVersion || a.Profile != f.language || a.WordCount != uint32(len(f.tokens)) || !reflect.DeepEqual(a.Terms, f.terms) {
			t.Fatalf("A-SC029-001 analysis %+v want%+v", a, f.terms)
		}
		e.Tokens[0].Text = "mutated"
		a.Terms[0].Key = "mutated"
		again, b, err := AnalyseText(f.text, f.language, f.weight)
		if err != nil || !reflect.DeepEqual(again.Tokens, f.tokens) || !reflect.DeepEqual(b.Terms, f.terms) {
			t.Fatal("A-SC029-001 field ownership", err)
		}
	}
}

func TestAnalyseTextBoundaries(t *testing.T) {
	for _, text := range []string{"", " \n\t", " & -- ! "} {
		e, a, err := AnalyseText(text, "pt", 0)
		if err != nil || len(e.Tokens) != 0 || len(a.Terms) != 0 || a.WordCount != 0 {
			t.Fatalf("A-SC029-002 empty text %q: %+v/%+v %v", text, e, a, err)
		}
	}
	e, a, err := AnalyseText("informação 🙂", "pt", 0)
	if err != nil || len(e.Tokens) != 2 || e.Tokens[0].Position != 0 || e.Tokens[0].Weight != 0 || a.Profile != "pt" || a.WordCount != 2 {
		t.Fatalf("A-SC029-002 Portuguese %+v/%+v %v", e, a, err)
	}
	found := false
	for _, term := range a.Terms {
		if term.Weight != 0 {
			t.Fatal("A-SC029-002 zero weight changed")
		}
		if term.Key == "inform" {
			found = true
		}
	}
	if !found {
		t.Fatal("A-SC029-002 Portuguese key missing")
	}
	e, a, err = AnalyseText(string([]byte{'a', 0xff, 'b'}), "en", 24)
	if err == nil || !reflect.DeepEqual(e, Extraction{}) || !reflect.DeepEqual(a, Analysis{}) {
		t.Fatalf("A-SC029-002 malformed UTF8 output %+v/%+v %v", e, a, err)
	}
}
