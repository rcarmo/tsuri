//go:build bdd

package bdd

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"github.com/cucumber/godog"
)

var hotBrowserQueries = []struct {
	text string
	urls []string
}{
	{"heron", []string{"/a.html", "/b.html", "/c.html", "/d.html", "/e.html"}},
	{"hero*", []string{"/a.html", "/b.html", "/c.html", "/d.html", "/e.html"}},
	{`"heron heron"`, []string{"/a.html"}},
}

type hotBrowserResult struct {
	Total int `json:"total"`
	Rows  []struct {
		DocID uint32  `json:"id"`
		Score float64 `json:"score"`
	} `json:"rows"`
}

type hotBrowserWorld struct {
	stepState
	tmp       string
	site      *clientSite
	page      *page
	blocks    []string
	unrelated []string
	native    [][]search.Result
	required  [][]string
	got       []hotBrowserResult
	requests  [][]string
	mu        sync.Mutex
	fault     string
	last      string
}

func (w *hotBrowserWorld) fixture() error {
	var changes []build.Change
	for _, item := range []struct{ key, text string }{
		{"a", "heron heron"}, {"b", "heron"}, {"c", "heron"},
		{"d", "heron"}, {"e", "heron"}, {"z", "zebra"},
	} {
		c, _, err := htmlChange(item.key, "/"+item.key+".html", []byte(`<html lang="en"><body><p>`+item.text+`</p></body></html>`))
		if err != nil {
			return err
		}
		changes = append(changes, c)
	}
	var err error
	w.site, err = publishClientSiteWith(w.tmp, "hot-browser", smallLeaves, changes, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			rw.Header().Set("Cache-Control", "no-store")
			w.mu.Lock()
			fault, last := w.fault, w.last
			w.mu.Unlock()
			if strings.TrimPrefix(r.URL.Path, "/") == last && fault != "" {
				if fault == "missing" {
					http.NotFound(rw, r)
					return
				}
				b, err := os.ReadFile(filepath.Join(w.site.out, last))
				if err != nil {
					http.Error(rw, err.Error(), 500)
					return
				}
				b[len(b)-1] ^= 1
				rw.Write(b)
				return
			}
			next.ServeHTTP(hotNoStoreWriter{rw}, r)
		})
	})
	if err != nil {
		return err
	}
	pub, ok, err := w.site.store.Published()
	if err != nil || !ok {
		return fmt.Errorf("published fixture: %v", err)
	}
	var root format.Descriptor
	for _, entry := range pub.Postings["en"] {
		if entry.Kind != format.KindPostingsRoot {
			return fmt.Errorf("fixture has no hot wrapper: %+v", entry)
		}
		if entry.Low == "heron" {
			root = entry.Descriptor()
		} else {
			w.unrelated = append(w.unrelated, entry.Descriptor().Path())
		}
	}
	var walk func(format.Descriptor) error
	walk = func(d format.Descriptor) error {
		b, err := os.ReadFile(filepath.Join(w.site.out, d.Path()))
		if err != nil {
			return err
		}
		r, err := format.DecodeRecord(d, b)
		if err != nil {
			return err
		}
		switch v := r.(type) {
		case *format.PostingsRoot:
			if v.Key != "heron" || v.DF != 5 {
				return fmt.Errorf("unexpected wrapper %+v", v)
			}
			return walk(v.Blocks.Descriptor())
		case *format.Directory:
			for _, entry := range v.Entries {
				if err := walk(entry.Descriptor()); err != nil {
					return err
				}
			}
		case *format.PostingsLeaf:
			w.blocks = append(w.blocks, d.Path())
		default:
			return fmt.Errorf("unexpected hot dependency %T", r)
		}
		return nil
	}
	if err := walk(root); err != nil {
		return err
	}
	if len(w.blocks) < 3 || len(w.unrelated) == 0 {
		return fmt.Errorf("hot fixture has %d blocks, %d unrelated wrappers", len(w.blocks), len(w.unrelated))
	}
	w.mu.Lock()
	w.last = w.blocks[len(w.blocks)-1]
	w.mu.Unlock()
	for _, q := range hotBrowserQueries {
		rec := &recordingFetcher{inner: search.DirFetcher(w.site.out)}
		e, err := search.Open(context.Background(), rec)
		if err != nil {
			return err
		}
		if e.Manifest().Schema != format.QueryManifestSchema {
			return fmt.Errorf("fixture schema %s", e.Manifest().Schema)
		}
		rec.take()
		results, err := e.Search(context.Background(), q.text, "en")
		if err != nil {
			return err
		}
		searchRequests := rec.take()
		got := make([]string, 0, len(results))
		for _, hit := range results {
			resolved, err := e.ResolveReference(context.Background(), hit.Reference())
			if err != nil {
				return err
			}
			got = append(got, resolved.URL)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, q.urls) {
			return mismatch("handwritten hot membership", q.urls, got)
		}
		w.native = append(w.native, results)
		var paths []string
		for _, p := range searchRequests {
			paths = append(paths, "GET /"+p)
		}
		w.required = append(w.required, objectRequests(paths))
	}
	return nil
}

