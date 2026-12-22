//go:build bdd

package clidriver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/cucumber/godog"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/web"
)

// binaries holds the CLI and embedding example, built once per run with
// Cgo disabled. Explicit -race=false overrides a parent's GOFLAGS=-race;
// the enclosing test process still runs with its requested instrumentation.
var binaries struct {
	once sync.Once
	dir  string
	err  error
}

func buildBinaries(root string) (cli, embed string, err error) {
	binaries.once.Do(func() {
		binaries.dir, binaries.err = os.MkdirTemp("", "tsuri-bin-")
		if binaries.err != nil {
			return
		}
		for name, pkg := range map[string]string{"tsuri": "./cmd/tsuri", "embed": "./examples/embed"} {
			cmd := exec.Command("go", "build", "-race=false", "-o", filepath.Join(binaries.dir, name), pkg)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
			if out, err := cmd.CombinedOutput(); err != nil {
				binaries.err = fmt.Errorf("building %s: %v\n%s", pkg, err, out)
				return
			}
		}
	})
	return filepath.Join(binaries.dir, "tsuri"), filepath.Join(binaries.dir, "embed"), binaries.err
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// run is one command's outcome.
type run struct {
	stdout, stderr []byte
	code           int
}

func execute(env []string, dir, bin string, args ...string) (run, error) {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	r := run{stdout: out.Bytes(), stderr: errb.Bytes()}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		r.code = exit.ExitCode()
	case err != nil:
		return r, err
	}
	return r, nil
}

// ok decodes a successful command's JSON output into v.
func (r run) ok(v any) error {
	if r.code != 0 {
		return fmt.Errorf("exit %d: %s", r.code, r.stderr)
	}
	if v == nil {
		return nil
	}
	return json.Unmarshal(r.stdout, v)
}

