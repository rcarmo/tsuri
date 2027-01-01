//go:build bdd

package bdd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cucumber/godog"
	"github.com/rcarmo/tsuri/analysis"
	"github.com/rcarmo/tsuri/build"
	"github.com/rcarmo/tsuri/client"
	"github.com/rcarmo/tsuri/format"
	layoutformat "github.com/rcarmo/tsuri/format"
	"github.com/rcarmo/tsuri/index"
	"github.com/rcarmo/tsuri/publish"
	"github.com/rcarmo/tsuri/search"
	"github.com/rcarmo/tsuri/state"
	"github.com/rcarmo/tsuri/web"
)

// stepState records the first failure of a Given or When step; Then
// steps report it under their assertion ID.
type stepState struct{ setup error }

func (s *stepState) prep(fn func() error) func() error {
	return func() error {
		if s.setup == nil {
			s.setup = fn()
		}
		return nil
	}
}

func (s *stepState) ready(id string) error {
	if s.setup != nil {
		return fmt.Errorf("%s cannot hold: %v", id, s.setup)
	}
	return nil
}

const harnessPath = "/__tsuri_harness.html"

// harness is a test page with the inline bootstrap. tsuriLoad starts a
// client from a head URL and trusted prefix and keeps it as window.tsuri;
// failures reject with the bootstrap's {code, message}.
func harness() []byte {
	return []byte(`<!doctype html><meta charset="utf-8"><title>Tsuri harness</title><link rel="icon" href="data:,">
<script>` + string(client.Bootstrap()) + `</script>
<script>
window.tsuriLoad = (head, prefix, origin) => TsuriBootstrap.load({
  head: new URL(head, location.href).href, trustedOrigin: origin || location.origin, trustedPrefix: prefix,
}).then(t => { window.tsuri = t; return true; });
window.tsuriTry = p => Promise.resolve().then(() => p()).then(
  value => ({ ok: true, value }),
  e => ({ ok: false, error: { code: e && e.code, message: String(e && e.message) } }));
</script>`)
}

// clientSite is a published generation with the client, served by
// web.Handler behind a request log, with the harness page.
type clientSite struct {
	dir   string
	store *state.Store
	out   string
	srv   *httptest.Server
	log   requestLog
}

func publishClientSite(tmp, lineage string, opt build.Options, changes []build.Change) (*clientSite, error) {
	return publishClientSiteWith(tmp, lineage, opt, changes, nil)
}

// publishClientSiteWith is publishClientSite with wrap around the server's
// handler, inside the request log.
func publishClientSiteWith(tmp, lineage string, opt build.Options, changes []build.Change, wrap func(http.Handler) http.Handler) (*clientSite, error) {
	files, err := scenarioClientFiles()
	if err != nil {
		return nil, err
	}
	return publishClientSiteFiles(tmp, lineage, opt, changes, files, wrap)
}

func publishClientSiteFiles(tmp, lineage string, opt build.Options, changes []build.Change, files []client.File, wrap func(http.Handler) http.Handler) (*clientSite, error) {
	dir, err := os.MkdirTemp(tmp, lineage+"-")
	if err != nil {
		return nil, err
	}
	s := &clientSite{dir: dir, out: filepath.Join(dir, "public")}
	s.store, err = state.Open(filepath.Join(dir, "private"), s.out)
	if err != nil {
		return nil, err
	}
	digests := map[string]string{}
	for _, file := range files {
		digests[file.Name] = client.AssetOf(file.Data).Digest
	}
	id := client.BuildID(digests)
	opt.Lineage = lineage
	opt.Client = &build.ClientBundle{Entry: "client/" + id + "/tsuri.js"}
	for _, file := range files {
		opt.Client.Files = append(opt.Client.Files, index.AssetFile{Path: "client/" + id + "/" + file.Name, Bytes: file.Data})
	}
	ctx := context.Background()
	plan, err := build.Prepare(ctx, s.store, build.ChangeSet{Changes: changes}, opt)
	if err != nil {
		return nil, err
	}
	r, err := publish.Publish(ctx, s.store, plan, publish.Options{})
	if err != nil || r == nil {
		return nil, fmt.Errorf("browser fixture did not publish a generation: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc(harnessPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(harness())
	})
	mux.Handle("/", web.Handler(s.out))
	var h http.Handler = mux
	if wrap != nil {
		h = wrap(h)
	}
	s.srv = httptest.NewServer(s.log.wrap(h))
	return s, nil
}

// open loads the harness in a fresh browser context and starts the client.
func (s *clientSite) open() (*page, error) {
	p, err := openPage(s.srv.URL + harnessPath)
	if err != nil {
		return nil, err
	}
	if err := p.eval(`tsuriLoad('/head.json', '/client/')`, nil); err != nil {
		p.close()
		return nil, fmt.Errorf("client did not start: %w", err)
	}
	return p, nil
}

func (s *clientSite) close() {
	if s != nil && s.srv != nil {
		s.srv.Close()
	}
}

func htmlChange(key, url string, html []byte) (build.Change, analysis.Extraction, error) {
	e, err := analysis.ExtractHTML(key, html)
	if err != nil {
		return build.Change{}, e, err
	}
	return build.Change{Upsert: &build.Document{SourceKey: key, URL: url, Title: key, Extraction: e}}, e, nil
}

// --- SC-003: analysis parity -------------------------------------------