func hotBrowserSearch(p *page, query string) (hotBrowserResult, error) {
	var r hotBrowserResult
	err := p.eval(fmt.Sprintf(`tsuri.search(%s, {profile:'en'}).then(r => { window.hotFound = r; return {total:r.total, rows:r.results.map(x => ({id:x.id,score:x.score}))}; })`, jsLiteral(query)), &r)
	return r, err
}

func (w *hotBrowserWorld) searches() error {
	for _, q := range hotBrowserQueries {
		p, err := w.site.open()
		if err != nil {
			return err
		}
		w.site.log.take()
		r, err := hotBrowserSearch(p, q.text)
		w.requests = append(w.requests, w.site.log.take())
		p.close()
		if err != nil {
			return err
		}
		w.got = append(w.got, r)
	}
	return nil
}

func (w *hotBrowserWorld) checkResult(i int, r hotBrowserResult) error {
	want := hotBrowserQueries[i].urls
	var got []string
	for _, row := range r.Rows {
		got = append(got, fmt.Sprintf("/%c.html", 'a'+row.DocID))
	}
	sort.Strings(got)
	if r.Total != len(want) || !reflect.DeepEqual(got, want) {
		return fmt.Errorf("A-SC028-001 %q total=%d URLs=%v want%v", hotBrowserQueries[i].text, r.Total, got, want)
	}
	for j, native := range w.native[i] {
		if r.Rows[j].DocID != native.DocID || math.IsNaN(r.Rows[j].Score) || math.IsInf(r.Rows[j].Score, 0) || math.Abs(r.Rows[j].Score-native.Score) > 1e-10 {
			return fmt.Errorf("A-SC028-001 row%d browser%+v native%+v", j, r.Rows[j], native)
		}
	}
	return nil
}

func (w *hotBrowserWorld) results() error {
	if err := w.ready("A-SC028-001"); err != nil {
		return err
	}
	for i, r := range w.got {
		if err := w.checkResult(i, r); err != nil {
			return err
		}
	}
	return nil
}

func hasRequest(reqs []string, path string) bool {
	for _, r := range reqs {
		if r == "GET /"+path {
			return true
		}
	}
	return false
}

func (w *hotBrowserWorld) loading() error {
	if err := w.ready("A-SC028-002"); err != nil {
		return err
	}
	for i, reqs := range w.requests {
		if !reflect.DeepEqual(objectRequests(reqs), w.required[i]) {
			return mismatch("A-SC028-002 browser routed requests", w.required[i], objectRequests(reqs))
		}
		for _, block := range w.blocks {
			if !hasRequest(reqs, block) {
				return fmt.Errorf("A-SC028-002 missing block %s", block)
			}
		}
		for _, u := range w.unrelated {
			if hasRequest(reqs, u) {
				return fmt.Errorf("A-SC028-002 unrelated wrapper %s", u)
			}
		}
		for _, r := range reqs {
			if strings.HasPrefix(r, "GET /fragments/") {
				return fmt.Errorf("A-SC028-002 eager fragment %s", r)
			}
		}
	}
	return nil
}