// failure returns a failed command's machine-readable error code.
func (r run) failure() (string, error) {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := decodeStrict(r.stderr, &e); err != nil {
		return "", fmt.Errorf("error output %q: %v", r.stderr, err)
	}
	if e.Error.Code == "" || e.Error.Message == "" {
		return "", fmt.Errorf("error output %q lacks a code or message", r.stderr)
	}
	return e.Error.Code, nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

// snapshotTree maps every regular file under dir to its contents.
func snapshotTree(dir string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	return out, err
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

type cliWorld struct {
	root, tmp      string
	cli, embed     string
	site, st, out  string
	before         map[string]string // public output before the failing scan
	stateBefore    map[string]string
	locked         string
	scan           run
	plans          []cliPlan
	reused         []int
	exportPaths    []string
	fresh          string
	srv            *httptest.Server
	mu             sync.Mutex
	requests       []string // "status path" for every request to the fresh export
	embedRun       embedOutput
	tmpdir         string
	cwd            string
	stateAfterInit map[string]string
	outAfterInit   map[string]string
	dryRun         embedOutput
	dryState       map[string]string
	dryOut         map[string]string
	// setup is the first error of a Given or When step. Such steps
	// record it rather than fail, so that a missing capability fails the
	// scenario at a named assertion.
	setup error
}

// prep runs a Given or When step unless an earlier one failed.
func (w *cliWorld) prep(fn func() error) func() error {
	return func() error {
		if w.setup == nil {
			w.setup = fn()
		}
		return nil
	}
}

// ready fails assertion id when a Given or When step failed.
func (w *cliWorld) ready(id string) error {
	if w.setup != nil {
		return fmt.Errorf("%s cannot hold: %v", id, w.setup)
	}
	return nil
}

type cliPlan struct {
	Unchanged bool   `json:"unchanged"`
	Revision  uint64 `json:"revision"`
	Uploads   int    `json:"uploads"`
}

type embedOutput struct {
	Counters build.Counters `json:"counters"`
	Promoted bool           `json:"promoted"`
	Receipt  *state.Receipt `json:"receipt"`
}

func (w *cliWorld) tsuri(args ...string) (run, error) { return execute(nil, "", w.cli, args...) }

// indexRevision replaces the site with a fixture revision and prepares
// and publishes it as a complete snapshot.
func (w *cliWorld) indexRevision(v string) error {
	before, err := snapshotTree(w.out)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(w.site); err != nil {
		return err
	}
	if err := copyTree(filepath.Join(w.root, "testdata", "fixtures", "cli", v), w.site); err != nil {
		return err
	}
	r, err := w.tsuri("prepare", "--state", w.st, "--index-dir", w.out, "--site", w.site, "--complete")
	if err != nil {
		return err
	}
	var plan cliPlan
	if err := r.ok(&plan); err != nil {
		return fmt.Errorf("prepare %s: %w", v, err)
	}
	w.plans = append(w.plans, plan)
	if r, err = w.tsuri("publish", "--state", w.st, "--index-dir", w.out); err != nil {
		return err
	}
	if err := r.ok(nil); err != nil {
		return fmt.Errorf("publish %s: %w", v, err)
	}
	after, err := snapshotTree(w.out)
	if err != nil {
		return err
	}
	for p, contents := range before {
		next, exists := after[p]
		if p != "head.json" && (!exists || next != contents) {
			return fmt.Errorf("publication changed immutable file %s", p)
		}
	}
	srv := httptest.NewServer(web.Handler(w.out))
	defer srv.Close()
	paths, err := search.Verify(context.Background(), web.Fetcher{Base: srv.URL, Client: srv.Client()})
	if err != nil {
		return err
	}
	reused := 0
	for _, p := range paths {
		if _, exists := before[p]; exists && p != "head.json" && !strings.HasPrefix(p, "client/") {
			reused++
		}
	}
	w.reused = append(w.reused, reused)
	return nil
}

func (w *cliWorld) searchURLs(dir, profile, query string) ([]string, error) {
	r, err := w.tsuri("search", "--index-dir", dir, "--profile", profile, query)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []struct {
			URL string `json:"url"`
		} `json:"results"`
	}
	if err := r.ok(&resp); err != nil {
		return nil, err
	}
	urls := []string{}
	for _, x := range resp.Results {
		urls = append(urls, x.URL)
	}
	sort.Strings(urls)
	return urls, nil
}

// SC-014

func (w *cliWorld) previousCompleteIndex() error {
	return w.indexRevision("v1")
}

func (w *cliWorld) unreadableSubtree() error {
	if os.Geteuid() == 0 {
		return errors.New("SC-014 cannot make a subtree unreadable when running as root")
	}
	var err error
	if w.before, err = snapshotTree(w.out); err != nil {
		return err
	}
	if w.stateBefore, err = snapshotTree(w.st); err != nil {
		return err
	}
	// A readable page changes too, so a scan that ignored the error
	// would have something to stage.
	page := filepath.Join(w.site, "index.html")
	b, err := os.ReadFile(page)
	if err != nil {
		return err
	}
	if err := os.WriteFile(page, bytes.Replace(b, []byte("small"), []byte("tiny"), 1), 0o644); err != nil {
		return err
	}
	w.locked = filepath.Join(w.site, "guides")
	if err := os.Chmod(w.locked, 0); err != nil {
		return err
	}
	w.scan, err = w.tsuri("prepare", "--state", w.st, "--index-dir", w.out, "--site", w.site, "--complete")
	return err
}

// A-SC014-001
func (w *cliWorld) typedIncompleteInput() error {
	if err := w.ready("A-SC014-001"); err != nil {
		return err
	}
	if w.scan.code != 1 {
		return fmt.Errorf("A-SC014-001 the scan exited %d: %s", w.scan.code, w.scan.stdout)
	}
	code, err := w.scan.failure()
	if err != nil {
		return fmt.Errorf("A-SC014-001 %v", err)
	}
	if code != "incomplete_input" || len(w.scan.stdout) != 0 {
		return fmt.Errorf("A-SC014-001 the scan failed with %q and printed %q", code, w.scan.stdout)
	}
	return nil
}

// A-SC014-002
func (w *cliWorld) noInferredDeletion() error {
	if err := w.ready("A-SC014-002"); err != nil {
		return err
	}
	for _, name := range []string{"plan.json", "candidate.json"} {
		if _, err := os.Stat(filepath.Join(w.st, name)); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("A-SC014-002 %s was staged: %v", name, err)
		}
	}
	for q, want := range map[string]string{"clinch": "/guides/knots.html", "practical": "/guides/"} {
		got, err := w.searchURLs(w.out, "en", q)
		if err != nil {
			return fmt.Errorf("A-SC014-002 %v", err)
		}
		if !slices.Equal(got, []string{want}) {
			return fmt.Errorf("A-SC014-002 %q found %v, want %s", q, got, want)
		}
	}
	return nil
}