type parityWorld struct {
	stepState
	root, tmp  string
	site       *clientSite
	page       *page
	vector     analysisVector
	extraction analysis.Extraction
	native     analysis.Analysis
	nativeQ    [][]analysis.QueryWord
	browser    analysis.Analysis
	browserQ   [][]analysis.QueryWord
}

func (w *parityWorld) corpus(profile string) error {
	dir := filepath.Join(w.root, "testdata", "fixtures", "analysis")
	b, err := os.ReadFile(filepath.Join(dir, profile+".expected.json"))
	if err != nil {
		return err
	}
	if err := decodeStrict(b, &w.vector); err != nil {
		return err
	}
	html, err := os.ReadFile(filepath.Join(dir, profile+".html"))
	if err != nil {
		return err
	}
	w.extraction, err = analysis.ExtractHTML("fixture", html)
	if err != nil {
		return err
	}
	fixture, err := buildBrowserGeneration(context.Background(), "parity-"+profile, nil, []index.Document{{ID: 0, URL: "/" + profile + ".html", Extraction: w.extraction}})
	if err == nil {
		w.site = serveBrowserGeneration(fixture, nil)
	}
	return err
}

func (w *parityWorld) analyse() error {
	w.native = analysis.AnalyseDocument(w.extraction)
	queries := []string{}
	for _, q := range w.vector.Queries {
		queries = append(queries, q.Query)
		w.nativeQ = append(w.nativeQ, analysis.AnalyseQuery(q.Query, w.vector.Language))
	}
	var err error
	if w.page, err = w.site.open(); err != nil {
		return err
	}
	var got struct {
		Document analysis.Analysis      `json:"document"`
		Queries  [][]analysis.QueryWord `json:"queries"`
	}
	expr := fmt.Sprintf(`(async () => ({
  document: await tsuri.analyseDocument(%s),
  queries: await Promise.all(%s.map(q => tsuri.analyseQuery(q, %s))),
}))()`, jsLiteral(w.extraction), jsLiteral(queries), jsLiteral(w.vector.Language))
	if err := w.page.eval(expr, &got); err != nil {
		return err
	}
	w.browser, w.browserQ = got.Document, got.Queries
	return nil
}

func (w *parityWorld) equalsVectors() error {
	if err := w.ready("A-SC003-001"); err != nil {
		return err
	}
	spans := make([]reviewedSpan, len(w.extraction.Tokens))
	for i, token := range w.extraction.Tokens {
		spans[i] = reviewedSpan{Text: token.Text, Start: token.Start, End: token.End}
	}
	if w.extraction.DisplayText != w.vector.DisplayText || w.extraction.Language != w.vector.Language || !reflect.DeepEqual(spans, w.vector.Tokens) {
		return fmt.Errorf("A-SC003-001 extraction display text/spans differ from reviewed vectors")
	}
	if !reflect.DeepEqual(w.browser, w.vector.Analysis) {
		return mismatch("A-SC003-001 browser analysis record", w.vector.Analysis, w.browser)
	}
	for i, q := range w.vector.Queries {
		if i >= len(w.browserQ) || !reflect.DeepEqual(w.browserQ[i], q.Expected) {
			var got any
			if i < len(w.browserQ) {
				got = w.browserQ[i]
			}
			return mismatch(fmt.Sprintf("A-SC003-001 browser query %q", q.Query), q.Expected, got)
		}
	}
	return nil
}

func (w *parityWorld) runtimesAgree() error {
	if err := w.ready("A-SC003-002"); err != nil {
		return err
	}
	if !reflect.DeepEqual(w.native, w.browser) {
		return mismatch("A-SC003-002 native and browser analysis", w.native, w.browser)
	}
	if !reflect.DeepEqual(w.nativeQ, w.browserQ) {
		return mismatch("A-SC003-002 native and browser queries", w.nativeQ, w.browserQ)
	}
	return nil
}

// --- SC-004: highlights --------------------------------------------------

type uRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type highlightSection struct {
	Text       string   `json:"text"`
	Highlights []uRange `json:"highlights"`
	Marked     []string `json:"marked"`
}

type highlightExpected struct {
	Schema      string            `json:"schema"`
	SourceKey   string            `json:"source_key"`
	URL         string            `json:"url"`
	Profile     string            `json:"profile"`
	DisplayText string            `json:"display_text"`
	Tokens      []reviewedSpanAt  `json:"tokens"`
	Anchors     []analysis.Anchor `json:"anchors"`
	Query       string            `json:"query"`
	Excerpt     highlightSection  `json:"excerpt"`
	SubResults  []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		URL   string `json:"url"`
		highlightSection
	} `json:"sub_results"`
	InjectionProbe string `json:"injection_probe"`
}

type reviewedSpanAt struct {
	Text     string `json:"text"`
	Start    uint32 `json:"start"`
	End      uint32 `json:"end"`
	Position uint32 `json:"position"`
}

// renderedSection is what the page saw for one excerpt.
type renderedSection struct {
	Title      string   `json:"title"`
	URL        string   `json:"url"`
	Text       string   `json:"text"`
	Highlights []uRange `json:"highlights"`
	Sliced     []string `json:"sliced"`
	Tags       []string `json:"tags"`
	Attributes int      `json:"attributes"`
	Rendered   string   `json:"rendered"`
}

type highlightWorld struct {
	stepState
	root, tmp string
	html      []byte
	expected  highlightExpected
	document  index.Document
	site      *clientSite
	page      *page
	got       struct {
		URL        string            `json:"url"`
		Excerpt    renderedSection   `json:"excerpt"`
		SubResults []renderedSection `json:"subResults"`
		Injected   bool              `json:"injected"`
	}
}

