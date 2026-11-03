package querydriver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/cucumber/godog"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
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
	totals map[string]int
}

func (w *queryWorld) dir() string { return filepath.Join(w.root, "testdata", "fixtures", "query") }

func (w *queryWorld) reviewedFixtures() error {
	b, err := os.ReadFile(filepath.Join(w.dir(), "expected.json"))
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&w.expected); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("query fixture trailing input: %v", err)
	}
	if w.expected.Schema != "tsuri-query-expectations-v1" || w.expected.Ranking != "tsuri-ranking-v1" || len(w.expected.Queries) != 27 {
		return fmt.Errorf("unexpected reviewed query contract")
	}
	seen := map[string]bool{}
	for i, q := range w.expected.Queries {
		if q.ID != fmt.Sprintf("Q%02d", i+1) || seen[q.ID] || (q.Profile != "en" && q.Profile != "pt") {
			return fmt.Errorf("invalid reviewed query %s", q.ID)
		}
		seen[q.ID] = true
	}
	names, err := filepath.Glob(filepath.Join(w.dir(), "*.html"))
	if err != nil {
		return err
	}
	if len(names) != 8 {
		return fmt.Errorf("query fixture has %d pages, want eight", len(names))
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
	keys := make([]string, 0, len(w.pages))
	for k := range w.pages {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	docs := make([]index.Document, 0, len(keys))
	for i, k := range keys {
		docs = append(docs, index.Document{ID: uint32(i), URL: "/" + k + ".html", Title: k, Extraction: w.pages[k]})
	}
	generation, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "query-fixture", Revision: 1}, docs)
	if err != nil {
		return err
	}
	if generation.Manifest.Ranking != w.expected.Ranking {
		return fmt.Errorf("manifest ranking %s, expectations for %s", generation.Manifest.Ranking, w.expected.Ranking)
	}
	files, err := filterGenerationFiles(generation)
	if err != nil {
		return err
	}
	w.engine, err = search.Open(context.Background(), &fixtureFetcher{files: files})
	if err != nil {
		return err
	}
	w.got = map[string][]search.Result{}
	w.totals = map[string]int{}
	for _, q := range w.expected.Queries {
		response, err := w.engine.Query(context.Background(), search.Request{Text: q.Query, Profile: q.Profile})
		if err != nil {
			return fmt.Errorf("%s %q: %w", q.ID, q.Query, err)
		}
		rs := response.Results
		w.totals[q.ID] = response.Total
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
		total, present := w.totals[q.ID]
		if !present || total != len(q.Results) {
			bad = append(bad, fmt.Sprintf("%s total %d (present=%t), want %d", q.ID, total, present, len(q.Results)))
		}
		results, observed := w.got[q.ID]
		if !observed {
			bad = append(bad, q.ID+" has no observed response")
		}
		got := urls(results)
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
		rs, present := w.got[q.ID]
		if !present {
			bad = append(bad, q.ID+" has no observed response")
			continue
		}
		presentURLs := map[string]bool{}
		for _, r := range rs {
			presentURLs[r.URL] = true
		}
		for url := range q.Highlights {
			if !presentURLs[url] {
				bad = append(bad, fmt.Sprintf("%s missing highlighted result %s", q.ID, url))
			}
		}
		if q.Ordered && !slices.Equal(urls(rs), q.Results) {
			bad = append(bad, fmt.Sprintf("%s %q order %v, want %v", q.ID, q.Query, urls(rs), q.Results))
		}
		for _, r := range rs {
			want, ok := q.Highlights[r.URL]
			if !ok {
				continue
			}
			_, f, err := w.engine.Data(context.Background(), r.Reference())
			if err != nil {
				return err
			}
			if f == nil {
				return fmt.Errorf("A-SC021-002 %s has no body fragment", q.ID)
			}
			x := search.MakeExcerpt(f, r.Positions, search.DefaultWindow)
			got := x.Highlights()
			units := utf16.Encode([]rune(x.Text))
			var viaUTF16 []string
			for _, u := range x.UTF16 {
				if u.Start < 0 || u.End < u.Start || u.End > len(units) {
					return fmt.Errorf("A-SC021-002 invalid UTF-16 highlight range %+v", u)
				}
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

// InitialiseSurface registers the root SC-021 callbacks.
func InitialiseSurface(ctx *godog.ScenarioContext, root string) {
	w := &queryWorld{root: root}
	ctx.Step(`^reviewed fixtures where distinct surface tokens share a stemmed retrieval key$`, w.reviewedFixtures)
	ctx.Step(`^the fixtures include diacritic variants and compound parts at shared positions$`, w.variantsAndCompounds)
	ctx.Step(`^I run exact, prefix and quoted queries under the pinned profile$`, w.runQueries)
	ctx.Step(`^matched documents and phrase eligibility equal the reviewed expectations$`, w.documentsMatch)
	ctx.Step(`^variant ranking and highlight spans retain the correct surface occurrences$`, w.rankingAndHighlights)
}
