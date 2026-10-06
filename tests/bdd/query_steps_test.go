//go:build bdd

package bdd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/cucumber/godog"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

type queryCase struct {
	ID         string              `json:"id"`
	Profile    string              `json:"profile"`
	Query      string              `json:"query"`
	Results    []string            `json:"results"`
	Ordered    bool                `json:"ordered"`
	Highlights map[string][]string `json:"highlights"`
}

type queryWorld struct {
	root     string
	pages    map[string]analysis.Extraction
	expected struct {
		Schema  string      `json:"schema"`
		Ranking string      `json:"ranking"`
		Queries []queryCase `json:"queries"`
	}
	engine *search.Engine
	got    map[string][]search.Result
}

func (w *queryWorld) dir() string { return filepath.Join(w.root, "testdata", "fixtures", "query") }

func (w *queryWorld) reviewedFixtures() error {
	b, err := os.ReadFile(filepath.Join(w.dir(), "expected.json"))
	if err != nil {
		return err
	}
	if err := decodeStrict(b, &w.expected); err != nil {
		return err
	}
	names, err := filepath.Glob(filepath.Join(w.dir(), "*.html"))
	if err != nil {
		return err
	}
	w.pages = map[string]analysis.Extraction{}
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			return err
		}
		key := strings.TrimSuffix(filepath.Base(n), ".html")
		if w.pages[key], err = analysis.ExtractHTML(key, b); err != nil {
			return err
		}
	}
	// Precondition: run.html has distinct surfaces sharing one key.
	surfaces := map[string]map[string]bool{}
	for _, t := range analysis.AnalyseDocument(w.pages["run"]).Terms {
		if surfaces[t.Key] == nil {
			surfaces[t.Key] = map[string]bool{}
		}
		surfaces[t.Key][t.Surface] = true
	}
	if len(surfaces["run"]) < 2 {
		return fmt.Errorf("run.html does not give two surfaces for key run: %v", surfaces["run"])
	}
	return nil
}

func (w *queryWorld) variantsAndCompounds() error {
	shared := func(page string, ok func(analysis.Term) bool) bool {
		a := analysis.AnalyseDocument(w.pages[page])
		for _, t := range a.Terms {
			if !ok(t) {
				continue
			}
			for _, u := range a.Terms {
				if u.Position == t.Position && u.Kind == analysis.KindWord && !u.Variant {
					return true
				}
			}
		}
		return false
	}
	if !shared("alema", func(t analysis.Term) bool { return t.Variant }) {
		return fmt.Errorf("alema.html has no variant term sharing a word's position")
	}
	if !shared("camel", func(t analysis.Term) bool { return t.Kind == analysis.KindCompound }) {
		return fmt.Errorf("camel.html has no compound part sharing a word's position")
	}
	return nil
}

func (w *queryWorld) runQueries() error {
	var changes []build.Change
	keys := make([]string, 0, len(w.pages))
	for k := range w.pages {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: k, URL: "/" + k + ".html", Title: k, Extraction: w.pages[k]}})
	}
	sink := build.MemorySink{}
	// One term per leaf, so prefix and inverse-prefix routing cross leaves.
	plan, err := build.Prepare(context.Background(), state.New("query-fixture", build.Defaults(state.Options{LeafBytes: 1, Fanout: 3})), changes, sink)
	if err != nil {
		return err
	}
	sink["head.json"] = plan.Head
	if w.engine, err = search.Open(context.Background(), &search.MapFetcher{Files: sink}); err != nil {
		return err
	}
	if w.engine.Manifest().Ranking != w.expected.Ranking {
		return fmt.Errorf("manifest ranking %s, expectations for %s", w.engine.Manifest().Ranking, w.expected.Ranking)
	}
	w.got = map[string][]search.Result{}
	for _, q := range w.expected.Queries {
		rs, err := w.engine.Search(context.Background(), q.Query, q.Profile)
		if err != nil {
			return fmt.Errorf("%s %q: %w", q.ID, q.Query, err)
		}
		for i := range rs {
			resolved, err := w.engine.ResolveReference(context.Background(), rs[i].Reference())
			if err != nil {
				return err
			}
			rs[i].URL = resolved.URL
		}
		w.got[q.ID] = rs
	}
	return nil
}

func urls(rs []search.Result) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.URL)
	}
	return out
}

func (w *queryWorld) documentsMatch() error {
	var bad []string
	for _, q := range w.expected.Queries {
		got := urls(w.got[q.ID])
		sorted := slices.Clone(got)
		sort.Strings(sorted)
		want := slices.Clone(q.Results)
		sort.Strings(want)
		if !slices.Equal(sorted, want) {
			bad = append(bad, fmt.Sprintf("%s %q: got %v, want %v", q.ID, q.Query, got, q.Results))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("A-SC021-001 %s", strings.Join(bad, "; "))
	}
	return nil
}

func (w *queryWorld) rankingAndHighlights() error {
	var bad []string
	for _, q := range w.expected.Queries {
		rs := w.got[q.ID]
		if q.Ordered && !slices.Equal(urls(rs), q.Results) {
			bad = append(bad, fmt.Sprintf("%s %q order %v, want %v", q.ID, q.Query, urls(rs), q.Results))
		}
		for _, r := range rs {
			want, ok := q.Highlights[r.URL]
			if !ok {
				continue
			}
			f, err := w.engine.Fragment(context.Background(), r)
			if err != nil {
				return err
			}
			x := search.MakeExcerpt(f, r.Positions, search.DefaultWindow)
			got := x.Highlights()
			units := utf16.Encode([]rune(x.Text))
			var viaUTF16 []string
			for _, u := range x.UTF16 {
				viaUTF16 = append(viaUTF16, string(utf16.Decode(units[u.Start:u.End])))
			}
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(viaUTF16, want) {
				bad = append(bad, fmt.Sprintf("%s %q %s highlights %q (UTF-16 %q), want %q", q.ID, q.Query, r.URL, got, viaUTF16, want))
			}
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("A-SC021-002 %s", strings.Join(bad, "; "))
	}
	return nil
}

func initializeQuerySteps(ctx *godog.ScenarioContext, root string) {
	w := &queryWorld{root: root}
	ctx.Step(`^reviewed fixtures where distinct surface tokens share a stemmed retrieval key$`, w.reviewedFixtures)
	ctx.Step(`^the fixtures include diacritic variants and compound parts at shared positions$`, w.variantsAndCompounds)
	ctx.Step(`^I run exact, prefix and quoted queries under the pinned profile$`, w.runQueries)
	ctx.Step(`^matched documents and phrase eligibility equal the reviewed expectations$`, w.documentsMatch)
	ctx.Step(`^variant ranking and highlight spans retain the correct surface occurrences$`, w.rankingAndHighlights)
}