func (w *highlightWorld) fixture() error {
	var err error
	w.html, err = os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "highlight", "highlight.html"))
	return err
}

func (w *highlightWorld) reviewed() error {
	b, err := os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "highlight", "highlight.expected.json"))
	if err != nil {
		return err
	}
	if err := decodeStrict(b, &w.expected); err != nil {
		return err
	}
	e, err := analysis.ExtractHTML(w.expected.SourceKey, w.html)
	if err != nil {
		return err
	}
	got := make([]reviewedSpanAt, len(e.Tokens))
	for i, t := range e.Tokens {
		got[i] = reviewedSpanAt{t.Text, t.Start, t.End, t.Position}
	}
	if e.DisplayText != w.expected.DisplayText || !reflect.DeepEqual(got, w.expected.Tokens) || !reflect.DeepEqual(e.Anchors, w.expected.Anchors) {
		return fmt.Errorf("extraction does not match the reviewed display tokens and anchors")
	}
	w.document = index.Document{ID: 0, URL: w.expected.URL, Extraction: e}
	return nil
}

func (w *highlightWorld) query() error {
	var err error
	fixture, err := buildBrowserGeneration(context.Background(), "highlight", nil, []index.Document{w.document})
	if err != nil {
		return err
	}
	w.site = serveBrowserGeneration(fixture, nil)
	if w.page, err = w.site.open(); err != nil {
		return err
	}
	var n int
	expr := fmt.Sprintf(`tsuri.search(%s, {profile: %s, prefix: 'explicit', page: null}).then(r => { window.found = r; return r.results.length; })`,
		jsLiteral(w.expected.Query), jsLiteral(w.expected.Profile))
	if err := w.page.eval(expr, &n); err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("query %q found %d results, want 1", w.expected.Query, n)
	}
	return nil
}

// renderJS renders each excerpt with highlightHTML into a detached
// element, then reports what the DOM holds.
const renderJS = `(async () => {
  const d = await found.results[0].data();
  const host = document.createElement('div');
  document.body.appendChild(host);
  const show = (s, text, highlights) => {
    const el = document.createElement('div');
    el.innerHTML = tsuri.highlightHTML(text, highlights);
    host.appendChild(el);
    const all = Array.from(el.querySelectorAll('*'));
    return { title: s.title || '', url: s.url || '', text, highlights,
      sliced: highlights.map(h => text.slice(h.start, h.end)),
      tags: all.map(e => e.tagName), attributes: all.reduce((n, e) => n + e.attributes.length, 0),
      rendered: el.textContent };
  };
  const out = { url: d.url, excerpt: show({}, d.excerpt, d.highlights),
    subResults: d.subResults.map(s => show(s, s.excerpt, s.highlights)) };
  await new Promise(r => setTimeout(r, 200));
  out.injected = window[PROBE] !== undefined;
  return out;
})()`

func (w *highlightWorld) excerpt() error {
	return w.page.eval(strings.Replace(renderJS, "PROBE", jsLiteral(w.expected.InjectionProbe), 1), &w.got)
}

func (w *highlightWorld) sections() ([]highlightSection, []renderedSection) {
	want := []highlightSection{w.expected.Excerpt}
	got := []renderedSection{w.got.Excerpt}
	for _, s := range w.expected.SubResults {
		want = append(want, s.highlightSection)
	}
	return want, append(got, w.got.SubResults...)
}

func (w *highlightWorld) marksEqual() error {
	if err := w.ready("A-SC004-001"); err != nil {
		return err
	}
	if w.got.URL != w.expected.URL || len(w.got.SubResults) != len(w.expected.SubResults) {
		return fmt.Errorf("A-SC004-001 result %s with %d sub-results, want %s with %d", w.got.URL, len(w.got.SubResults), w.expected.URL, len(w.expected.SubResults))
	}
	for i, s := range w.expected.SubResults {
		g := w.got.SubResults[i]
		if g.Title != s.Title || g.URL != s.URL {
			return fmt.Errorf("A-SC004-001 sub-result %d is %q %s, want %q %s", i, g.Title, g.URL, s.Title, s.URL)
		}
	}
	want, got := w.sections()
	for i := range want {
		if got[i].Text != want[i].Text || !reflect.DeepEqual(got[i].Highlights, want[i].Highlights) {
			return mismatch(fmt.Sprintf("A-SC004-001 excerpt %d", i), want[i], got[i])
		}
	}
	return nil
}

func (w *highlightWorld) utf16Offsets() error {
	if err := w.ready("A-SC004-002"); err != nil {
		return err
	}
	want, got := w.sections()
	for i := range want {
		if !reflect.DeepEqual(got[i].Sliced, want[i].Marked) {
			return mismatch(fmt.Sprintf("A-SC004-002 JavaScript slices of excerpt %d", i), want[i].Marked, got[i].Sliced)
		}
	}
	return nil
}

func (w *highlightWorld) markedOnce() error {
	if err := w.ready("A-SC004-003"); err != nil {
		return err
	}
	want, got := w.sections()
	for i := range want {
		hs := got[i].Highlights
		for j := 1; j < len(hs); j++ {
			if hs[j].Start < hs[j-1].End {
				return fmt.Errorf("A-SC004-003 excerpt %d highlights %v overlap or repeat", i, hs)
			}
		}
		marks := 0
		for _, t := range got[i].Tags {
			if t == "MARK" {
				marks++
			}
		}
		if len(hs) != len(want[i].Highlights) || marks != len(want[i].Highlights) {
			return fmt.Errorf("A-SC004-003 excerpt %d has %d highlights and %d marks, want %d", i, len(hs), marks, len(want[i].Highlights))
		}
	}
	return nil
}

