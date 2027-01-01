package main

import (
	"context"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/rcarmo/tsuri/format"
	"github.com/rcarmo/tsuri/search"
	"github.com/rcarmo/tsuri/state"
)

func runCheck(ctx context.Context, args []string, stdout io.Writer) error {
	f := newFlags("check")
	indexDir, private := f.str("index-dir", "", true), f.str("state", "", false)
	site, records := f.str("site", "", false), f.str("records", "", false)
	deep := f.boolean("deep")
	if _, err := f.parse(args, 0, 0); err != nil {
		return err
	}
	if *deep {
		if private.v == "" || (site.v != "" && records.v != "") {
			return fail(codeUsage, "check --deep requires --state and at most one of --site or --records")
		}
	} else if private.set || site.set || records.set {
		return fail(codeUsage, "check source flags require --deep")
	}
	dirs, err := resolveCLIDirs(map[string]string{"index-dir": indexDir.v, "state": private.v, "site": site.v})
	if err != nil {
		return err
	}
	paths, err := search.Verify(ctx, fileFetcher(dirs["index-dir"]))
	if err != nil {
		return err
	}
	if *deep {
		store, err := state.Open(dirs["state"], dirs["index-dir"])
		if err != nil {
			return err
		}
		if err := deepAudit(ctx, store, dirs["site"], records.v); err != nil {
			return err
		}
	}
	return emit(stdout, map[string]any{"paths": paths, "deep": *deep})
}

type searchSubResult struct {
	ID         string         `json:"id"`
	Title      string         `json:"title"`
	URL        string         `json:"url"`
	Excerpt    string         `json:"excerpt"`
	Highlights []search.Range `json:"highlights"`
}

type fetchedPath struct {
	Path        string `json:"path"`
	StoredBytes int    `json:"stored_bytes"`
}
type tracingFetcher struct {
	source  search.Fetcher
	mu      sync.Mutex
	fetched []fetchedPath
}

func (f *tracingFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	data, err := f.source.Fetch(ctx, path, limit)
	if err == nil {
		f.mu.Lock()
		f.fetched = append(f.fetched, fetchedPath{path, len(data)})
		f.mu.Unlock()
	}
	return data, err
}

