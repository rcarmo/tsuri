package analysis

import (
	"fmt"
	"reflect"
	"testing"
)

func keys(ts []indexable) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.kind + ":" + t.key
	}
	return out
}

func TestDocumentAnalysisStorage(t *testing.T) {
	e := Extraction{Language: "en"}
	for i := 0; i < 300; i++ {
		e.Tokens = append(e.Tokens, Token{Text: fmt.Sprintf("word%d", i), Position: uint32(i), Weight: 24, Origin: "body"})
	}
	got := AnalyseDocument(e)
	if len(got.Terms) != 300 || got.WordCount != 300 {
		t.Fatalf("A-SC029-055 analysis count: %+v", got)
	}
	got.Terms[0].Position = 2
	if e.Tokens[0].Position != 0 || AnalyseDocument(e).Terms[0].Position != 0 {
		t.Fatal("analysis aliases input or later output")
	}
	if AnalyseDocument(Extraction{}).Terms == nil {
		t.Fatal("empty analysis changed JSON shape")
	}
}

func TestAnalyseWordRules(t *testing.T) {
	en, un := ProfileFor("en"), ProfileFor("")
	cases := []struct {
		raw  string
		p    Profile
		want []string
	}{
		{"İstanbul", un, []string{"word:istanbul"}},
		{"ıstanbul", un, []string{"word:ıstanbul"}},
		{"ΣΟΦΟΣ", un, []string{"word:σοφοσ"}},
		{"σοφος", un, []string{"word:σοφοσ"}},
		{"Cafe\u0301", un, []string{"word:cafe"}},
		{"STRASSE", un, []string{"word:strasse"}},
		{"Straße", un, []string{"word:straße"}},
		{"getHTTPResponse", un, []string{"word:gethttpresponse", "compound:get", "compound:http", "compound:response"}},
		{"a-b", un, []string{"word:ab"}},
		{"--", un, nil},
		{"🇵🇹!", un, []string{"emoji:🇵🇹"}},
		{"👍🏽ok", un, []string{"word:ok", "emoji:👍🏽"}},
		{"Fishing", en, []string{"word:fish"}},
		{"한국어", un, []string{"word:한국어"}},
	}
	for _, c := range cases {
		if got := keys(analyseWord(c.raw, c.p, 24)); !reflect.DeepEqual(got, c.want) && !(len(got) == 0 && len(c.want) == 0) {
			t.Errorf("analyseWord(%q) = %v, want %v", c.raw, got, c.want)
		}
	}
}

func TestCompoundWeights(t *testing.T) {
	ws := func(w uint8) []uint8 {
		var out []uint8
		for _, t := range analyseWord("oneTwoThree", ProfileFor(""), w) {
			out = append(out, t.weight)
		}
		return out
	}
	if got := ws(24); !reflect.DeepEqual(got, []uint8{24, 8, 8, 8}) {
		t.Errorf("weight 24: %v", got)
	}
	if got := ws(2); !reflect.DeepEqual(got, []uint8{2, 1, 1, 1}) {
		t.Errorf("weight 2: %v", got)
	}
	if got := ws(0); !reflect.DeepEqual(got, []uint8{0, 0, 0, 0}) {
		t.Errorf("weight 0: %v", got)
	}
}

func TestQueryWhitespace(t *testing.T) {
	got := AnalyseQuery("a\u00a0b\u200bc \u3000 —", "unknown")
	if len(got) != 2 || got[0].Terms[0].Key != "a" || got[1].Text != "b\u200bc" || got[1].Terms[0].Key != "bc" || got[1].Terms[0].Position != 1 {
		t.Fatalf("AnalyseQuery = %+v", got)
	}
}