func (w *hotBrowserWorld) reuse() error {
	if err := w.ready("A-SC028-003"); err != nil {
		return err
	}
	p, err := w.site.open()
	if err != nil {
		return err
	}
	defer p.close()
	for i, q := range hotBrowserQueries {
		if _, err := hotBrowserSearch(p, q.text); err != nil {
			return err
		}
		var before, after struct {
			Requests int `json:"requests"`
		}
		if err := p.eval(`tsuri.stats()`, &before); err != nil {
			return err
		}
		w.site.log.take()
		r, err := hotBrowserSearch(p, q.text)
		if err != nil {
			return err
		}
		if err := w.checkResult(i, r); err != nil {
			return err
		}
		if err := p.eval(`tsuri.stats()`, &after); err != nil {
			return err
		}
		if reqs := w.site.log.take(); len(reqs) != 0 || before.Requests != after.Requests {
			return fmt.Errorf("A-SC028-003 repeat requests %v, stats%+v/%+v", reqs, before, after)
		}
	}
	return nil
}

func (w *hotBrowserWorld) faults() error {
	for _, fault := range []string{"missing", "corrupt"} {
		for i, q := range hotBrowserQueries {
			w.mu.Lock()
			w.fault = fault
			w.mu.Unlock()
			p, err := w.site.open()
			if err != nil {
				return err
			}
			w.page = p
			for attempt := 0; attempt < 2; attempt++ {
				w.site.log.take()
				var got struct {
					OK    bool `json:"ok"`
					Value any  `json:"value"`
					Error struct {
						Code    string `json:"code"`
						Message string `json:"message"`
					} `json:"error"`
				}
				err := p.eval(fmt.Sprintf(`tsuriTry(() => tsuri.search(%s, {profile:'en'}))`, jsLiteral(q.text)), &got)
				if err != nil {
					return err
				}
				code := string(search.CodeFetch)
				if fault == "corrupt" {
					code = string(format.CodeDigest)
				}
				if got.OK || got.Value != nil || got.Error.Code != code || !strings.Contains(got.Error.Message, w.last) {
					return fmt.Errorf("A-SC028-004 %s %q attempt%d: %+v", fault, q.text, attempt, got)
				}
				reqs := w.site.log.take()
				for _, block := range w.blocks {
					if !hasRequest(reqs, block) {
						return fmt.Errorf("A-SC028-004 attempt%d promoted pending block %s; requests%v", attempt, block, reqs)
					}
				}
			}
			w.mu.Lock()
			w.fault = ""
			w.mu.Unlock()
			w.site.log.take()
			r, err := hotBrowserSearch(p, q.text)
			if err != nil {
				return err
			}
			if err := w.checkResult(i, r); err != nil {
				return err
			}
			reqs := w.site.log.take()
			for _, block := range w.blocks {
				if !hasRequest(reqs, block) {
					return fmt.Errorf("A-SC028-005 restored query omitted %s", block)
				}
			}
			p.close()
			w.page = nil
		}
	}
	return nil
}

// Override the public handler's immutable cache header at the write boundary.
type hotNoStoreWriter struct{ http.ResponseWriter }

func (w hotNoStoreWriter) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(status)
}

func (w hotNoStoreWriter) Write(b []byte) (int, error) {
	w.Header().Set("Cache-Control", "no-store")
	return w.ResponseWriter.Write(b)
}

func initializeHotBrowserSteps(ctx *godog.ScenarioContext) {
	w := &hotBrowserWorld{}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		var err error
		w.tmp, err = os.MkdirTemp("", "tsuri-hot-browser-")
		return c, err
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.page != nil {
			w.page.close()
		}
		w.site.close()
		os.RemoveAll(w.tmp)
		return c, nil
	})
	ctx.Step(`^a public v3 fixture with a hot key spanning at least three document blocks$`, w.prep(w.fixture))
	ctx.Step(`^the ordinary browser client searches its exact key, prefix and phrase$`, w.prep(w.searches))
	ctx.Step(`^the complete hot results match handwritten URL sets and native scores$`, w.results)
	ctx.Step(`^hot searches fetch all matching blocks but no unrelated postings or fragments$`, w.loading)
	ctx.Step(`^successful hot searches reuse verified blocks without worker fetches$`, w.reuse)
	ctx.Step(`^the final hot block is missing or corrupt during fresh browser searches$`, w.prep(w.faults))
	ctx.Step(`^every failed hot search rejects without partial results or pending-cache promotion$`, func() error { return w.ready("A-SC028-004") })
	ctx.Step(`^restoring the final block lets the same worker return complete results$`, func() error { return w.ready("A-SC028-005") })
}
