package search

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

// fieldGeneration builds an en generation with filters and sorts through
// package build.
func fieldGeneration(t *testing.T) map[string][]byte {
	t.Helper()
	pages := map[string]string{
		"a": `<html lang="en"><body data-tsuri-filter="tag:fish" data-tsuri-sort="rank:2"><p>Salmon swim</p></body></html>`,
		"b": `<html lang="en"><body data-tsuri-filter="tag:river" data-tsuri-sort="rank:10"><p>River salmon</p></body></html>`,
		"c": `<html lang="en"><body><p data-tsuri-filter="tag">fish</p><p>Boats</p></body></html>`,
		"d": `<html lang="pt"><body><p data-tsuri-filter="tag:fish">Peixe</p></body></html>`,
	}
	var changes []build.Change
	for k, h := range pages {
		e, err := analysis.ExtractHTML(k, []byte(h))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: k, URL: "/" + k, Extraction: e}})
	}
	sink := build.MemorySink{}
	plan, err := build.Prepare(context.Background(), state.New("f", state.Options{}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"head.json": plan.Head}
	for p, b := range sink {
		files[p] = b
	}
	return files
}

func TestQueryFiltersSortsAndFacets(t *testing.T) {
	eng, err := Open(context.Background(), &MapFetcher{Files: fieldGeneration(t)})
	if err != nil {
		t.Fatal(err)
	}
	urls := func(rs []Result) []string {
		var out []string
		for _, r := range rs {
			resolved, err := eng.ResolveReference(context.Background(), r.Reference())
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, resolved.URL)
		}
		return out
	}
	resp, err := eng.Query(context.Background(), Request{Text: "salmon", Profile: "en", Filters: []Filter{{Field: "tag", None: []string{"river"}}}, Facets: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := urls(resp.Results); !reflect.DeepEqual(got, []string{"/a"}) {
		t.Errorf("salmon without river: %v", got)
	}
	if want := map[string]map[string]int{"tag": {"fish": 1, "river": 0}}; !reflect.DeepEqual(resp.Facets, want) {
		t.Errorf("facets %v", resp.Facets)
	}
	resp, err = eng.Query(context.Background(), Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"fish", "river"}}}, Sort: &Sort{Field: "rank", Descending: true}})
	if err != nil {
		t.Fatal(err)
	}
	if got := urls(resp.Results); !reflect.DeepEqual(got, []string{"/b", "/a", "/c"}) {
		t.Errorf("rank descending, missing last: %v", got)
	}
	resp, err = eng.Query(context.Background(), Request{Profile: "en", Filters: []Filter{{Field: "tag", None: []string{"river"}}}})
	if err != nil || resp.Results != nil {
		t.Errorf("negation alone: %v, %v", resp.Results, err)
	}
	resp, err = eng.Query(context.Background(), Request{Text: "salmon", Profile: "xx", Facets: true})
	if err != nil || resp.Results != nil || resp.Facets == nil || len(resp.Facets) != 0 {
		t.Errorf("unknown profile: %+v, %v", resp, err)
	}
	all, err := eng.FilterValues(context.Background(), "en")
	if err != nil || !reflect.DeepEqual(all, map[string]map[string]int{"tag": {"fish": 2, "river": 1}}) {
		t.Errorf("filter values %v, %v", all, err)
	}
}

func TestVerifyChecksFiltersAndSorts(t *testing.T) {
	if _, err := Verify(context.Background(), &MapFetcher{Files: fieldGeneration(t)}); err != nil {
		t.Fatalf("valid generation: %v", err)
	}
	t.Run("membership", func(t *testing.T) {
		g := open(t, fieldGeneration(t))
		root := g.get(*g.en().Filters).(*format.Directory)
		e := g.entry(root, format.FilterKey("tag", "fish"))
		leaf := g.get(e.Descriptor()).(*format.FilterLeaf)
		leaf.Memberships[0].Docs = leaf.Memberships[0].Docs[:1]
		setDescriptor(e, g.put(leaf))
		d := g.put(root)
		g.en().Filters = &d
		verifyFails(t, "fragment lists a filter without membership", g.commit())
	})
	t.Run("stale membership in another profile", func(t *testing.T) {
		g := open(t, fieldGeneration(t))
		var pt *format.LanguageRoot
		for i := range g.m.Languages {
			if g.m.Languages[i].Profile == "pt" {
				pt = &g.m.Languages[i]
			}
		}
		key := format.FilterKey("tag", "fish")
		ptLeaf := g.get(g.entry(g.get(*pt.Filters).(*format.Directory), key).Descriptor()).(*format.FilterLeaf)
		d := ptLeaf.Memberships[0].IDs()[0]
		root := g.get(*g.en().Filters).(*format.Directory)
		e := g.entry(root, key)
		leaf := g.get(e.Descriptor()).(*format.FilterLeaf)
		ids := append(leaf.Memberships[0].IDs(), d)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		var prev uint32
		leaf.Memberships[0].Docs = nil
		for _, id := range ids {
			leaf.Memberships[0].Docs = append(leaf.Memberships[0].Docs, id-prev)
			prev = id
		}
		setDescriptor(e, g.put(leaf))
		rd := g.put(root)
		g.en().Filters = &rd
		verifyFails(t, "pt document in the en filter tree", g.commit())
	})
	t.Run("filter root role", func(t *testing.T) {
		g := open(t, fieldGeneration(t))
		g.en().Filters = &g.m.Documents
		verifyFails(t, "document tree as filter tree", g.commit())
	})
	t.Run("sort type", func(t *testing.T) {
		g := open(t, fieldGeneration(t))
		g.m.Sorts["rank"] = format.SortString
		files := g.commit()
		verifyFails(t, "manifest sort type", files)
		eng, err := Open(context.Background(), &MapFetcher{Files: files})
		if err != nil {
			t.Fatal(err)
		}
		mustFail(t, "sort by mistyped field", func() ([]Result, error) {
			r, err := eng.Query(context.Background(), Request{Text: "salmon", Profile: "en", Sort: &Sort{Field: "rank"}})
			return r.Results, err
		})
	})
	t.Run("unused sort", func(t *testing.T) {
		g := open(t, fieldGeneration(t))
		g.m.Sorts["date"] = format.SortString
		verifyFails(t, "unused manifest sort", g.commit())
	})
}
