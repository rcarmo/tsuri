//go:build bdd

package bdd

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/internal/clientsrc"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

// benchProfile is docs/decisions/browser-benchmark.json.
type benchProfile struct {
	Schema string `json:"schema"`
	Status string `json:"status"`
	Corpus struct {
		Generator    string `json:"generator"`
		Pages        int    `json:"pages"`
		WordsPerPage int    `json:"words_per_page"`
		Vocabulary   int    `json:"vocabulary"`
		Seed         uint64 `json:"seed"`
	} `json:"corpus"`
	Queries     []string `json:"queries"`
	ColdRuns    int      `json:"cold_runs"`
	WarmRepeats int      `json:"warm_repeats"`
	Browser     string   `json:"browser"`
	Network     string   `json:"network"`
}

// budgetFile is docs/decisions/browser-budgets.json.
type budgetFile struct {
	Schema     string             `json:"schema"`
	Status     string             `json:"status"`
	Budgets    map[string]float64 `json:"budgets"`
	Exceptions []struct {
		Budget     string `json:"budget"`
		Reason     string `json:"reason"`
		ReviewedBy string `json:"reviewed_by"`
		Date       string `json:"date"`
	} `json:"exceptions"`
}

type percentiles struct {
	Samples int     `json:"samples"`
	P50     float64 `json:"p50_ms"`
	P95     float64 `json:"p95_ms"`
}

// benchReport is a tsuri-browser-report-v1 report (TSURI-012.12).
type benchReport struct {
	Schema              string          `json:"schema"`
	Measured            bool            `json:"measured"`
	ProfileStatus       string          `json:"profile_status"`
	Runtime             json.RawMessage `json:"runtime"`
	Browser             string          `json:"browser"`
	Device              string          `json:"device"`
	Network             string          `json:"network"`
	CrossOriginIsolated bool            `json:"cross_origin_isolated"`
	SearchableFields    bool            `json:"searchable_fields"`
	PageLimit           int             `json:"page_limit"`
	Corpus              struct {
		Generator   string `json:"generator"`
		Pages       int    `json:"pages"`
		SourceBytes int64  `json:"source_bytes"`
		OutputBytes int64  `json:"output_bytes"`
	} `json:"corpus"`
	Assets []struct {
		Name        string `json:"name"`
		StoredBytes int    `json:"stored_bytes"`
		GzipBytes   int    `json:"gzip_bytes"`
	} `json:"assets"`
	ClientGzipBytes int `json:"client_gzip_bytes"`
	Language        struct {
		BundledIn     string `json:"bundled_in"`
		SeparateBytes int    `json:"separate_bytes"`
	} `json:"language"`
	ColdStart struct {
		percentiles
		Requests int `json:"requests"`
		Bytes    int `json:"bytes"`
	} `json:"cold_start"`
	ColdFirstResult percentiles `json:"cold_first_result"`
	Warm            percentiles `json:"warm"`
	Queries         []struct {
		Query        string `json:"query"`
		Results      int    `json:"results"`
		ColdRequests int    `json:"cold_requests"`
		ColdBytes    int    `json:"cold_bytes"`
	} `json:"queries"`
	PeakMemoryBytes int64  `json:"peak_memory_bytes"`
	MemoryMethod    string `json:"memory_method"`
	Static          struct {
		Note string `json:"note"`
	} `json:"static"`
	Budgets map[string]float64 `json:"budgets"`
	Verdict string             `json:"verdict"`
}

func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return decodeStrict(b, v)
}

// splitmix64 is the corpus generator's random source.
type splitmix64 uint64

