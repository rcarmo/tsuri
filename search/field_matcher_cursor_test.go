package search

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

func fieldMatcherFixture(t *testing.T) (*Engine, format.LanguageRoot, *MapFetcher) {
	t.Helper()
	var docs []index.FieldDocument
	for i, parts := range [][2]string{{"heron marsh", "title gull"}, {"heron", "marsh"}, {"body gull", "heron marsh"}} {
		_, a, err := analysis.AnalyseText(parts[0], "en", 24)
		if err != nil {
			t.Fatal(err)
		}
		_, title, err := analysis.AnalyseText(parts[1], "en", 48)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, index.FieldDocument{ID: uint32(i + 1), Fields: []index.FieldAnalysis{{Name: "body", Analysis: a}, {Name: "title", Analysis: title}}})
	}
	roots, files, err := index.BuildFieldTrees(docs, index.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2})
	if err != nil {
		t.Fatal(err)
	}
	fetch := &MapFetcher{Files: files}
	e := &Engine{fetcher: fetch, manifest: &format.Manifest{Schema: format.FieldManifestSchema, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Languages: []format.LanguageRoot{{Profile: "en", Documents: 3, TotalWords: 5, Fields: roots}}}}
	e.begin()
	return e, format.LanguageRoot{Profile: "en", Documents: 3, TotalWords: 5, Fields: roots}, fetch
}

func driveFieldMatcher(t *testing.T, c *fieldMatcherCursor, f *MapFetcher) ([]fieldClauseMatch, error) {
	t.Helper()
	for {
		s, err := c.next(context.Background())
		if err != nil {
			return nil, err
		}
		if s.Done {
			return s.Fields, nil
		}
		if s.Need == nil {
			t.Fatal("field matcher made no progress")
		}
		n := *s.Need
		b, err := f.Fetch(context.Background(), n.Desc.Path(), int64(n.Desc.StoredSize))
		if err := c.supply(context.Background(), n, b, err); err != nil {
			return nil, err
		}
	}
}

func TestFieldClauseMatcherPrefixAndFailure(t *testing.T) {
	for _, mode := range []string{"prefix", "missing", "corrupt", "cancel", "replacement", "closed"} {
		t.Run(mode, func(t *testing.T) {
			e, lang, f := fieldMatcherFixture(t)
			c := newFieldMatcherCursor(e, lang, parseQuery("hero*", "en")[0])
			defer c.close()
			if mode == "prefix" {
				fields, err := driveFieldMatcher(t, c, f)
				if err != nil {
					t.Fatal(err)
				}
				if len(fields) != 2 || len(fields[0].Units) != 1 || len(fields[0].Units[0]) != 2 || len(fields[1].Units[0]) != 1 {
					t.Fatalf("A-SC029-019 prefix fields: %+v", fields)
				}
				if _, ok := fields[0].Units[0][1]; !ok {
					t.Fatal("body1 missing")
				}
				if _, ok := fields[0].Units[0][2]; !ok {
					t.Fatal("body2 missing")
				}
				if _, ok := fields[1].Units[0][3]; !ok {
					t.Fatal("title3 missing")
				}
				return
			}
			s, err := c.next(context.Background())
			if err != nil || s.Need == nil {
				t.Fatalf("field pending: %+v %v", s, err)
			}
			n := *s.Need
			if mode == "cancel" {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				s, err = c.next(ctx)
			} else if mode == "replacement" {
				e.begin()
				s, err = c.next(context.Background())
			} else if mode == "closed" {
				c.close()
				s, err = c.next(context.Background())
			} else {
				b, fetchErr := f.Fetch(context.Background(), n.Desc.Path(), int64(n.Desc.StoredSize))
				if mode == "missing" {
					b = nil
					fetchErr = fmt.Errorf("missing")
				}
				if mode == "corrupt" {
					b = append([]byte(nil), b...)
					b[len(b)-1] ^= 1
				}
				err = c.supply(context.Background(), n, b, fetchErr)
			}
			if err == nil || s.Fields != nil || c.fields != nil || c.child != nil {
				t.Fatalf("A-SC029-020 partial/failure cleanup %s: %+v %v", mode, s, err)
			}
			if mode != "closed" {
				if _, again := c.next(context.Background()); again != err {
					t.Fatal("terminal error not retained")
				}
			}
		})
	}
}

func TestFieldClauseMatcherLateFailureNoPartial(t *testing.T) {
	e, lang, f := fieldMatcherFixture(t)
	c := newFieldMatcherCursor(e, lang, parseQuery(`"heron marsh"`, "en")[0])
	defer c.close()
	for {
		s, err := c.next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if s.Done {
			t.Fatal("late fault not reached")
		}
		n := *s.Need
		if c.field == 1 {
			if len(c.fields) != 1 {
				t.Fatal("first field not complete before late fault")
			}
			err = c.supply(context.Background(), n, nil, fmt.Errorf("late missing"))
			if err == nil || c.fields != nil || c.child != nil {
				t.Fatal("A-SC029-020 late failure exposed completed fields", err)
			}
			break
		}
		b, err := f.Fetch(context.Background(), n.Desc.Path(), int64(n.Desc.StoredSize))
		if err := c.supply(context.Background(), n, b, err); err != nil {
			t.Fatal(err)
		}
	}
	e.end(fmt.Errorf("failed field query"))
	e.begin()
	retry := newFieldMatcherCursor(e, lang, parseQuery(`"heron marsh"`, "en")[0])
	defer retry.close()
	fields, err := driveFieldMatcher(t, retry, f)
	if err != nil || len(fields) != 2 {
		t.Fatal("field failure poisoned later query", err)
	}
}

func TestFieldClauseMatcherLocalPhrase(t *testing.T) {
	e, lang, fetch := fieldMatcherFixture(t)
	c := newFieldMatcherCursor(e, lang, parseQuery(`"heron marsh"`, "en")[0])
	defer c.close()
	var fields []fieldClauseMatch
	for {
		s, err := c.next(context.Background())
		if err != nil {
			t.Fatalf("A-SC029-018 field matcher: %v", err)
		}
		if s.Done {
			fields = s.Fields
			break
		}
		if s.Need == nil {
			t.Fatal("no progress")
		}
		n := *s.Need
		b, err := fetch.Fetch(context.Background(), n.Desc.Path(), int64(n.Desc.StoredSize))
		if err := c.supply(context.Background(), n, b, err); err != nil {
			t.Fatal(err)
		}
	}
	if len(fields) != 2 {
		t.Fatalf("matched fields: %+v", fields)
	}
	for _, f := range fields {
		want := uint32(1)
		weight := float64(24)
		if f.Field.Name == "title" {
			want = 3
			weight = 48
		}
		if len(f.Units) != 2 {
			t.Fatalf("phrase units %s: %+v", f.Field.Name, f.Units)
		}
		for i, u := range f.Units {
			if len(u) != 1 || len(u[want]) != 1 || u[want][0].position != uint32(i) || u[want][0].value != weight {
				t.Fatalf("cross-field or wrong occurrence %s: %+v", f.Field.Name, u)
			}
		}
		if f.Words[want] != 2 {
			t.Fatalf("local length %s: %v", f.Field.Name, f.Words)
		}
	}
	for _, path := range fetch.Requests {
		if len(path) < 8 || path[:8] != "objects/" {
			t.Fatal("eager display fetch", path)
		}
	}
}
