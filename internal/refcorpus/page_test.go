package refcorpus

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestPageFieldsDeterminismAndIndependentRevisions(t *testing.T) {
	g, err := New(R65k())
	if err != nil {
		t.Fatal(err)
	}
	langs := map[string]int{}
	for i := range 200 {
		p, err := g.Page(i, Rev{})
		if err != nil {
			t.Fatal(err)
		}
		same, _ := g.Page(i, Rev{})
		if p != same {
			t.Fatal("page not reproducible")
		}
		ex, err := analysis.ExtractHTML(p.Key, []byte(p.HTML))
		if err != nil {
			t.Fatal(err)
		}
		langs[p.Lang]++
		if ex.Language != p.Lang || len(ex.Tokens) < 50 || len(ex.Tokens) != p.BodyTokens || len(ex.Anchors) == 0 || ex.Fields == nil {
			t.Fatalf("page %d: missing language/body/headings", i)
		}
		f := ex.Fields
		if len(f.Meta) != 2 || f.Meta["description"] == "" || f.Meta["summary"] == "" || len(f.Filters) != 3 || len(f.Filters["tag"]) < 1 || len(f.Filters["tag"]) > 5 || len(f.Sorts) != 2 || f.Sorts["date"].Type != "number" || f.Sorts["title"].Type != "string" {
			t.Fatalf("page %d: wrong fields: %+v", i, f)
		}
		if strings.Contains(ex.DisplayText, "navigation-marker") || strings.Contains(ex.DisplayText, "footer-marker") {
			t.Fatal("excluded HTML leaked")
		}
		for _, rev := range []Rev{{Body: 1}, {Meta: 1}, {Tag: 1}} {
			edited, err := g.Page(i, rev)
			if err != nil {
				t.Fatal(err)
			}
			if edited == p || edited.Key != p.Key || edited.URL != p.URL || edited.Lang != p.Lang {
				t.Fatal("revision must change only content")
			}
			changed, _ := analysis.ExtractHTML(edited.Key, []byte(edited.HTML))
			if rev.Body == 0 && changed.DisplayText != ex.DisplayText {
				t.Fatal("metadata/tag edit changed body")
			}
			if rev.Tag > 0 && reflect.DeepEqual(changed.Fields.Filters["tag"], f.Filters["tag"]) {
				t.Fatal("tag revision changed no memberships")
			}
			reverted, _ := g.Page(i, Rev{})
			if reverted != p {
				t.Fatal("reverting revisions changed original bytes")
			}
			if changed.Fields.Sorts["date"] != f.Sorts["date"] || changed.Fields.Sorts["title"] != f.Sorts["title"] {
				t.Fatal("edit changed sorts")
			}
		}
	}
	if langs["en"] < 100 || langs["pt"] < 30 {
		t.Fatalf("language distribution: %v", langs)
	}
}

func TestReferenceCorpusLengthDistribution(t *testing.T) {
	g, err := New(R65k())
	if err != nil {
		t.Fatal(err)
	}
	total, english := 0, 0
	for i := range 10000 {
		p, err := g.Page(i, Rev{})
		if err != nil {
			t.Fatal(err)
		}
		if p.Lang == "en" {
			english++
		}
		total += p.BodyTokens
	}
	mean := float64(total) / 10000
	if mean < 760 || mean > 840 || english < 6800 || english > 7200 {
		t.Fatalf("mean %.2f, English %d/10000", mean, english)
	}
	t.Logf("mean body tokens %.2f; English %d/10000", mean, english)
}

func TestInvalidProfilesAndIndicesFail(t *testing.T) {
	for _, mutate := range []func(*Profile){func(p *Profile) { p.Pages = -1 }, func(p *Profile) { p.EnglishPercent = 101 }, func(p *Profile) { p.Languages[0].Words = 100 }, func(p *Profile) { p.Languages[1].Code = "xx" }} {
		p := R65k()
		mutate(&p)
		if _, err := New(p); err == nil {
			t.Fatalf("accepted bad profile %+v", p)
		}
	}
	g, _ := New(R65k())
	for _, i := range []int{-1, 1000000} {
		if _, err := g.Page(i, Rev{}); err == nil {
			t.Fatal("invalid index accepted")
		}
	}
}

func TestTagRevisionAlwaysChangesMembership(t *testing.T) {
	g, _ := New(R65k())
	for i := range 1000 {
		previous := g.tags(i, 0)
		slices.Sort(previous)
		for rev := uint32(1); rev < 8; rev++ {
			next := g.tags(i, rev)
			slices.Sort(next)
			if slices.Equal(previous, next) {
				t.Fatalf("page %d revision %d unchanged", i, rev)
			}
			previous = next
		}
	}
}