// A-SC014-003
func (w *cliWorld) nothingCommitted() error {
	if err := w.ready("A-SC014-003"); err != nil {
		return err
	}
	out, err := snapshotTree(w.out)
	if err != nil {
		return err
	}
	if !sameTree(w.before, out) {
		return errors.New("A-SC014-003 the public output changed")
	}
	st, err := snapshotTree(w.st)
	if err != nil {
		return err
	}
	if !sameTree(w.stateBefore, st) {
		return errors.New("A-SC014-003 the private state changed")
	}
	r, err := w.tsuri("publish", "--state", w.st, "--index-dir", w.out)
	if err != nil {
		return err
	}
	if code, err := r.failure(); err != nil || code != "nothing_staged" {
		return fmt.Errorf("A-SC014-003 publish after the failed scan gave %q, %v (exit %d)", code, err, r.code)
	}
	return nil
}

// SC-019

func (w *cliWorld) severalIncrementalPublications() error {
	for _, v := range []string{"v1", "v2", "v3"} {
		if err := w.indexRevision(v); err != nil {
			return err
		}
	}
	for i, p := range w.plans[1:] {
		if p.Unchanged || p.Uploads == 0 || w.reused[i+1] == 0 {
			return fmt.Errorf("publication %d uploaded %d and reused %d reachable objects", i+2, p.Uploads, w.reused[i+1])
		}
	}
	return nil
}

func (w *cliWorld) requestCompleteExport() error {
	r, err := w.tsuri("export", "--index-dir", w.out, "--dest", filepath.Join(w.tmp, "export"))
	if err != nil {
		return err
	}
	var out struct {
		Paths []string `json:"paths"`
		Bytes int64    `json:"bytes"`
	}
	if err := r.ok(&out); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	w.exportPaths = out.Paths
	sort.Strings(w.exportPaths)
	return nil
}

func (w *cliWorld) copyToFreshDestination() error {
	w.fresh = filepath.Join(w.tmp, "fresh")
	if err := copyTree(filepath.Join(w.tmp, "export"), w.fresh); err != nil {
		return err
	}
	// Neither the previous destination nor the export remains.
	if err := os.RemoveAll(w.out); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(w.tmp, "export")); err != nil {
		return err
	}
	h := web.Handler(w.fresh)
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: rw, status: http.StatusOK}
		h.ServeHTTP(rec, r)
		w.mu.Lock()
		w.requests = append(w.requests, fmt.Sprintf("%d %s", rec.status, r.URL.Path))
		w.mu.Unlock()
	}))
	return nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (w *cliWorld) fetcher() search.Fetcher {
	return web.Fetcher{Base: w.srv.URL, Client: w.srv.Client()}
}

// A-SC019-001
func (w *cliWorld) reachableObjectsExist() error {
	if err := w.ready("A-SC019-001"); err != nil {
		return err
	}
	ctx := context.Background()
	paths, err := search.Verify(ctx, w.fetcher())
	if err != nil {
		return fmt.Errorf("A-SC019-001 verifying the fresh destination: %v", err)
	}
	sort.Strings(paths)
	if !slices.Contains(paths, "head.json") || !slices.Equal(paths, w.exportPaths) {
		return fmt.Errorf("A-SC019-001 reachable %v, exported %v", paths, w.exportPaths)
	}
	files, err := snapshotTree(w.fresh)
	if err != nil {
		return err
	}
	if len(files) != len(paths) {
		return fmt.Errorf("A-SC019-001 the export holds %d files for %d reachable paths", len(files), len(paths))
	}
	// Objects are named by their digest; client assets carry theirs in the
	// manifest.
	headBytes, err := w.fetcher().Fetch(ctx, "head.json", 4096)
	if err != nil {
		return err
	}
	head, err := format.DecodeHead(headBytes)
	if err != nil {
		return err
	}
	manifestBytes, err := w.fetcher().Fetch(ctx, head.Manifest.Path, int64(head.Manifest.Size))
	if err != nil {
		return err
	}
	manifest, err := format.DecodeManifest(head.Manifest, manifestBytes)
	if err != nil {
		return err
	}
	clientDigest := map[string]string{}
	for _, f := range manifest.Assets {
		clientDigest[f.Path] = string(f.Digest)
	}
	for _, p := range paths {
		if p == "head.json" {
			continue
		}
		b, err := w.fetcher().Fetch(ctx, p, 64<<20)
		if err != nil {
			return fmt.Errorf("A-SC019-001 %s: %v", p, err)
		}
		sum := sha256.Sum256(b)
		want, _, _ := strings.Cut(path.Base(p), ".")
		if d, ok := clientDigest[p]; ok {
			want = d
		}
		if hex.EncodeToString(sum[:]) != want {
			return fmt.Errorf("A-SC019-001 %s has digest %x", p, sum)
		}
	}
	return nil
}

