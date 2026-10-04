package analysis

import (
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