func TestDocumentPositions(t *testing.T) {
	e, err := ExtractHTML("k", []byte("<html lang=pt><body><p>Olá &amp; mundo</p><p>fim</p></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	a := AnalyseDocument(e)
	if a.Profile != ProfilePortuguese || a.WordCount != 3 || len(a.Terms) != 3 || a.Terms[1].Position != 1 || a.Terms[2].Position != 2 {
		t.Fatalf("analysis = %+v", a)
	}
}

func TestPortugueseKeys(t *testing.T) {
	p := ProfileFor("pt")
	same := [][]string{
		{"nação", "nações", "nacao", "nacoes", "NAÇÕES"},
		{"informação", "informações", "informacao", "informacoes"},
		{"pão", "pães", "pao", "paes"},
		{"mão", "mãos"},
		{"coração", "coraçoes", "coracões"},
	}
	for _, group := range same {
		want, _, _ := p.Keys(lowerTermRunes(group[0]))
		for _, w := range group[1:] {
			if got, _, _ := p.Keys(lowerTermRunes(w)); got != want {
				t.Errorf("Keys(%q) = %q, want %q as for %q", w, got, want, group[0])
			}
		}
	}
	// "ao" (a + o) is too short for ending restoration.
	if k, _, _ := p.Keys("ao"); k != "ao" {
		t.Errorf("Keys(ao) = %q", k)
	}
	// A variant appears only when the folded spelling gives another key.
	if k, v, ok := p.Keys("vulnerável"); !ok || k != "vulner" || v != "vulneravel" {
		t.Errorf("Keys(vulnerável) = %q, %q, %v", k, v, ok)
	}
	if _, _, ok := p.Keys("nações"); ok {
		t.Error("nações has a redundant variant")
	}
	// English and unknown profiles never produce variants.
	for _, prof := range []Profile{ProfileFor("en"), ProfileFor("")} {
		if _, _, ok := prof.Keys("résumé"); ok {
			t.Errorf("%s produced a variant", prof.Name)
		}
	}
}

func TestPortuguesePreparationDomain(t *testing.T) {
	for in, want := range map[string]string{
		"1ao": "1ao", "x2coes": "x2coes", "ao": "ao", "nao": "não", "nacoes": "nação",
		"mãos": "mão", "ões": "ões", "a1ões": "a1ões", "cafe": "cafe",
	} {
		if got := preparePortuguese(in); got != want {
			t.Errorf("preparePortuguese(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNoEmptyKeys checks TSURI-003.5: a token that folds to nothing, such
// as a lone combining mark, emits no term, in documents or in queries.
func TestNoEmptyKeys(t *testing.T) {
	e, err := ExtractHTML("a", []byte("<html lang=\"en\"><body><p>heron \u0301 tide x\u0301-\u0301</p></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	a := AnalyseDocument(e)
	for _, term := range a.Terms {
		if term.Key == "" {
			t.Errorf("document term with an empty key: %+v", term)
		}
	}
	if len(a.Terms) == 0 {
		t.Fatal("no terms for heron and tide")
	}
	if ws := AnalyseQuery("\u0301", "en"); len(ws) != 0 {
		t.Errorf("query of a lone combining mark gives %+v", ws)
	}
}

// TSURI-003.7 and TSURI-004.1–004.2: mixed tokens retain emoji clusters,
// duplicate occurrences and the original display span.
func TestMixedEmojiOccurrencesAndDisplaySpans(t *testing.T) {
	cases := []struct {
		raw   string
		end   uint32
		emoji []string
	}{
		{"👍🏽ok", 10, []string{"👍🏽"}},
		{"ok👍🏽", 10, []string{"👍🏽"}},
		{"🎣ok🎣", 10, []string{"🎣", "🎣"}},
		{"👨‍👩‍👧‍👦ok", 27, []string{"👨‍👩‍👧‍👦"}},
		{"🇵🇹ok", 10, []string{"🇵🇹"}},
	}
	for _, c := range cases {
		t.Run(c.raw, func(t *testing.T) {
			e := extract(t, "<body>"+c.raw+"</body>")
			wantToken := []Token{{Text: c.raw, Start: 0, End: c.end, Position: 0, Weight: 24, Origin: "body"}}
			if e.DisplayText != c.raw || !reflect.DeepEqual(e.Tokens, wantToken) {
				t.Fatalf("display = %q, tokens = %+v, want %q and %+v", e.DisplayText, e.Tokens, c.raw, wantToken)
			}
			wantTerms := []Term{{Key: "ok", Surface: "ok", Position: 0, Weight: 24, Origin: "body", Kind: KindWord}}
			for _, cluster := range c.emoji {
				wantTerms = append(wantTerms, Term{Key: cluster, Surface: cluster, Position: 0, Weight: 24, Origin: "body", Kind: KindEmoji})
			}
			a := AnalyseDocument(e)
			if a.WordCount != 1 || !reflect.DeepEqual(a.Terms, wantTerms) {
				t.Fatalf("analysis = %+v, want one token and %+v", a, wantTerms)
			}
			q := AnalyseQuery(c.emoji[0], "unknown")
			wantQuery := []QueryWord{{Text: c.emoji[0], Terms: []Term{{Key: c.emoji[0], Surface: c.emoji[0], Kind: KindEmoji}}}}
			if !reflect.DeepEqual(q, wantQuery) {
				t.Fatalf("query = %+v, want %+v", q, wantQuery)
			}
		})
	}
}
