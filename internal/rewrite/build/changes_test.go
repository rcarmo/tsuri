package build

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
)

func document(t testing.TB, key string) Document {
	t.Helper()
	extraction, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	extraction.Anchors = []analysis.Anchor{{ID: "a", Element: "p", Text: "alpha", EndPosition: 1}}
	extraction.Fields = &analysis.Fields{Meta: map[string]string{"z": "last", "a": "first"}, Filters: map[string][]string{"tag": {"two", "one", "one"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "2"}}}
	return Document{SourceKey: key, URL: "/" + key, Title: "Title", Extraction: extraction}
}

func TestNormaliseLastWins(t *testing.T) {
	a, b := document(t, "a"), document(t, "b")
	invalid := a
	invalid.URL = ""
	input := ChangeSet{Complete: true, Changes: []Change{{Upsert: &invalid}, {Upsert: &b}, {Remove: "b"}, {Upsert: &a}, {Remove: "gone"}}}
	got, err := Normalise(input)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Complete || len(got.Changes) != 3 || got.Changes[0].Upsert == nil || got.Changes[0].Upsert.SourceKey != "a" || got.Changes[1].Remove != "b" || got.Changes[2].Remove != "gone" {
		t.Fatalf("wrong winners: %+v", got)
	}
	if !reflect.DeepEqual(got.Changes[0].Upsert.Extraction.Fields.Filters["tag"], []string{"one", "two"}) {
		t.Fatal("filter set was not canonicalised")
	}
	if !reflect.DeepEqual(a.Extraction.Fields.Filters["tag"], []string{"two", "one", "one"}) {
		t.Fatal("caller filter values mutated")
	}
	got.Changes[0].Upsert.Extraction.Tokens[0].Text = "changed"
	got.Changes[0].Upsert.Extraction.Anchors[0].ID = "changed"
	got.Changes[0].Upsert.Extraction.Fields.Meta["a"] = "changed"
	got.Changes[0].Upsert.Extraction.Fields.Filters["tag"][0] = "changed"
	got.Changes[0].Upsert.Extraction.Fields.Sorts["rank"] = analysis.SortValue{}
	if a.Extraction.Tokens[0].Text != "alpha" || a.Extraction.Anchors[0].ID != "a" || a.Extraction.Fields.Meta["a"] != "first" || a.Extraction.Fields.Filters["tag"][0] != "two" || a.Extraction.Fields.Sorts["rank"].Value != "2" {
		t.Fatal("normalised document aliases input")
	}
}