func (w *highlightWorld) renderedAsText() error {
	if err := w.ready("A-SC004-004"); err != nil {
		return err
	}
	if w.got.Injected {
		return fmt.Errorf("A-SC004-004 HTML-like excerpt text ran as markup")
	}
	_, got := w.sections()
	for i, g := range got {
		for _, t := range g.Tags {
			if t != "MARK" {
				return fmt.Errorf("A-SC004-004 excerpt %d rendered a %s element", i, t)
			}
		}
		if g.Attributes != 0 || g.Rendered != g.Text {
			return fmt.Errorf("A-SC004-004 excerpt %d rendered %q with %d attributes, want the text %q", i, g.Rendered, g.Attributes, g.Text)
		}
	}
	return nil
}

// --- SC-006: segmented browser loading --------------------------------

// recordingFetcher records the paths a native engine reads.
type recordingFetcher struct {
	inner search.Fetcher
	mu    sync.Mutex
	paths []string
}

func (r *recordingFetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	r.mu.Lock()
	r.paths = append(r.paths, p)
	r.mu.Unlock()
	return r.inner.Fetch(ctx, p, limit)
}

func (r *recordingFetcher) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.paths
	r.paths = nil
	return out
}

const loadingPrefix = "fish*"

type loadingWorld struct {
	stepState
	tmp        string
	site       *clientSite
	generation browserGeneration
	matching   []string // postings leaves holding prefix terms
	unrelated  []string // postings leaves holding none
	required   []string // native reads of the query, as request paths
	page       *page
	first      uint32
	searched   []string
	dataReqs   []string
	wantData   []string
	repeated   []string
	statsDiff  int
}