func (s *splitmix64) next() uint64 {
	*s += 0x9e3779b97f4a7c15
	z := uint64(*s)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

var syllables = func() []string {
	var out []string
	for _, c := range []string{"b", "d", "f", "g", "k", "l", "m", "n", "p", "r", "s", "t", "v", "z", "ch"} {
		for _, v := range []string{"a", "e", "i", "o"} {
			out = append(out, c+v)
		}
	}
	return out // 60 syllables
}()

// synthWord returns the vocabulary word of zero-based rank r: r+60 in base
// 60, one syllable per digit, so every word is distinct.
func synthWord(r int) string {
	n := r + len(syllables)
	var parts []string
	for n > 0 {
		parts = append([]string{syllables[n%len(syllables)]}, parts...)
		n /= len(syllables)
	}
	return strings.Join(parts, "")
}

// resolveQuery expands w:N and p:N:K references.
func resolveQuery(q string) string {
	fields := strings.Fields(strings.ReplaceAll(q, `"`, ` " `))
	var out strings.Builder
	quoted := false
	for _, f := range fields {
		switch {
		case f == `"`:
			if quoted {
				s := strings.TrimSuffix(out.String(), " ")
				out.Reset()
				out.WriteString(s + `" `)
			} else {
				out.WriteString(`"`)
			}
			quoted = !quoted
			continue
		case strings.HasPrefix(f, "w:"):
			n, _ := strconv.Atoi(f[2:])
			f = synthWord(n - 1)
		case strings.HasPrefix(f, "p:"):
			parts := strings.Split(f, ":")
			n, _ := strconv.Atoi(parts[1])
			k, _ := strconv.Atoi(parts[2])
			f = string([]rune(synthWord(n - 1))[:k]) + "*"
		}
		out.WriteString(f + " ")
	}
	return strings.TrimSpace(out.String())
}

// synthCorpus generates tsuri-synthetic-v1 pages: Zipf(1) word choice
// over the vocabulary, a heading every 100 words.
func synthCorpus(p benchProfile) ([]build.Change, int64, error) {
	c := p.Corpus
	if c.Generator != "tsuri-synthetic-v1" || c.Pages <= 0 || c.WordsPerPage <= 0 || c.Vocabulary <= 0 {
		return nil, 0, fmt.Errorf("unsupported corpus %+v", c)
	}
	cdf := make([]float64, c.Vocabulary)
	sum := 0.0
	for i := range cdf {
		sum += 1 / float64(i+1)
		cdf[i] = sum
	}
	var changes []build.Change
	var total int64
	for page := 0; page < c.Pages; page++ {
		rng := splitmix64(c.Seed*1_000_003 + uint64(page))
		var b strings.Builder
		fmt.Fprintf(&b, `<!doctype html><html lang="en"><head><title>Page %d</title></head><body>`, page)
		for i := 0; i < c.WordsPerPage; i++ {
			if i%100 == 0 {
				if i > 0 {
					b.WriteString("</p>")
				}
				fmt.Fprintf(&b, `<h2 id="s%d">Section %d</h2><p>`, i/100, i/100)
			}
			u := float64(rng.next()>>11) / (1 << 53) * sum
			r := sort.SearchFloat64s(cdf, u)
			if r >= c.Vocabulary {
				r = c.Vocabulary - 1
			}
			b.WriteString(synthWord(r) + " ")
		}
		b.WriteString("</p></body></html>")
		key := fmt.Sprintf("page-%05d", page)
		ch, _, err := htmlChange(key, "/"+key+".html", []byte(b.String()))
		if err != nil {
			return nil, 0, err
		}
		total += int64(b.Len())
		changes = append(changes, ch)
	}
	return changes, total, nil
}

func percentile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := int(math.Ceil(p*float64(len(s)))) - 1
	return s[max(i, 0)]
}

func summarise(xs []float64) percentiles {
	return percentiles{Samples: len(xs), P50: percentile(xs, 0.5), P95: percentile(xs, 0.95)}
}

func sumBytes(es []loggedRequest) int {
	n := 0
	for _, e := range es {
		n += e.Bytes
	}
	return n
}

const coldRunJS = `(async () => {
  const t0 = performance.now();
  await tsuriLoad('/head.json', '/client/');
  const t1 = performance.now();
  return { start: t1 - t0 };
})()`

const queryJS = `(async () => {
  const t0 = performance.now();
  const options = %s;
  const r = await tsuri.search(%s, options);
  if (options.page && r.results.length !== Math.min(r.total, options.page.limit)) throw Error('incorrect benchmark page length');
  if (r.results.some(h => 'url' in h)) throw Error('eager benchmark display URL');
  if (r.results.length) {
    const data = await r.results[0].data();
    if (options.fieldsExpected && (!data.fields || !data.fields.length)) throw Error('missing benchmark field display');
  }
  const ms = performance.now() - t0;
  const stats = await tsuri.stats();
  return { ms, results: r.total, wasmMemory: stats.wasmMemory, diagnosticHeap: stats.diagnosticHeap || 0, diagnosticGC: stats.diagnosticGC || 0, diagnosticTotal: stats.diagnosticTotal || 0, diagnosticCache: stats.diagnosticCache || 0, diagnosticPending: stats.diagnosticPending || 0, diagnosticBuffers: stats.diagnosticBuffers || 0, diagnosticActive: stats.diagnosticActive || 0 };
})()`