func TestNormaliseRejectsInvalidInputs(t *testing.T) {
	valid := document(t, "a")
	emptyKey := valid
	emptyKey.SourceKey = ""
	emptyURL := valid
	emptyURL.URL = ""
	badUTF8 := valid
	badUTF8.Title = string([]byte{0xff})
	wrongKey := valid
	wrongKey.Extraction.SourceKey = "other"
	duplicate := document(t, "b")
	duplicate.URL = valid.URL
	cases := map[string][]Change{
		"empty": {{}}, "ambiguous": {{Upsert: &valid, Remove: "a"}}, "key": {{Upsert: &emptyKey}}, "url": {{Upsert: &emptyURL}}, "utf8": {{Upsert: &badUTF8}}, "extraction-key": {{Upsert: &wrongKey}}, "duplicate-url": {{Upsert: &valid}, {Upsert: &duplicate}}, "bad-removal": {{Remove: string([]byte{0xff})}},
	}
	for name, changes := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Normalise(ChangeSet{Changes: changes}); state.CodeOf(err) != state.CodeInvalidPlan {
				t.Fatal("accepted invalid inputs", err)
			}
		})
	}
	// URL uniqueness is evaluated after last-wins, so a removed collision is valid.
	if _, err := Normalise(ChangeSet{Changes: []Change{{Upsert: &valid}, {Upsert: &duplicate}, {Remove: "b"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestFingerprintCanonicalVector(t *testing.T) {
	d := Document{SourceKey: "a", URL: "/a", Title: "A", Extraction: analysis.Extraction{Profile: analysis.TextProfile, Language: "en"}}
	// Independently written CBOR: [analyser,[0,[]],"/a","A",[profile,"en","",[],[]],[],[],[]].
	raw, err := hex.DecodeString("887174737572692d616e616c797369732d7631820080622f616141856d74737572692d746578742d763162656e608080808080")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Fingerprint(state.Config{}, d)
	if err != nil {
		t.Fatal(err)
	}
	expected := sha256.Sum256(raw)
	if string(got) != hex.EncodeToString(expected[:]) {
		t.Fatalf("fingerprint %s, expected %x", got, expected)
	}
	d.SourceKey = "another"
	d.Extraction.SourceKey = "another"
	d.Extraction.Fields = &analysis.Fields{Meta: map[string]string{}, Filters: map[string][]string{}, Sorts: map[string]analysis.SortValue{}}
	same, err := Fingerprint(state.Config{}, d)
	if err != nil || same != got {
		t.Fatal("identity or empty collections affected fingerprint", err)
	}
}

func TestFingerprintCanonicalSets(t *testing.T) {
	a := document(t, "a")
	b := document(t, "a")
	b.Extraction.Fields.Meta = map[string]string{"a": "first", "z": "last"}
	b.Extraction.Fields.Filters["tag"] = []string{"one", "two"}
	first, err := Fingerprint(state.Config{}, a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Fingerprint(state.Config{}, b)
	if err != nil || first != second {
		t.Fatal("map/set ordering changed fingerprint", err)
	}
	if !reflect.DeepEqual(a.Extraction.Fields.Filters["tag"], []string{"two", "one", "one"}) {
		t.Fatal("fingerprint mutated input")
	}
}

func TestFingerprintBindsContent(t *testing.T) {
	original := document(t, "a")
	baseline, err := Fingerprint(state.Config{}, original)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Document){
		"url": func(d *Document) { d.URL = "/other" }, "title": func(d *Document) { d.Title += "!" }, "profile": func(d *Document) { d.Extraction.Profile = analysis.ExtractionProfile }, "language": func(d *Document) { d.Extraction.Language = "pt" }, "display": func(d *Document) { d.Extraction.DisplayText += "!" },
		"token-text": func(d *Document) { d.Extraction.Tokens[0].Text = "another" }, "token-start": func(d *Document) { d.Extraction.Tokens[0].Start++ }, "token-end": func(d *Document) { d.Extraction.Tokens[0].End++ }, "token-position": func(d *Document) { d.Extraction.Tokens[0].Position++ }, "token-weight": func(d *Document) { d.Extraction.Tokens[0].Weight++ }, "token-origin": func(d *Document) { d.Extraction.Tokens[0].Origin = "heading" },
		"anchor-id": func(d *Document) { d.Extraction.Anchors[0].ID += "!" }, "anchor-element": func(d *Document) { d.Extraction.Anchors[0].Element = "h1" }, "anchor-text": func(d *Document) { d.Extraction.Anchors[0].Text += "!" }, "anchor-start": func(d *Document) { d.Extraction.Anchors[0].StartPosition++ }, "anchor-end": func(d *Document) { d.Extraction.Anchors[0].EndPosition++ },
		"metadata": func(d *Document) { d.Extraction.Fields.Meta["z"] += "!" }, "filters": func(d *Document) { d.Extraction.Fields.Filters["tag"] = []string{"other"} }, "sort-type": func(d *Document) {
			d.Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: analysis.SortString, Value: "2"}
		}, "sort-value": func(d *Document) {
			d.Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: analysis.SortNumber, Value: "3"}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			d := document(t, "a")
			change(&d)
			got, err := Fingerprint(state.Config{}, d)
			if err != nil || got == baseline {
				t.Fatal("component not bound", err)
			}
		})
	}
	d := document(t, "a")
	got, err := Fingerprint(state.Config{Metadata: []string{"a"}}, d)
	if err != nil || got == baseline {
		t.Fatal("configuration not bound", err)
	}
	for _, config := range []state.Config{{FormatMinor: 1}, {Metadata: []string{"z", "a"}}, {Metadata: []string{"a", "a"}}} {
		if _, err := Fingerprint(config, d); state.CodeOf(err) != state.CodeInvalidPlan {
			t.Fatal("invalid configuration accepted", err)
		}
	}
}