func (w *loadingWorld) fixture() error {
	// Distinct alphabetic suffixes avoid numeric token splitting and force
	// ordinary-size term leaves on both sides of the prefix interval.
	words := func(prefix string) string {
		var out strings.Builder
		for i := 0; i < 900; i++ {
			fmt.Fprintf(&out, "%s%c%c%cq ", prefix, 'a'+rune(i/676), 'a'+rune(i/26%26), 'a'+rune(i%26))
		}
		return out.String()
	}
	pages := []string{words("fish"), "A fisher mends nets.", "Fresh fish stories.", words("zebra")}
	var documents []index.Document
	for i, body := range pages {
		e, err := analysis.ExtractHTML(fmt.Sprint(i), []byte(`<html lang="en"><body>`+body+`</body></html>`))
		if err != nil {
			return err
		}
		documents = append(documents, index.Document{ID: uint32(i), URL: fmt.Sprintf("/%d.html", i), Extraction: e})
	}
	var err error
	w.generation, err = buildBrowserGeneration(context.Background(), "loading", nil, documents)
	if err != nil {
		return err
	}
	w.site = serveBrowserGeneration(w.generation, nil)
	pi := w.generation.Generation.ProfileIndexes["en"]
	for fi, field := range pi.Fields {
		if field.Name != "body" {
			continue
		}
		err = generationLeaves(w.generation, pi.Terms, func(d layoutformat.Descriptor, record any) error {
			leaf, ok := record.(*layoutformat.TermLeaf)
			if !ok {
				return fmt.Errorf("term leaf decoded as %T", record)
			}
			matching := false
			for _, term := range leaf.Terms {
				if term.Field == uint8(fi) && strings.HasPrefix(term.Key, "fish") {
					matching = true
				}
			}
			if matching {
				w.matching = append(w.matching, d.Path())
			} else {
				w.unrelated = append(w.unrelated, d.Path())
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if len(w.matching) < 2 || len(w.unrelated) == 0 {
		return fmt.Errorf("fixture has %d prefix leaves and %d unrelated leaves", len(w.matching), len(w.unrelated))
	}
	return nil
}

func (w *loadingWorld) threeResults() error {
	rec := &recordingFetcher{inner: multiEngineFiles(w.generation.Files)}
	e, err := search.Open(context.Background(), rec)
	if err != nil {
		return err
	}
	rec.take()
	results, err := e.Search(context.Background(), loadingPrefix, "en")
	if err != nil {
		return err
	}
	if len(results) != 3 {
		return fmt.Errorf("native prefix found %d results, want 3", len(results))
	}
	for _, p := range rec.take() {
		if strings.HasPrefix(p, "objects/") {
			w.required = append(w.required, "GET /"+p)
		}
	}
	sort.Strings(w.required)
	if _, _, err := e.Data(context.Background(), results[0].Reference()); err != nil {
		return err
	}
	for _, p := range rec.take() {
		w.wantData = append(w.wantData, "GET /"+p)
	}
	sort.Strings(w.wantData)
	return nil
}

func objectRequests(reqs []string) []string {
	out := []string{}
	for _, r := range reqs {
		if strings.HasPrefix(r, "GET /objects/") || strings.HasPrefix(r, "GET /fragments/") {
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

func (w *loadingWorld) stats() (int, error) {
	var s struct {
		Requests int `json:"requests"`
	}
	err := w.page.eval(`tsuri.stats()`, &s)
	return s.Requests, err
}

func (w *loadingWorld) search() error {
	var err error
	if w.page, err = w.site.open(); err != nil {
		return err
	}
	w.site.log.take()
	var r struct {
		IDs    []uint32       `json:"ids"`
		Total  int            `json:"total"`
		Facets map[string]any `json:"facets"`
	}
	if err := w.page.eval(fmt.Sprintf(`tsuri.search(%s, {profile: 'en'}).then(r => { window.found = r; return {ids: r.results.map(x => x.id), total: r.total, facets: r.facets}; })`, jsLiteral(loadingPrefix)), &r); err != nil {
		return err
	}
	if len(r.IDs) != 3 || r.Total != 3 || r.Facets == nil {
		return fmt.Errorf("browser prefix query found %d results, total %d, facets %v; want 3, 3 and {}", len(r.IDs), r.Total, r.Facets)
	}
	ids := r.IDs
	w.first = ids[0]
	w.searched = w.site.log.take()
	return nil
}

func (w *loadingWorld) requiredOnly() error {
	if err := w.ready("A-SC006-001"); err != nil {
		return err
	}
	if got := objectRequests(w.searched); !reflect.DeepEqual(got, w.required) {
		return mismatch("A-SC006-001 object requests of the prefix query", w.required, got)
	}
	return nil
}

func (w *loadingWorld) unrelatedSkipped() error {
	if err := w.ready("A-SC006-002"); err != nil {
		return err
	}
	for _, r := range w.searched {
		for _, u := range w.unrelated {
			if r == "GET /"+u {
				return fmt.Errorf("A-SC006-002 unrelated postings leaf %s was requested", u)
			}
		}
	}
	return nil
}

func (w *loadingWorld) noFragments() error {
	if err := w.ready("A-SC006-003"); err != nil {
		return err
	}
	for _, r := range w.searched {
		for _, o := range w.generation.Generation.Objects {
			if o.Descriptor.Kind == layoutformat.KindFragment && r == "GET /"+o.Descriptor.Path() {
				return fmt.Errorf("A-SC006-003 %s before any data request", r)
			}
		}
	}
	return nil
}

func (w *loadingWorld) data() error {
	if err := w.page.eval(`found.results[0].data().then(d => d.url)`, nil); err != nil {
		return err
	}
	w.dataReqs = w.site.log.take()
	return nil
}

func (w *loadingWorld) oneFragment() error {
	if err := w.ready("A-SC006-004"); err != nil {
		return err
	}
	if w.first > 2 {
		return fmt.Errorf("A-SC006-004 first result %d is not a live document", w.first)
	}
	want := w.wantData
	sort.Strings(w.dataReqs)
	if !reflect.DeepEqual(w.dataReqs, want) {
		return mismatch("A-SC006-004 requests of data()", want, w.dataReqs)
	}
	return nil
}

func (w *loadingWorld) repeat() error {
	before, err := w.stats()
	if err != nil {
		return err
	}
	if err := w.page.eval(fmt.Sprintf(`tsuri.search(%s, {profile: 'en'}).then(r => r.results.length)`, jsLiteral(loadingPrefix)), nil); err != nil {
		return err
	}
	after, err := w.stats()
	if err != nil {
		return err
	}
	w.repeated, w.statsDiff = w.site.log.take(), after-before
	return nil
}

func (w *loadingWorld) reused() error {
	if w.setup == nil {
		w.setup = w.repeat()
	}
	if err := w.ready("A-SC006-005"); err != nil {
		return err
	}
	if len(w.repeated) != 0 || w.statsDiff != 0 {
		return fmt.Errorf("A-SC006-005 repeated query made %d server requests and %d client fetches: %v", len(w.repeated), w.statsDiff, w.repeated)
	}
	return nil
}

// --- SC-022: bootstrap -------------------------------------------------

const testManifest = `{"format":{"major":2},"fixture":"compatible-entry"}`

const testEntry = `export async function start({ headURL, head, assetBase }) {
  globalThis.__tsuriEntry = { headURL, formatMajor: head.format_major, assetBase };
  const response = await fetch(new URL(head.manifest.path, headURL));
  if (!response.ok) throw new Error('manifest fetch failed');
  const bytes = new Uint8Array(await response.arrayBuffer());
  const hash = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
  const digest = Array.from(hash, b => b.toString(16).padStart(2, '0')).join('');
  if (bytes.length !== head.manifest.size || digest !== head.manifest.digest) {
    throw new Error('manifest identity mismatch');
  }
  const manifest = JSON.parse(new TextDecoder().decode(bytes));
  if (manifest.format.major !== head.format_major || manifest.fixture !== 'compatible-entry') {
    throw new Error('incompatible manifest');
  }
  globalThis.__tsuriEntry.manifestMajor = manifest.format.major;
  return { entry: 'test' };
}
`

type bootstrapResult struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Entry *struct {
		FormatMajor   int    `json:"formatMajor"`
		ManifestMajor int    `json:"manifestMajor"`
		AssetBase     string `json:"assetBase"`
	} `json:"entry"`
}

type bootstrapWorld struct {
	stepState
	srv    *httptest.Server
	log    requestLog
	mu     sync.Mutex
	head   []byte
	entry  string // path of the test entry below /h/
	page   *page
	loaded bootstrapResult
	reqs   []string
}

func testManifestRef() format.FileRef {
	sum := sha256.Sum256([]byte(testManifest))
	digest := hex.EncodeToString(sum[:])
	return format.FileRef{Path: "manifests/" + digest + ".cbor.gz", Digest: format.Digest(digest), Size: uint32(len(testManifest))}
}

func headJSON(schema string, major int, client any) []byte {
	m := map[string]any{"schema": schema, "format_major": major,
		"manifest": testManifestRef()}
	if client != nil {
		m["client"] = client
	}
	b, _ := json.Marshal(m)
	return b
}

func (w *bootstrapWorld) entryRef(path string) map[string]any {
	sum := sha256.Sum256([]byte(testEntry))
	return map[string]any{"path": path, "digest": hex.EncodeToString(sum[:]), "size": len(testEntry)}
}

func (w *bootstrapWorld) newer() error {
	w.entry = "client/0123456789abcdef/tsuri.js"
	w.head = headJSON("tsuri-head-v1", 2, w.entryRef(w.entry))
	mux := http.NewServeMux()
	mux.HandleFunc(harnessPath, func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Write(harness())
	})
	mux.HandleFunc("/h/head.json", func(rw http.ResponseWriter, _ *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		rw.Header().Set("Cache-Control", "no-cache, must-revalidate")
		rw.Write(w.head)
	})
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/h/"+testManifestRef().Path {
			rw.Header().Set("Content-Type", "application/json")
			rw.Write([]byte(testManifest))
			return
		}
		if r.URL.Path == "/h/"+w.entry {
			rw.Header().Set("Content-Type", "text/javascript")
			rw.Write([]byte(testEntry))
			return
		}
		http.NotFound(rw, r)
	})
	w.srv = httptest.NewServer(w.log.wrap(mux))
	return nil
}

// load runs the bootstrap against /h/head.json with trusted prefix
// /h/client/ in a fresh page.
func (w *bootstrapWorld) load() (bootstrapResult, []string, error) {
	var res bootstrapResult
	p, err := openPage(w.srv.URL + harnessPath)
	if err != nil {
		return res, nil, err
	}
	defer p.close()
	w.log.take()
	err = p.eval(`tsuriTry(() => tsuriLoad('/h/head.json', '/h/client/')).then(r => ({ ...r, entry: globalThis.__tsuriEntry || null }))`, &res)
	return res, w.log.take(), err
}

func (w *bootstrapWorld) read() error {
	var err error
	w.loaded, w.reqs, err = w.load()
	return err
}

func (w *bootstrapWorld) compatibleFirst() error {
	if err := w.ready("A-SC022-001"); err != nil {
		return err
	}
	if !w.loaded.OK || w.loaded.Entry == nil || w.loaded.Entry.FormatMajor != 2 {
		return fmt.Errorf("A-SC022-001 the entry did not start: %+v", w.loaded)
	}
	if w.loaded.Entry.ManifestMajor != 2 {
		return fmt.Errorf("A-SC022-001 the compatible entry did not decode its manifest: %+v", w.loaded.Entry)
	}
	want := []string{"GET /h/head.json", "GET /h/" + w.entry, "GET /h/" + testManifestRef().Path}
	if !reflect.DeepEqual(w.reqs, want) {
		return mismatch("A-SC022-001 bootstrap requests", want, w.reqs)
	}
	return nil
}

func (w *bootstrapWorld) withHead(head []byte) (bootstrapResult, []string, error) {
	w.mu.Lock()
	w.head = head
	w.mu.Unlock()
	return w.load()
}

func (w *bootstrapWorld) upgradeError() error {
	if err := w.ready("A-SC022-002"); err != nil {
		return err
	}
	cases := map[string][]byte{
		"tsuri-head-v2":    headJSON("tsuri-head-v2", 2, w.entryRef(w.entry)),
		"no client entry":  headJSON("tsuri-head-v1", 1, nil),
		"malformed client": headJSON("tsuri-head-v1", 1, map[string]any{"path": w.entry}),
	}
	for _, name := range sortedKeys(cases) {
		res, reqs, err := w.withHead(cases[name])
		if err != nil {
			return fmt.Errorf("A-SC022-002 %s: %v", name, err)
		}
		if res.OK || res.Error.Code != "upgrade_bootstrap" || !strings.Contains(res.Error.Message, "bootstrap") {
			return fmt.Errorf("A-SC022-002 %s: got %+v, want upgrade_bootstrap naming the bootstrap", name, res)
		}
		if name == "tsuri-head-v2" && !strings.Contains(res.Error.Message, "tsuri-head-v2") {
			return fmt.Errorf("A-SC022-002 message %q does not name the schema", res.Error.Message)
		}
		if !reflect.DeepEqual(reqs, []string{"GET /h/head.json"}) {
			return fmt.Errorf("A-SC022-002 %s: requests %v", name, reqs)
		}
	}
	return nil
}

func (w *bootstrapWorld) untrusted() error {
	if err := w.ready("A-SC022-003"); err != nil {
		return err
	}
	paths := []string{
		"../evil/tsuri.js",
		"client/0123456789abcdef/../../../evil.js",
		"//example.invalid/h/client/0123456789abcdef/tsuri.js",
		"http://example.invalid/h/client/0123456789abcdef/tsuri.js",
		"client/./0123456789abcdef/tsuri.js",
		"client/0123456789abcdef/tsuri.js?x=1",
		"client/0123456789abcdef/tsuri.js#x",
		"cliente/0123456789abcdef/tsuri.js",
	}
	for _, p := range paths {
		res, reqs, err := w.withHead(headJSON("tsuri-head-v1", 1, w.entryRef(p)))
		if err != nil {
			return fmt.Errorf("A-SC022-003 %s: %v", p, err)
		}
		if res.OK || res.Error.Code != "untrusted_client" {
			return fmt.Errorf("A-SC022-003 entry %q: got %+v, want untrusted_client", p, res)
		}
		if !reflect.DeepEqual(reqs, []string{"GET /h/head.json"}) {
			return fmt.Errorf("A-SC022-003 entry %q: requests %v", p, reqs)
		}
	}
	return nil
}

func initializeBrowserSteps(ctx *godog.ScenarioContext, root string) {
	var tmp string
	pw := &parityWorld{root: root}
	hw := &highlightWorld{root: root}
	lw := &loadingWorld{}
	bw := &bootstrapWorld{}
	sw := &syncWorkerWorld{root: root}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		var err error
		tmp, err = os.MkdirTemp("", "tsuri-browser-")
		pw.tmp, hw.tmp, lw.tmp, sw.tmp = tmp, tmp, tmp, tmp
		return c, err
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		for _, p := range []*page{pw.page, hw.page, lw.page, bw.page, sw.page} {
			if p != nil {
				p.close()
			}
		}
		pw.site.close()
		hw.site.close()
		lw.site.close()
		sw.site.close()
		if bw.srv != nil {
			bw.srv.Close()
		}
		os.RemoveAll(tmp)
		return c, nil
	})

	ctx.Step(`^the public "([^"]+)" fixture corpus and reviewed analysis vectors$`, func(p string) error { return pw.prep(func() error { return pw.corpus(p) })() })
	ctx.Step(`^native Go and the selected browser runtime analyse every document and query$`, pw.prep(pw.analyse))
	ctx.Step(`^tokens, stems, variants, positions and spans equal the reviewed vectors$`, pw.equalsVectors)
	ctx.Step(`^the two runtimes produce identical analysis records$`, pw.runtimesAgree)

	ctx.Step(`^a fragment containing decomposed accents, emoji, camelCase and HTML-like text$`, hw.prep(hw.fixture))
	ctx.Step(`^its reviewed display-token and anchor spans$`, hw.prep(hw.reviewed))
	ctx.Step(`^I query terms that share a display-token position$`, hw.prep(hw.query))
	ctx.Step(`^I request a result excerpt and its anchor sub-results$`, hw.prep(hw.excerpt))
	ctx.Step(`^the marked tokens and section boundaries equal the reviewed fixture$`, hw.marksEqual)
	ctx.Step(`^no UTF-8 byte offset is used directly as a JavaScript UTF-16 string offset$`, hw.utf16Offsets)
	ctx.Step(`^repeated matches mark each display token only once$`, hw.markedOnce)
	ctx.Step(`^the HTML-like content is rendered as text rather than executed markup$`, hw.renderedAsText)

	ctx.Step(`^a fixture with multiple postings leaves and a prefix spanning two adjacent ranges$`, lw.prep(lw.fixture))
	ctx.Step(`^an unrelated third range and three matching result fragments$`, lw.prep(lw.threeResults))
	ctx.Step(`^I search for the boundary-spanning prefix in a fresh browser cache$`, lw.prep(lw.search))
	ctx.Step(`^the query fetches all and only its required directory and postings objects$`, lw.requiredOnly)
	ctx.Step(`^the unrelated postings range is not requested$`, lw.unrelatedSkipped)
	ctx.Step(`^no result fragment is requested before its data is requested$`, lw.noFragments)
	ctx.Step(`^I request data for the first result$`, lw.prep(lw.data))
	ctx.Step(`^only that result's fragment is fetched$`, lw.oneFragment)
	ctx.Step(`^a repeated query reuses verified immutable objects$`, lw.reused)
	ctx.Step(`^overlapping worker calls run in order and recover after a failed call$`, lw.serialWorker)

	ctx.Step(`^a supported bootstrap head schema naming a newer format and immutable client entry$`, bw.prep(bw.newer))
	ctx.Step(`^the page's minimal bootstrap reads the head$`, bw.prep(bw.read))
	ctx.Step(`^it loads the trusted compatible entry before that entry decodes the index manifest$`, bw.compatibleFirst)
	ctx.Step(`^incompatible bootstrap versions fail with a clear upgrade error$`, bw.upgradeError)
	ctx.Step(`^an entry outside the configured trusted asset origin and prefix is rejected$`, bw.untrusted)

	ctx.Step(`^the TinyGo WASI core with zero poll_oneoff imports and the standard Web Worker adapter$`, sw.prep(sw.coreAndAdapter))
	ctx.Step(`^cold multi-term queries and ten result snippets run in Chromium, Firefox and WebKit without JSPI$`, sw.prep(sw.runBrowsers))
	ctx.Step(`^ProfileIndex prefetches in parallel with core\.wasm compilation$`, sw.profilePrefetch)
	ctx.Step(`^leaf reads and snippet fragment fetches execute in concurrent batches rather than serial steps$`, sw.concurrentBatches)
	ctx.Step(`^zero-map streaming scoring returns exact reviewed hits and UTF-16 highlights$`, sw.exactHitsAndHighlights)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// --- SC-082: synchronous non-JSPI worker & parallel fetch stages ------

type syncWorkerWorld struct {
	stepState
	root              string
	tmp               string
	site              *clientSite
	page              *page
	profilePath       string
	startPaths        []string
	maxInFlight       int64
	nativeTotal       int
	browserTotal      int
	browserSnippets   int
	highlightsChecked int
}

func (w *syncWorkerWorld) coreAndAdapter() error {
	files, err := client.Files()
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Name == "core.wasm" && bytes.Contains(f.Data, []byte("poll_oneoff")) {
			return fmt.Errorf("A-SC082-001 core.wasm imports poll_oneoff")
		}
		if (f.Name == "wasm_exec.js" || f.Name == "worker.js") &&
			(bytes.Contains(f.Data, []byte("WebAssembly.Suspending")) || bytes.Contains(f.Data, []byte("WebAssembly.promising"))) {
			return fmt.Errorf("A-SC082-001 %s uses JSPI", f.Name)
		}
	}
	return nil
}