func runSearch(ctx context.Context, args []string, stdout io.Writer) error {
	var profile, profilesFlag, prefixMode, limit, order *once
	var filters, excludes *many
	var facets, trace *bool
	out, queries, err := outFlag("search", args, 1, 1, func(f *flags) {
		profile = f.str("profile", "en", false)
		profilesFlag = f.str("profiles", "", false)
		prefixMode = f.str("prefix", "", false)
		limit = f.str("limit", "10", false)
		order = f.str("sort", "", false)
		filters = f.list("filter")
		excludes = f.list("exclude")
		facets = f.boolean("facets")
		trace = f.boolean("trace")
	})
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(limit.v)
	if err != nil || n < 1 || n > 1000 {
		return fail(codeUsage, "search: --limit must be between 1 and 1000")
	}
	request := search.Request{Text: queries[0], Profile: profile.v, Prefix: search.PrefixMode(prefixMode.v), Facets: *facets, Page: &search.Page{Limit: n}}
	if profilesFlag.set {
		if profile.set {
			return fail(codeUsage, "search: specify --profile or --profiles, not both")
		}
		request.Profile = ""
		for _, p := range strings.Split(profilesFlag.v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				request.Profiles = append(request.Profiles, p)
			}
		}
		if len(request.Profiles) == 0 {
			return fail(codeUsage, "search: --profiles requires at least one profile")
		}
	}
	fields := map[string]*search.Filter{}
	for _, group := range []struct {
		values  []string
		exclude bool
	}{{*filters, false}, {*excludes, true}} {
		for _, value := range group.values {
			field, term, ok := strings.Cut(value, ":")
			if !ok || field == "" || term == "" {
				return fail(codeUsage, "search: filters require FIELD:VALUE")
			}
			if fields[field] == nil {
				fields[field] = &search.Filter{Field: field}
			}
			if group.exclude {
				fields[field].None = append(fields[field].None, term)
			} else {
				fields[field].Any = append(fields[field].Any, term)
			}
		}
	}
	var names []string
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		request.Filters = append(request.Filters, *fields[name])
	}
	if order.set {
		field, direction, hasDirection := strings.Cut(order.v, ":")
		if field == "" || hasDirection && direction != "asc" && direction != "desc" {
			return fail(codeUsage, "search: sort requires FIELD[:asc|:desc]")
		}
		request.Sort = &search.Sort{Field: field, Descending: direction == "desc"}
	}
	fetcher := &tracingFetcher{source: fileFetcher(out)}
	engine, err := search.Open(ctx, fetcher)
	if err != nil {
		return err
	}
	openEnd := len(fetcher.fetched)
	var response search.Response
	if *trace {
		response, err = engine.Query(ctx, request)
	} else {
		response, err = engine.Run(ctx, request)
	}
	if err != nil {
		return err
	}
	queryEnd := len(fetcher.fetched)
	dataPhases := make([][]fetchedPath, 0, len(response.Results))
	var batchFragments []*format.Fragment
	if !*trace && len(response.Results) > 0 {
		refs := make([]search.ResultReference, len(response.Results))
		for i, hit := range response.Results {
			refs[i] = hit.BorrowedReference()
		}
		items, bErr := engine.RunData(ctx, refs)
		if bErr != nil {
			return bErr
		}
		batchFragments = make([]*format.Fragment, len(items))
		for i, it := range items {
			batchFragments[i] = it.Fragment
		}
	}
	hits := make([]map[string]any, 0, len(response.Results))
	for hitIdx, hit := range response.Results {
		var fragment *format.Fragment
		if *trace {
			dataStart := len(fetcher.fetched)
			_, fragment, err = engine.Data(ctx, hit.BorrowedReference())
			if err != nil {
				return err
			}
			dataPhases = append(dataPhases, append([]fetchedPath{}, fetcher.fetched[dataStart:]...))
		} else {
			fragment = batchFragments[hitIdx]
		}
		hitProfile := hit.BorrowedReference().Profile
		excerpt := hit.Excerpt(fragment, search.DefaultWindow)
		displayed := make([]map[string]any, 0, len(hit.Locations))
		displays, err := search.FieldDisplays(fragment, hit.Locations, hitProfile)
		if err != nil {
			return err
		}
		for i, location := range hit.Locations {
			display := displays[i]
			text := search.MakeWeightedExcerpt(&format.Fragment{DocID: fragment.DocID, URL: fragment.URL, Title: fragment.Title, Text: display.Text, Spans: display.Spans}, location.Positions, location.Weights, search.DefaultWindow)
			displayed = append(displayed, map[string]any{"field": location.Field, "positions": location.Positions, "excerpt": text.Text, "highlights": nonNilRanges(text.UTF16)})
		}
		subs := search.WeightedSubResults(fragment, hit.Positions, hit.Weights, search.DefaultWindow)
		sections := make([]searchSubResult, 0, len(subs))
		for _, sub := range subs {
			sections = append(sections, searchSubResult{
				ID: sub.ID, Title: sub.Title, URL: sub.URL,
				Excerpt: sub.Excerpt.Text, Highlights: nonNilRanges(sub.Excerpt.UTF16),
			})
		}
		positions := hit.Positions
		if positions == nil {
			positions = []uint32{}
		}
		hits = append(hits, map[string]any{"id": hit.DocID, "url": fragment.URL, "title": fragment.Title, "score": hit.Score, "positions": positions, "excerpt": excerpt.Text, "highlights": nonNilRanges(excerpt.UTF16), "fields": displayed, "sub_results": sections})
	}
	result := map[string]any{"total": response.Total, "results": hits}
	if *facets {
		result["facets"] = response.Facets
	}
	if *trace {
		result["fetched"] = fetcher.fetched
		result["fetch_phases"] = map[string]any{
			"open":  append([]fetchedPath{}, fetcher.fetched[:openEnd]...),
			"query": append([]fetchedPath{}, fetcher.fetched[openEnd:queryEnd]...),
			"data":  dataPhases,
		}
	}
	return emit(stdout, result)
}
func nonNilRanges(ranges []search.Range) []search.Range {
	if ranges == nil {
		return []search.Range{}
	}
	return ranges
}
