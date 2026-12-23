//go:build bdd

package bdd

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/cucumber/godog"
	"github.com/rcarmo/tsuri/analysis"
	"github.com/rcarmo/tsuri/format"
	"github.com/rcarmo/tsuri/index"
	"github.com/rcarmo/tsuri/search"
)

const hotDocuments = 5000

func hotURL(id uint32) string { return fmt.Sprintf("/doc-%04d.html", id) }

var hotBrowserQueries = func() []struct {
	text string
	urls []string
} {
	urls := make([]string, hotDocuments)
	for i := range urls {
		urls[i] = hotURL(uint32(i))
	}
	return []struct {
		text string
		urls []string
	}{{"heron", urls}, {"hero*", urls}, {`"heron heron"`, []string{hotURL(0)}}}
}()

type hotBrowserResult struct {
	Total int      `json:"total"`
	URLs  []string `json:"urls"`
	Rows  []struct {
		DocID uint32  `json:"id"`
		Score float64 `json:"score"`
	} `json:"rows"`
}

type hotBrowserWorld struct {
	stepState
	tmp        string
	site       *clientSite
	page       *page
	blocks     []string
	unrelated  []string
	native     [][]search.Result
	required   [][]string
	got        []hotBrowserResult
	requests   [][]string
	mu         sync.Mutex
	fault      string
	last       string
	generation browserGeneration
}

func (w *hotBrowserWorld) fixture() error {
	var documents []index.Document
	for i := 0; i <= hotDocuments; i++ {
		body := "heron zebra"
		if i == 0 {
			body = "heron heron zebra"
		}
		if i == hotDocuments {
			body = "zebra"
		}
		ext, err := analysis.ExtractHTML(fmt.Sprint(i), []byte(`<html lang="en"><body>`+body+`</body></html>`))
		if err != nil {
			return err
		}
		documents = append(documents, index.Document{ID: uint32(i), URL: hotURL(uint32(i)), Extraction: ext})
	}
	var err error
	w.generation, err = buildBrowserGeneration(context.Background(), "hot-browser", nil, documents)
	if err != nil {
		return err
	}
	w.site = serveBrowserGeneration(w.generation, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			w.mu.Lock()
			fault, last := w.fault, w.last
			w.mu.Unlock()
			if strings.TrimPrefix(r.URL.Path, "/") == last && fault != "" {
				rw.Header().Set("Cache-Control", "no-store")
				if fault == "missing" {
					http.NotFound(rw, r)
					return
				}
				b := append([]byte(nil), w.generation.Files[last]...)
				b[len(b)-1] ^= 1
				_, _ = rw.Write(b)
				return
			}
			next.ServeHTTP(rw, r)
		})
	})
	pi := w.generation.Generation.ProfileIndexes["en"]
	for fi, field := range pi.Fields {
		if field.Name != "body" {
			continue
		}
		err = generationLeaves(w.generation, pi.Terms, func(_ format.Descriptor, record any) error {
			leaf, ok := record.(*format.TermLeaf)
			if !ok {
				return fmt.Errorf("term leaf decoded as %T", record)
			}
			for _, term := range leaf.Terms {
				if term.Field != uint8(fi) || !term.Body.Chunked {
					continue
				}
				if term.Key == "heron" && term.DF != hotDocuments {
					return fmt.Errorf("hot DF %d", term.DF)
				}
				err := generationLeaves(w.generation, term.Body.Root, func(d format.Descriptor, record any) error {
					chunk, ok := record.(*format.PostingChunk)
					if !ok || chunk.Key != term.Key {
						return fmt.Errorf("posting chunk %T differs from %s", record, term.Key)
					}
					if term.Key == "heron" {
						w.blocks = append(w.blocks, d.Path())
					} else {
						w.unrelated = append(w.unrelated, d.Path())
					}
					return nil
				})
				if err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if len(w.blocks) < 3 || len(w.unrelated) == 0 {
		return fmt.Errorf("hot fixture has %d matching chunks, %d unrelated chunks", len(w.blocks), len(w.unrelated))
	}
	w.last = w.blocks[len(w.blocks)-1]
	for _, q := range hotBrowserQueries {
		rec := &recordingFetcher{inner: multiEngineFiles(w.generation.Files)}
		e, err := search.Open(context.Background(), rec)
		if err != nil {
			return err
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
	err := p.eval(fmt.Sprintf(`tsuri.search(%s, {profile:'en', prefix:'explicit', page:null}).then(r => { window.hotFound = r; return {total:r.total, rows:r.results.map(x => ({id:x.id,score:x.score}))}; })`, jsLiteral(query)), &r)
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
		if err == nil {
			// Keep detail requests outside the compact-query request oracle.
			err = p.eval(`Promise.all(hotFound.results.map(r => r.data().then(d => d.url)))`, &r.URLs)
		}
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
		got = append(got, hotURL(row.DocID))
	}
	sort.Strings(got)
	if r.Total != len(want) || !reflect.DeepEqual(got, want) {
		return fmt.Errorf("A-SC028-001 %q total=%d URLs=%v want%v", hotBrowserQueries[i].text, r.Total, got, want)
	}
	if r.URLs != nil {
		urls := append([]string(nil), r.URLs...)
		sort.Strings(urls)
		if !reflect.DeepEqual(urls, want) {
			return mismatch("A-SC028-001 lazy URLs", want, urls)
		}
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
			for _, o := range w.generation.Generation.Objects {
				if o.Descriptor.Kind == format.KindFragment && r == "GET /"+o.Descriptor.Path() {
					return fmt.Errorf("A-SC028-002 eager fragment %s", r)
				}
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
				err := p.eval(fmt.Sprintf(`tsuriTry(() => tsuri.search(%s, {profile:'en', prefix:'explicit', page:null}))`, jsLiteral(q.text)), &got)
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