func (w *syncWorkerWorld) runBrowsers() error {
	cmd := exec.Command("bun", "tools/browser-runtime-check.ts")
	cmd.Dir = w.root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("A-SC082-002 multi-browser non-JSPI check failed: %v\n%s", err, out)
	}

	var changes []build.Change
	for i := 0; i < 24; i++ {
		body := fmt.Sprintf("<!doctype html><html lang=\"en\"><head><title>Doc %02d</title></head><body><p>gar\u00E7a caf\u00E9 alpha%02d signal beacon</p></body></html>", i, i%3)
		ch, _, err := htmlChange(fmt.Sprintf("doc-%02d", i), fmt.Sprintf("/doc-%02d.html", i), []byte(body))
		if err != nil {
			return err
		}
		changes = append(changes, ch)
	}
	files, err := client.Files()
	if err != nil {
		return err
	}
	var inFlight, maxFlight atomic.Int64
	site, err := publishClientSiteFiles(w.tmp, "sc082", build.Options{}, changes, files, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/objects/") {
				cur := inFlight.Add(1)
				for {
					prev := maxFlight.Load()
					if cur <= prev || maxFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(15 * time.Millisecond)
				defer inFlight.Add(-1)
			}
			next.ServeHTTP(rw, req)
		})
	})
	if err != nil {
		return err
	}
	w.site = site

	headBytes, err := os.ReadFile(filepath.Join(site.out, "head.json"))
	if err != nil {
		return err
	}
	head, err := format.DecodeHead(headBytes)
	if err != nil {
		return err
	}
	for _, hp := range head.Profiles {
		if hp.Name == "en" {
			w.profilePath = "/" + hp.Path
		}
	}

	eng, err := search.Open(context.Background(), sc082DirFetcher{root: site.out})
	if err != nil {
		return err
	}
	resp, err := eng.Run(context.Background(), search.Request{
		Profile: "en",
		Text:    "gar\u00E7a beacon",
		Page:    &search.Page{Limit: 10},
	})
	if err != nil {
		return err
	}
	w.nativeTotal = resp.Total

	pg, err := openPage(site.srv.URL + harnessPath)
	if err != nil {
		return err
	}
	w.page = pg
	site.log.take()
	if err := pg.eval("tsuriLoad('/head.json', '/client/')", nil); err != nil {
		return err
	}
	for _, e := range site.log.takeEntries() {
		_, u, _ := strings.Cut(e.Line, " ")
		w.startPaths = append(w.startPaths, u)
	}
	maxFlight.Store(0)
	var browserOut struct {
		Total      int `json:"total"`
		Snippets   int `json:"snippets"`
		Highlights int `json:"highlights"`
	}
	err = pg.eval(`(async () => {
		const r = await tsuri.search('gar\u00E7a beacon', { profile: 'en', prefix: 'explicit', page: { limit: 10 } });
		const items = await Promise.all(r.results.map(h => h.data()));
		let hi = 0;
		for (const d of items) {
			for (const h of d.highlights) {
				const sub = d.excerpt.slice(h.start, h.end);
				if (sub.toLowerCase().includes('gar\u00E7a') || sub.toLowerCase().includes('beacon')) hi++;
			}
		}
		return { total: r.total, snippets: items.length, highlights: hi };
	})()`, &browserOut)
	if err != nil {
		return err
	}
	w.maxInFlight = maxFlight.Load()
	w.browserTotal = browserOut.Total
	w.browserSnippets = browserOut.Snippets
	w.highlightsChecked = browserOut.Highlights
	return nil
}