// memoryJS prefers the page's whole memory measurement and falls back to
// the worker's wasm linear memory where the browser does not offer it.
const memoryJS = `(async () => {
  try {
    if (self.crossOriginIsolated && performance.measureUserAgentSpecificMemory) {
      const m = await performance.measureUserAgentSpecificMemory();
      return { bytes: m.bytes, method: 'measureUserAgentSpecificMemory' };
    }
  } catch (e) {}
  const s = await tsuri.stats();
  return { bytes: s.wasmMemory, method: 'worker wasm linear memory (peak; excludes the JS heap)' };
})()`

// runBenchmark builds the profile's corpus with the client, then measures
// it in fresh browser contexts.
func runBenchmark(root string, p benchProfile) (*benchReport, error) {
	return runBenchmarkLog(root, p, func(string, ...any) {})
}

// runBenchmarkLog is runBenchmark with progress reported to logf.
func runBenchmarkLog(root string, p benchProfile, logf func(string, ...any)) (*benchReport, error) {
	if p.Network != "loopback" {
		return nil, fmt.Errorf("unsupported network profile %q", p.Network)
	}
	if p.ColdRuns < len(p.Queries) || p.WarmRepeats <= 0 {
		return nil, errors.New("cold_runs must cover every query and warm_repeats must be positive")
	}
	isolation, err := benchmarkIsolation(os.Getenv("TSURI_BENCH_NO_ISOLATION"))
	if err != nil {
		return nil, err
	}
	fields, pageLimit, err := benchmarkQueryMode(os.Getenv("TSURI_BENCH_FIELDS"), os.Getenv("TSURI_BENCH_PAGE_LIMIT"))
	if err != nil {
		return nil, err
	}
	queryOptions := map[string]any{"profile": "en", "fieldsExpected": fields}
	if pageLimit != 0 {
		queryOptions["page"] = map[string]int{"limit": pageLimit}
	}
	r := &benchReport{Schema: "tsuri-browser-report-v1", ProfileStatus: p.Status, Network: p.Network, SearchableFields: fields, PageLimit: pageLimit}
	if fields || pageLimit != 0 {
		r.ProfileStatus = "diagnostic"
	}
	if !isolation {
		r.ProfileStatus = "diagnostic"
	}
	prov, err := os.ReadFile(filepath.Join(root, "client", "dist", "PROVENANCE.json"))
	if err != nil {
		return nil, err
	}
	r.Runtime = json.RawMessage(prov)
	var provenance struct {
		Command []string `json:"command"`
	}
	if err := json.Unmarshal(prov, &provenance); err != nil {
		return nil, err
	}
	for _, arg := range provenance.Command {
		if strings.Contains(arg, "tsurireactorgc") {
			r.ProfileStatus = "diagnostic"
		}
	}
	files, candidateProvenance, err := benchmarkClientFiles()
	if err != nil {
		return nil, err
	}
	if candidateProvenance != nil {
		r.Runtime = json.RawMessage(candidateProvenance)
		r.ProfileStatus = "diagnostic"
	}
	for _, f := range files {
		var gz bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
		zw.Write(f.Data)
		zw.Close()
		r.Assets = append(r.Assets, struct {
			Name        string `json:"name"`
			StoredBytes int    `json:"stored_bytes"`
			GzipBytes   int    `json:"gzip_bytes"`
		}{f.Name, len(f.Data), gz.Len()})
		r.ClientGzipBytes += gz.Len()
	}
	r.Language.BundledIn = "core.wasm"
	r.Static.Note = "assets are stored and gzip-9 sizes of the published files; every other figure is measured in the browser"

	changes, srcBytes, err := synthCorpus(p)
	if err != nil {
		return nil, err
	}
	r.Corpus.Generator, r.Corpus.Pages, r.Corpus.SourceBytes = p.Corpus.Generator, p.Corpus.Pages, srcBytes
	logf("generated %d pages, %d bytes", p.Corpus.Pages, srcBytes)
	tmp, err := os.MkdirTemp("", "tsuri-bench-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	var buildOptions []build.Option
	if fields {
		buildOptions = append(buildOptions, build.WithSearchableFields(nil))
	}
	site, err := publishClientSiteFiles(tmp, "bench", state.Options{}, changes, files, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if isolation {
				w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
				w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
			}
			h.ServeHTTP(w, req)
		})
	}, buildOptions...)
	if err != nil {
		return nil, err
	}
	defer site.close()
	filepath.Walk(site.out, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			r.Corpus.OutputBytes += info.Size()
		}
		return nil
	})
	logf("published %d bytes", r.Corpus.OutputBytes)
	b, err := theBrowser()
	if err != nil {
		return nil, err
	}
	r.Browser, r.Device = b.version, hostDevice()

	queries := make([]string, len(p.Queries))
	for i, q := range p.Queries {
		queries[i] = resolveQuery(q)
		r.Queries = append(r.Queries, struct {
			Query        string `json:"query"`
			Results      int    `json:"results"`
			ColdRequests int    `json:"cold_requests"`
			ColdBytes    int    `json:"cold_bytes"`
		}{Query: queries[i]})
	}
	var starts, colds, warms []float64
	measure := func(pg *page) error {
		var actualIsolation bool
		if err := pg.eval(`self.crossOriginIsolated`, &actualIsolation); err != nil {
			return err
		}
		if actualIsolation != isolation {
			return fmt.Errorf("cross-origin isolation: got %t, want %t", actualIsolation, isolation)
		}
		r.CrossOriginIsolated = actualIsolation
		var m struct {
			Bytes  int64  `json:"bytes"`
			Method string `json:"method"`
		}
		if err := pg.eval(memoryJS, &m); err != nil {
			return err
		}
		if r.MemoryMethod != "" && r.MemoryMethod != m.Method {
			return fmt.Errorf("memory measured by %q and %q", r.MemoryMethod, m.Method)
		}
		r.PeakMemoryBytes, r.MemoryMethod = max(r.PeakMemoryBytes, m.Bytes), m.Method
		return nil
	}
	for run := 0; run < p.ColdRuns; run++ {
		pg, err := openPage(site.srv.URL + harnessPath)
		if err != nil {
			return nil, err
		}
		site.log.take()
		var st struct {
			Start float64 `json:"start"`
		}
		if err := pg.eval(coldRunJS, &st); err != nil {
			pg.close()
			return nil, err
		}
		startReqs := site.log.takeEntries()
		qi := run % len(queries)
		var q struct {
			MS             float64 `json:"ms"`
			Results        int     `json:"results"`
			WASMMemory     int64   `json:"wasmMemory"`
			DiagnosticHeap int64   `json:"diagnosticHeap"`
		}
		if err := pg.eval(fmt.Sprintf(queryJS, jsLiteral(queryOptions), jsLiteral(queries[qi])), &q); err != nil {
			pg.close()
			return nil, err
		}
		qReqs := site.log.takeEntries()
		logf("cold run %d: start %.0f ms, query %q %.0f ms, %d results, %d requests, WASM %d bytes", run, st.Start, queries[qi], q.MS, q.Results, len(qReqs), q.WASMMemory)
		starts = append(starts, st.Start)
		colds = append(colds, st.Start+q.MS)
		if run == 0 {
			r.ColdStart.Requests, r.ColdStart.Bytes = len(startReqs), sumBytes(startReqs)
		}
		if run < len(queries) {
			r.Queries[qi].Results, r.Queries[qi].ColdRequests, r.Queries[qi].ColdBytes = q.Results, len(qReqs), sumBytes(qReqs)
		}
		err = measure(pg)
		pg.close()
		if err != nil {
			return nil, err
		}
	}
	pg, err := openPage(site.srv.URL + harnessPath)
	if err != nil {
		return nil, err
	}
	defer pg.close()
	if err := pg.eval(coldRunJS, nil); err != nil {
		return nil, err
	}
	for pass := -1; pass < p.WarmRepeats; pass++ {
		for _, qs := range queries {
			var q struct {
				MS                float64 `json:"ms"`
				WASMMemory        int64   `json:"wasmMemory"`
				DiagnosticHeap    int64   `json:"diagnosticHeap"`
				DiagnosticGC      uint32  `json:"diagnosticGC"`
				DiagnosticTotal   uint64  `json:"diagnosticTotal"`
				DiagnosticCache   uint64  `json:"diagnosticCache"`
				DiagnosticPending uint64  `json:"diagnosticPending"`
				DiagnosticBuffers uint64  `json:"diagnosticBuffers"`
				DiagnosticActive  uint32  `json:"diagnosticActive"`
			}
			if err := pg.eval(fmt.Sprintf(queryJS, jsLiteral(queryOptions), jsLiteral(qs)), &q); err != nil {
				return nil, fmt.Errorf("warm pass %d query %q: %w", pass, qs, err)
			}
			logf("warm pass %d: %q %.0f ms, WASM %d bytes, diagnostic heap %d bytes, GC %d, total allocated %d, cache %d, pending %d, buffers %d, active %d", pass, qs, q.MS, q.WASMMemory, q.DiagnosticHeap, q.DiagnosticGC, q.DiagnosticTotal, q.DiagnosticCache, q.DiagnosticPending, q.DiagnosticBuffers, q.DiagnosticActive)
			if pass >= 0 { // the first pass warms the caches
				warms = append(warms, q.MS)
			}
		}
	}
	if err := measure(pg); err != nil {
		return nil, err
	}
	r.ColdStart.percentiles = summarise(starts)
	r.ColdFirstResult = summarise(colds)
	r.Warm = summarise(warms)
	r.Measured = true
	return r, nil
}