// A-SC019-002
func (w *cliWorld) fixtureQueriesSucceed() error {
	if err := w.ready("A-SC019-002"); err != nil {
		return err
	}
	var queries []struct {
		Query   string   `json:"query"`
		Profile string   `json:"profile"`
		URLs    []string `json:"urls"`
	}
	b, err := os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "cli", "queries.json"))
	if err != nil {
		return err
	}
	if err := decodeStrict(b, &queries); err != nil {
		return err
	}
	ctx := context.Background()
	e, err := search.Open(ctx, w.fetcher())
	if err != nil {
		return fmt.Errorf("A-SC019-002 the client did not start: %v", err)
	}
	for _, q := range queries {
		resp, err := e.Query(ctx, search.Request{Text: q.Query, Profile: q.Profile})
		if err != nil {
			return fmt.Errorf("A-SC019-002 %q: %v", q.Query, err)
		}
		got := []string{}
		for _, r := range resp.Results {
			resolved, err := e.ResolveReference(ctx, r.Reference())
			if err != nil {
				return err
			}
			got = append(got, resolved.URL)
		}
		sort.Strings(got)
		if !slices.Equal(got, q.URLs) {
			return fmt.Errorf("A-SC019-002 %q found %v, want %v", q.Query, got, q.URLs)
		}
	}
	return nil
}

// A-SC019-003
func (w *cliWorld) noPreviousDestination() error {
	if err := w.ready("A-SC019-003"); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.requests) == 0 {
		return errors.New("A-SC019-003 no request reached the fresh destination")
	}
	for _, r := range w.requests {
		status, p, _ := strings.Cut(r, " ")
		if status != "200" || !slices.Contains(w.exportPaths, strings.TrimPrefix(p, "/")) {
			return fmt.Errorf("A-SC019-003 request %s", r)
		}
	}
	for _, d := range []string{w.out, filepath.Join(w.tmp, "export")} {
		if _, err := os.Stat(d); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("A-SC019-003 %s still exists", d)
		}
	}
	return nil
}

// SC-020

func (w *cliWorld) runEmbed(records string, extra ...string) (embedOutput, error) {
	recs, err := filepath.Abs(filepath.Join(w.root, "testdata", "fixtures", "embed", records))
	if err != nil {
		return embedOutput{}, err
	}
	args := append([]string{"-state", w.st, "-index-dir", w.out, "-records", recs}, extra...)
	// No PATH: the example cannot look up an external indexer. It runs in
	// an empty working directory with its own temporary directory, both
	// checked afterwards.
	r, err := execute([]string{"TMPDIR=" + w.tmpdir, "PATH="}, w.cwd, w.embed, args...)
	if err != nil {
		return embedOutput{}, err
	}
	var out embedOutput
	if err := r.ok(&out); err != nil {
		return out, fmt.Errorf("example %s: %w", records, err)
	}
	return out, nil
}

func (w *cliWorld) embeddingExample() error {
	w.tmpdir = filepath.Join(w.tmp, "tmpdir")
	w.cwd = filepath.Join(w.tmp, "cwd")
	for _, d := range []string{w.tmpdir, w.cwd} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(w.root, "examples", "embed", "main.go")); err != nil {
		return err
	}
	out, err := w.runEmbed("records-v1.json")
	if err != nil {
		return err
	}
	if !out.Promoted || out.Counters.DocumentsAnalysed != 2 {
		return fmt.Errorf("the initial publication gave %+v", out)
	}
	if w.stateAfterInit, err = snapshotTree(w.st); err != nil {
		return err
	}
	w.outAfterInit, err = snapshotTree(w.out)
	return err
}

