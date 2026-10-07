package analysis

import (
	"reflect"
	"testing"
	"unicode/utf8"
)

func FuzzAnalyseText(f *testing.F) {
	for _, text := range []string{"heron marsh", "informações ação", "HTTPServer 👩‍💻", "", string([]byte{0xff})} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 64<<10 {
			t.Skip()
		}
		e, a, err := AnalyseText(text, "en", 24)
		if !utf8.ValidString(text) {
			if err == nil || !reflect.DeepEqual(e, Extraction{}) || !reflect.DeepEqual(a, Analysis{}) {
				t.Fatal("invalid UTF-8 produced partial output")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if !utf8.ValidString(e.DisplayText) || a.WordCount != uint32(len(e.Tokens)) {
			t.Fatal("invalid display or word count")
		}
		for i, token := range e.Tokens {
			if token.Position != uint32(i) || token.Start > token.End || int(token.End) > len(e.DisplayText) || e.DisplayText[token.Start:token.End] != token.Text {
				t.Fatal("invalid token coordinates")
			}
		}
		for _, term := range a.Terms {
			if term.Position >= a.WordCount {
				t.Fatal("term outside display coordinates")
			}
		}
		if !reflect.DeepEqual(a, AnalyseDocument(e)) {
			t.Fatal("nondeterministic analysis")
		}
	})
}