func hostDevice() string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "unknown"
	}
	cpus := 0
	model := ""
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			switch strings.TrimSpace(k) {
			case "processor":
				cpus++
			case "model name":
				model = strings.TrimSpace(v)
			}
		}
	}
	return fmt.Sprintf("%s, %d CPUs", model, cpus)
}

// judge applies the ratified budgets and reviewed exceptions
// (TSURI-012.13).
func judge(r *benchReport, b budgetFile) error {
	if r.ProfileStatus == "diagnostic" {
		return errors.New("diagnostic_only: modified corpus or runtime; no budget acceptance")
	}
	if b.Schema != "tsuri-browser-budgets-v1" || b.Status != "ratified" {
		return fmt.Errorf("unratified_budgets: budgets are %q, not ratified", b.Status)
	}
	measured := map[string]float64{
		"client_gzip_bytes":        float64(r.ClientGzipBytes),
		"cold_first_result_p95_ms": r.ColdFirstResult.P95,
		"warm_p95_ms":              r.Warm.P95,
		"peak_wasm_bytes":          float64(r.PeakMemoryBytes),
	}
	r.Budgets = b.Budgets
	var failed []string
	for _, name := range sortedKeys(b.Budgets) {
		v, ok := measured[name]
		if !ok {
			return fmt.Errorf("unknown budget %q", name)
		}
		if name == "peak_wasm_bytes" && v <= 0 {
			return errors.New("peak_wasm_bytes was not measured")
		}
		if v <= b.Budgets[name] {
			continue
		}
		excepted := false
		for _, e := range b.Exceptions {
			if e.Budget == name && e.Reason != "" && e.ReviewedBy != "" && e.Date != "" {
				excepted = true
			}
		}
		if !excepted {
			failed = append(failed, fmt.Sprintf("%s %.0f > %.0f", name, v, b.Budgets[name]))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("budgets exceeded without a reviewed exception: %s", strings.Join(failed, "; "))
	}
	return nil
}

// TestBrowserBenchmark runs the benchmark profile, agreed or not, and
// writes the report to TSURI_BENCH_REPORT (make bench-browser).
func TestBrowserBenchmark(t *testing.T) {
	out := os.Getenv("TSURI_BENCH_REPORT")
	if out == "" {
		t.Skip("set TSURI_BENCH_REPORT to run the browser benchmark")
	}
	if err := clientsrc.RequireWorkPath(os.Getenv("TSURI_TMP_ROOT"), out); err != nil {
		t.Fatal(err)
	}
	defer stopBrowser()
	root := filepath.Join("..", "..")
	var p benchProfile
	if err := readJSONFile(filepath.Join(root, "docs", "decisions", "browser-benchmark.json"), &p); err != nil {
		t.Fatal(err)
	}
	if n, _ := strconv.Atoi(os.Getenv("TSURI_BENCH_PAGES")); n > 0 {
		// Diagnostic runs only: the report records the reduced corpus.
		p.Corpus.Pages = n
		p.Status = "diagnostic"
	}
	r, err := runBenchmarkLog(root, p, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	var b budgetFile
	if err := readJSONFile(filepath.Join(root, "docs", "decisions", "browser-budgets.json"), &b); err != nil {
		t.Fatal(err)
	}
	r.Verdict = "pass"
	if err := judge(r, b); err != nil {
		r.Verdict = err.Error()
	}
	if r.Budgets == nil {
		r.Budgets = b.Budgets
	}
	enc, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(out, append(enc, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("report %s: %s", out, r.Verdict)
}

type benchWorld struct {
	stepState
	root    string
	profile benchProfile
	report  *benchReport
}

func (w *benchWorld) agreed() error {
	if err := readJSONFile(filepath.Join(w.root, "docs", "decisions", "browser-benchmark.json"), &w.profile); err != nil {
		return err
	}
	if w.profile.Schema != "tsuri-browser-benchmark-v1" || w.profile.Status != "agreed" {
		return fmt.Errorf("the benchmark profile is %q, not agreed", w.profile.Status)
	}
	return nil
}

func (w *benchWorld) run() error {
	var err error
	w.report, err = runBenchmark(w.root, w.profile)
	return err
}

func (w *benchWorld) sizes() error {
	if err := w.ready("A-SC016-001"); err != nil {
		return err
	}
	r := w.report
	if len(r.Assets) != 4 || r.ClientGzipBytes <= 0 || r.Language.BundledIn == "" || len(r.Queries) != len(w.profile.Queries) {
		return fmt.Errorf("A-SC016-001 report lacks asset, language or query records")
	}
	for _, q := range r.Queries {
		if q.ColdRequests <= 0 || q.ColdBytes <= 0 {
			return fmt.Errorf("A-SC016-001 query %q has no cold request record", q.Query)
		}
	}
	return nil
}

func (w *benchWorld) timings() error {
	if err := w.ready("A-SC016-002"); err != nil {
		return err
	}
	r := w.report
	if r.ColdStart.Samples != w.profile.ColdRuns || r.ColdFirstResult.Samples != w.profile.ColdRuns ||
		r.Warm.Samples != w.profile.WarmRepeats*len(w.profile.Queries) || r.ColdStart.P95 <= 0 || r.Warm.P95 <= 0 {
		return fmt.Errorf("A-SC016-002 report lacks latency percentiles: %+v %+v %+v", r.ColdStart, r.ColdFirstResult, r.Warm)
	}
	if r.PeakMemoryBytes <= 0 {
		return fmt.Errorf("A-SC016-002 peak worker memory was not measured")
	}
	return nil
}

func (w *benchWorld) budgets() error {
	if err := w.ready("A-SC016-003"); err != nil {
		return err
	}
	var b budgetFile
	if err := readJSONFile(filepath.Join(w.root, "docs", "decisions", "browser-budgets.json"), &b); err != nil {
		return fmt.Errorf("A-SC016-003 %v", err)
	}
	if err := judge(w.report, b); err != nil {
		return fmt.Errorf("A-SC016-003 %v", err)
	}
	return nil
}

func (w *benchWorld) measuredOnly() error {
	if err := w.ready("A-SC016-004"); err != nil {
		return err
	}
	if !w.report.Measured || w.report.Static.Note == "" || w.report.Browser == "" {
		return fmt.Errorf("A-SC016-004 report is not marked as a browser measurement")
	}
	return nil
}

func initializeBenchSteps(ctx *godog.ScenarioContext, root string) {
	w := &benchWorld{root: root}
	ctx.Step(`^the agreed corpus, query suite, browser device and network profile$`, w.prep(w.agreed))
	ctx.Step(`^I benchmark the candidate client against the ratified Tsuri performance budgets$`, w.prep(w.run))
	ctx.Step(`^the report records compressed client bytes, language bytes and per-query requests$`, w.sizes)
	ctx.Step(`^it records cold startup, warm and cold latency percentiles and peak worker memory$`, w.timings)
	ctx.Step(`^the chosen runtime meets the ratified thresholds or has an explicit reviewed exception$`, w.budgets)
	ctx.Step(`^compile-only results are not reported as measured browser performance$`, w.measuredOnly)
}