func (w *cliWorld) oneRecordChanges() error {
	// A dry run first: the receipt contract must not promote it.
	var err error
	if w.dryRun, err = w.runEmbed("records-v2.json", "-dry-run"); err != nil {
		return err
	}
	if w.dryState, err = snapshotTree(w.st); err != nil {
		return err
	}
	w.dryOut, err = snapshotTree(w.out)
	return err
}

func (w *cliWorld) examplePreparesUpdate() error {
	var err error
	w.embedRun, err = w.runEmbed("records-v2.json")
	return err
}

// A-SC020-001
func (w *cliWorld) onlyChangedReanalysed() error {
	if err := w.ready("A-SC020-001"); err != nil {
		return err
	}
	c := w.embedRun.Counters
	if c.DocumentsAnalysed != 1 || c.DocumentsRead != 2 || !w.embedRun.Promoted {
		return fmt.Errorf("A-SC020-001 the update gave %+v", w.embedRun)
	}
	for q, want := range map[string][]string{"dusk": {"/notes/heron/"}, "dawn": {}, "harbour": {"/notes/gull/"}} {
		got, err := w.searchURLs(w.out, "en", q)
		if err != nil {
			return fmt.Errorf("A-SC020-001 %v", err)
		}
		if !slices.Equal(got, want) {
			return fmt.Errorf("A-SC020-001 %q found %v, want %v", q, got, want)
		}
	}
	return nil
}

// A-SC020-002
func (w *cliWorld) noExternalProcessOrSite() error {
	if err := w.ready("A-SC020-002"); err != nil {
		return err
	}
	for _, d := range []string{w.tmpdir, w.cwd} {
		entries, err := os.ReadDir(d)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return fmt.Errorf("A-SC020-002 the example left %d entries in %s: %v", len(entries), d, entries)
		}
	}
	work, err := os.ReadDir(filepath.Join(w.tmp, "work"))
	if err != nil {
		return err
	}
	for _, e := range work {
		if e.Name() != "state" && e.Name() != "out" {
			return fmt.Errorf("A-SC020-002 the example wrote %s", e.Name())
		}
	}
	files, err := snapshotTree(w.out)
	if err != nil {
		return err
	}
	for p := range files {
		if strings.HasSuffix(p, ".html") {
			return fmt.Errorf("A-SC020-002 the output holds an HTML page %s", p)
		}
	}
	return nil
}

// A-SC020-003
func (w *cliWorld) receiptControlsPromotion() error {
	if err := w.ready("A-SC020-003"); err != nil {
		return err
	}
	if w.dryRun.Promoted || w.dryRun.Receipt != nil {
		return fmt.Errorf("A-SC020-003 the dry run gave %+v", w.dryRun)
	}
	if !sameTree(w.dryState, w.stateAfterInit) || !sameTree(w.dryOut, w.outAfterInit) {
		return errors.New("A-SC020-003 the dry run changed private state or public output")
	}
	if w.embedRun.Receipt == nil || w.embedRun.Receipt.Revision == 0 || !w.embedRun.Receipt.Manifest.Valid() || !w.embedRun.Promoted {
		return fmt.Errorf("A-SC020-003 the update receipt %+v", w.embedRun)
	}
	st, err := snapshotTree(w.st)
	if err != nil {
		return err
	}
	initial, hadInitial := w.stateAfterInit["root.json"]
	current, hasCurrent := st["root.json"]
	if !hadInitial || !hasCurrent || current == initial {
		return errors.New("A-SC020-003 the verified update did not promote root.json")
	}
	return nil
}