func (w *syncWorkerWorld) profilePrefetch() error {
	if err := w.ready("A-SC082-003"); err != nil {
		return err
	}
	if !slices.Contains(w.startPaths, w.profilePath) {
		return fmt.Errorf("A-SC082-003 cold bootstrap %v did not prefetch ProfileIndex %s", w.startPaths, w.profilePath)
	}
	return nil
}

func (w *syncWorkerWorld) concurrentBatches() error {
	if err := w.ready("A-SC082-004"); err != nil {
		return err
	}
	if w.maxInFlight < 2 {
		return fmt.Errorf("A-SC082-004 max concurrent object fetches = %d, want >= 2", w.maxInFlight)
	}
	return nil
}

func (w *syncWorkerWorld) exactHitsAndHighlights() error {
	if err := w.ready("A-SC082-005"); err != nil {
		return err
	}
	if w.browserTotal != w.nativeTotal || w.browserSnippets != 10 || w.highlightsChecked < 10 {
		return fmt.Errorf("A-SC082-005 got total=%d (want %d), snippets=%d, highlights=%d", w.browserTotal, w.nativeTotal, w.browserSnippets, w.highlightsChecked)
	}
	return nil
}

type sc082DirFetcher struct{ root string }

func (f sc082DirFetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(p)))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, &format.Error{Code: format.CodeSize, Message: "oversized object"}
	}
	return b, nil
}