// A-SC020-004
func (w *cliWorld) noConsumerImports() error {
	if err := w.ready("A-SC020-004"); err != nil {
		return err
	}
	mods, err := declaredModules(w.root)
	if err != nil {
		return err
	}
	list := func(args ...string) ([]string, error) {
		cmd := exec.Command("go", append([]string{"list"}, args...)...)
		cmd.Dir = w.root
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list %v: %v", args, err)
		}
		return strings.Fields(string(out)), nil
	}
	direct, err := list("-f", `{{range .Imports}}{{.}} {{end}}`, "./examples/embed")
	if err != nil {
		return err
	}
	for _, p := range direct {
		if strings.Contains(strings.SplitN(p, "/", 2)[0], ".") && !strings.HasPrefix(p, "gitea.local/rcarmo/tsuri/") {
			return fmt.Errorf("A-SC020-004 the example imports %s", p)
		}
	}
	deps, err := list("-deps", "-f", `{{if not .Standard}}{{.ImportPath}}@{{with .Module}}{{.Path}}{{end}}{{end}}`, "./...")
	if err != nil {
		return err
	}
	for _, d := range deps {
		pkg, mod, _ := strings.Cut(d, "@")
		if mod != "gitea.local/rcarmo/tsuri" && !mods[mod] {
			return fmt.Errorf("A-SC020-004 %s comes from undeclared module %q", pkg, mod)
		}
	}
	return nil
}

// declaredModules returns the module paths required by go.mod.
func declaredModules(root string) (map[string]bool, error) {
	cmd := exec.Command("go", "mod", "edit", "-json")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var gomod struct {
		Require []struct{ Path string }
	}
	if err := json.Unmarshal(out, &gomod); err != nil {
		return nil, err
	}
	mods := map[string]bool{}
	for _, r := range gomod.Require {
		mods[r.Path] = true
	}
	return mods, nil
}

// Initialise registers the root CLI and embedding acceptance scenarios.
func Initialise(ctx *godog.ScenarioContext, root string) {
	w := &cliWorld{root: root}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		cli, embed, err := buildBinaries(root)
		if err != nil {
			return c, err
		}
		tmp, err := os.MkdirTemp("", "tsuri-cli-")
		*w = cliWorld{root: root, tmp: tmp, cli: cli, embed: embed,
			site: filepath.Join(tmp, "site"), st: filepath.Join(tmp, "work", "state"), out: filepath.Join(tmp, "work", "out")}
		return c, err
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		var cleanupErr error
		if w.srv != nil {
			w.srv.Close()
		}
		if w.locked != "" {
			cleanupErr = errors.Join(cleanupErr, os.Chmod(w.locked, 0o755))
		}
		if w.tmp != "" {
			cleanupErr = errors.Join(cleanupErr, os.RemoveAll(w.tmp))
		}
		return c, cleanupErr
	})
	ctx.Step(`^a previous complete standalone index$`, w.prep(w.previousCompleteIndex))
	ctx.Step(`^a subsequent scan cannot read a configured source subtree$`, w.prep(w.unreadableSubtree))
	ctx.Step(`^the scan fails with a typed incomplete-input error$`, w.typedIncompleteInput)
	ctx.Step(`^no missing document is inferred to be deleted$`, w.noInferredDeletion)
	ctx.Step(`^no new head or private published checkpoint is committed$`, w.nothingCommitted)

	ctx.Step(`^an index with reused objects from several prior incremental publications$`, w.prep(w.severalIncrementalPublications))
	ctx.Step(`^I request a complete export$`, w.prep(w.requestCompleteExport))
	ctx.Step(`^I copy only that export into a fresh empty static destination$`, w.prep(w.copyToFreshDestination))
	ctx.Step(`^every object reachable from the head and manifest exists with the expected digest$`, w.reachableObjectsExist)
	ctx.Step(`^the compatible client starts and all fixture queries succeed$`, w.fixtureQueriesSucceed)
	ctx.Step(`^no request requires any previous destination or generation directory$`, w.noPreviousDestination)

	ctx.Step(`^the public Go embedding example and fixture change records$`, w.prep(w.embeddingExample))
	ctx.Step(`^one record's searchable content changes and another record's fingerprint does not$`, w.prep(w.oneRecordChanges))
	ctx.Step(`^the example prepares the update through the public library API$`, w.prep(w.examplePreparesUpdate))
	ctx.Step(`^only the changed record is reanalysed and only supplied holders are read$`, w.onlyChangedReanalysed)
	ctx.Step(`^no external indexing process or temporary HTML site is required$`, w.noExternalProcessOrSite)
	ctx.Step(`^the hosting receipt contract controls checkpoint promotion$`, w.receiptControlsPromotion)
	ctx.Step(`^no consumer-specific package is imported by the example or core$`, w.noConsumerImports)
}
