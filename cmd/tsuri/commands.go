package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gitea.local/rcarmo/tsuri/client"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/internal/dirlock"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/web"
)

// version is the CLI version, set at release time with -ldflags.
var version = "dev"

// The staged plan lives in STATE/staged (TSURI-001.7).
const (
	stagedDir       = "staged"
	stagedPlan      = "plan.json"
	stagedCandidate = "candidate.json.gz"
	stagedFiles     = "files"
)

// maxStagedPlan bounds a staged plan.json.
const maxStagedPlan = 256 << 20

func runPrepare(ctx context.Context, args []string, stdout io.Writer) error {
	f := newFlags("prepare")
	stateDir := f.str("state", "", true)
	site := f.str("site", "", false)
	records := f.str("records", "", false)
	complete := f.boolean("complete")
	fields := f.boolean("fields")
	metadata := f.str("metadata", "", false)
	lineage := f.str("lineage", "tsuri", false)
	if _, err := f.parse(args, 0, 0); err != nil {
		return err
	}
	if site.set == records.set {
		return fail(codeUsage, "prepare: need exactly one of --site or --records")
	}
	if metadata.set && !*fields {
		return fail(codeUsage, "prepare: --metadata requires --fields")
	}
	if f.given("complete") && !site.set {
		return fail(codeUsage, "prepare: --complete applies only to --site")
	}
	if lineage.v == "" {
		return fail(codeUsage, "prepare: empty --lineage")
	}
	var changes []build.Change
	var seen map[string]bool
	var err error
	if site.set {
		dirs, err := disjoint([2]string{"site", site.v}, [2]string{"state", stateDir.v})
		if err != nil {
			return err
		}
		if changes, seen, err = scanSite(dirs[0]); err != nil {
			return err
		}
	} else if changes, err = readRecords(records.v); err != nil {
		return err
	}
	store := state.DirStore{Dir: stateDir.v}
	if err := os.MkdirAll(store.Dir, 0o700); err != nil {
		return err
	}
	// The CLI lock serialises staging with tsuri publish. PrepareStore
	// takes the store lock itself.
	unlock, err := cliLock(store)
	if err != nil {
		return err
	}
	defer unlock()
	pub, ok, err := store.Published()
	if err != nil {
		return err
	}
	var parent format.FileRef
	if ok {
		parent = pub.Manifest
		if *complete {
			changes = append(changes, removals(pub, seen)...)
		}
	}
	staged := filepath.Join(store.Dir, stagedDir)
	tmp, err := os.MkdirTemp(store.Dir, stagedDir+".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	assets, err := client.Files()
	if err != nil {
		return err
	}
	options := []build.Option{build.WithClient(assets)}
	if *fields {
		var names []string
		if metadata.v != "" {
			names = strings.Split(metadata.v, ",")
		}
		options = append(options, build.WithSearchableFields(names))
	}
	plan, err := build.PrepareStore(ctx, store, lineage.v, state.Options{}, changes, build.DirSink(filepath.Join(tmp, stagedFiles)), options...)
	if err != nil {
		return err
	}
	// Removals were computed from the generation read above; another
	// publisher must not have replaced it since.
	if plan.Parent != parent {
		return fail(string(publish.CodeConflict), "the published generation changed during preparation; prepare again")
	}
	if plan.Unchanged {
		if err := os.RemoveAll(staged); err != nil {
			return err
		}
		return emit(stdout, plan)
	}
	b, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	cand, err := state.Marshal(plan.Candidate)
	if err != nil {
		return err
	}
	for name, body := range map[string][]byte{stagedPlan: b, stagedCandidate: cand} {
		if err := os.WriteFile(filepath.Join(tmp, name), body, 0o600); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(staged); err != nil {
		return err
	}
	if err := os.Rename(tmp, staged); err != nil {
		return err
	}
	return emit(stdout, plan)
}

// cliLock serialises CLI staging and publication on one state
// directory, separately from the store's own lock.
func cliLock(store state.DirStore) (func(), error) {
	return dirlock.Lock(filepath.Join(store.Dir, "cli.lock"))
}

func readBounded(p string, limit int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return search.ReadLimited(f, limit)
}

// loadStaged reads the staged plan and its candidate state.
func loadStaged(store state.DirStore) (*build.Plan, build.ObjectSource, error) {
	dir := filepath.Join(store.Dir, stagedDir)
	f, err := os.Open(filepath.Join(dir, stagedPlan))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fail(codeNothingStaged, "no staged plan in %s; run tsuri prepare", store.Dir)
	}
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	b, err := search.ReadLimited(f, maxStagedPlan)
	if err != nil {
		return nil, nil, err
	}
	var plan build.Plan
	if err := json.Unmarshal(b, &plan); err != nil {
		return nil, nil, fail(string(state.CodeCorrupt), "staged plan: %v", err)
	}
	cb, err := readBounded(filepath.Join(dir, stagedCandidate), state.MaxStoredState)
	if err != nil {
		return nil, nil, fail(string(state.CodeCorrupt), "staged candidate: %v", err)
	}
	if plan.Candidate, err = state.Unmarshal(cb); err != nil {
		return nil, nil, err
	}
	if plan.Candidate.Manifest != plan.Manifest || plan.Candidate.Revision != plan.Revision || plan.Candidate.Lineage != plan.Lineage {
		return nil, nil, fail(string(state.CodeCorrupt), "the staged candidate does not describe the staged plan")
	}
	return &plan, build.DirSink(filepath.Join(dir, stagedFiles)), nil
}

// hostFlags parses --state and --out and checks they are disjoint.
func hostFlags(name string, args []string, extra func(*flags)) (state.DirStore, *publish.LocalHost, *flags, error) {
	f := newFlags(name)
	stateDir := f.str("state", "", true)
	out := f.str("out", "", true)
	if extra != nil {
		extra(f)
	}
	if _, err := f.parse(args, 0, 0); err != nil {
		return state.DirStore{}, nil, nil, err
	}
	dirs, err := disjoint([2]string{"state", stateDir.v}, [2]string{"output", out.v})
	if err != nil {
		return state.DirStore{}, nil, nil, err
	}
	return state.DirStore{Dir: dirs[0]}, &publish.LocalHost{Dir: dirs[1]}, f, nil
}

func runPublish(ctx context.Context, args []string, stdout io.Writer) error {
	var dry *bool
	store, host, _, err := hostFlags("publish", args, func(f *flags) { dry = f.boolean("dry-run") })
	if err != nil {
		return err
	}
	unlock, err := cliLock(store)
	if err != nil {
		return err
	}
	defer unlock()
	plan, src, err := loadStaged(store)
	if err != nil {
		return err
	}
	if !*dry {
		if err := os.MkdirAll(host.Dir, 0o755); err != nil {
			return err
		}
	}
	receipt, report, err := publish.Publish(ctx, store, host, plan, src, publish.Options{DryRun: *dry})
	if err != nil {
		return err
	}
	committed := false
	if !*dry && receipt.Verified {
		if err := store.Commit(receipt); err != nil {
			return err
		}
		committed = true
		if err := os.RemoveAll(filepath.Join(store.Dir, stagedDir)); err != nil {
			return err
		}
	}
	return emit(stdout, map[string]any{"receipt": receipt, "report": report, "committed": committed})
}

func runRecover(ctx context.Context, args []string, stdout io.Writer) error {
	store, host, _, err := hostFlags("recover", args, nil)
	if err != nil {
		return err
	}
	receipt, report, err := publish.Recover(ctx, store, host, publish.Options{})
	if err != nil {
		return err
	}
	if err := store.Commit(receipt); err != nil {
		return err
	}
	return emit(stdout, map[string]any{"receipt": receipt, "report": report, "committed": true})
}

func runRollback(ctx context.Context, args []string, stdout io.Writer) error {
	store, host, _, err := hostFlags("rollback", args, nil)
	if err != nil {
		return err
	}
	if err := publish.Rollback(ctx, store, host); err != nil {
		return err
	}
	return emit(stdout, map[string]any{"rolled_back": true})
}

// outFlag parses a command whose only directory is --out.
func outFlag(name string, args []string, min, max int, extra func(*flags)) (string, []string, error) {
	f := newFlags(name)
	out := f.str("out", "", true)
	if extra != nil {
		extra(f)
	}
	rest, err := f.parse(args, min, max)
	if err != nil {
		return "", nil, err
	}
	return out.v, rest, nil
}

func runCheck(ctx context.Context, args []string, stdout io.Writer) error {
	out, _, err := outFlag("check", args, 0, 0, nil)
	if err != nil {
		return err
	}
	paths, err := search.Verify(ctx, search.DirFetcher(out))
	if err != nil {
		return err
	}
	sort.Strings(paths)
	return emit(stdout, map[string]any{"paths": paths})
}

func runSearch(ctx context.Context, args []string, stdout io.Writer) error {
	var profile, sortBy, limit *once
	var include, exclude *many
	var facets *bool
	out, rest, err := outFlag("search", args, 1, 1, func(f *flags) {
		profile = f.str("profile", "en", false)
		include = f.list("filter")
		exclude = f.list("exclude")
		sortBy = f.str("sort", "", false)
		facets = f.boolean("facets")
		limit = f.str("limit", "10", false)
	})
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(limit.v)
	if err != nil || n < 1 || n > 1000 {
		return fail(codeUsage, "search: --limit must be 1 to 1000")
	}
	req := search.Request{Text: rest[0], Profile: profile.v, Facets: *facets}
	byField := map[string]*search.Filter{}
	var order []string
	for _, spec := range []struct {
		vals []string
		add  func(*search.Filter, string)
	}{
		{*include, func(f *search.Filter, v string) { f.Any = append(f.Any, v) }},
		{*exclude, func(f *search.Filter, v string) { f.None = append(f.None, v) }},
	} {
		for _, fv := range spec.vals {
			field, val, ok := strings.Cut(fv, ":")
			if !ok || field == "" || val == "" {
				return fail(codeUsage, "search: filters are FIELD:VALUE, got %q", fv)
			}
			if byField[field] == nil {
				byField[field] = &search.Filter{Field: field}
				order = append(order, field)
			}
			spec.add(byField[field], val)
		}
	}
	for _, field := range order {
		req.Filters = append(req.Filters, *byField[field])
	}
	if sortBy.v != "" {
		field, dir, _ := strings.Cut(sortBy.v, ":")
		if field == "" || (dir != "" && dir != "desc" && dir != "asc") {
			return fail(codeUsage, "search: --sort is FIELD, FIELD:asc or FIELD:desc")
		}
		req.Sort = &search.Sort{Field: field, Descending: dir == "desc"}
	}
	e, err := search.Open(ctx, search.DirFetcher(out))
	if err != nil {
		return err
	}
	resp, err := e.Query(ctx, req)
	if err != nil {
		return err
	}
	type fieldHit struct {
		Name       string         `json:"name"`
		Positions  []uint32       `json:"positions"`
		Excerpt    string         `json:"excerpt"`
		Highlights []search.Range `json:"highlights"`
	}
	type hit struct {
		Fields     []fieldHit     `json:"fields,omitempty"`
		URL        string         `json:"url"`
		Title      string         `json:"title"`
		Score      float64        `json:"score"`
		Positions  []uint32       `json:"positions"`
		Excerpt    string         `json:"excerpt"`
		Highlights []search.Range `json:"highlights"`
	}
	hits := []hit{}
	for i, r := range resp.Results {
		if i == n {
			break
		}
		resolved, fr, err := e.Data(ctx, r.Reference())
		if err != nil {
			return err
		}
		x := resolved.Excerpt(fr, 30)
		h := hit{URL: resolved.URL, Title: fr.Title, Score: r.Score, Positions: resolved.Positions, Excerpt: x.Text, Highlights: x.UTF16}
		if len(resolved.Locations) > 0 {
			displays, err := search.FieldDisplays(fr, resolved.Locations, req.Profile)
			if err != nil {
				return err
			}
			for _, location := range resolved.Locations {
				excerpt := search.MakeWeightedExcerpt(displays[location.Field], location.Positions, location.Weights, 30)
				h.Fields = append(h.Fields, fieldHit{Name: location.Field, Positions: location.Positions, Excerpt: excerpt.Text, Highlights: excerpt.UTF16})
			}
		}
		hits = append(hits, h)
	}
	result := map[string]any{"query": req.Text, "profile": req.Profile, "total": len(resp.Results), "results": hits}
	if *facets {
		result["facets"] = resp.Facets
	}
	return emit(stdout, result)
}

func runExport(ctx context.Context, args []string, stdout io.Writer) error {
	var dest *once
	out, _, err := outFlag("export", args, 0, 0, func(f *flags) { dest = f.str("dest", "", true) })
	if err != nil {
		return err
	}
	dirs, err := disjoint([2]string{"output", out}, [2]string{"destination", dest.v})
	if err != nil {
		return err
	}
	src, dst := dirs[0], dirs[1]
	if entries, err := os.ReadDir(dst); err == nil && len(entries) > 0 {
		return fail(codeDestNotEmpty, "destination %s is not empty", dest.v)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	paths, err := search.Verify(ctx, search.DirFetcher(src))
	if err != nil {
		return err
	}
	sort.Strings(paths)
	// The export is built in a private directory next to the destination
	// and renamed into place only after it verifies on its own.
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var total int64
	for _, p := range paths {
		b, err := readBounded(filepath.Join(src, filepath.FromSlash(p)), exportReadLimit(p))
		if err != nil {
			return err
		}
		if err := checkDigest(p, b); err != nil {
			return err
		}
		target := filepath.Join(tmp, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		_, werr := f.Write(b)
		if err := errors.Join(werr, f.Sync(), f.Close()); err != nil {
			return err
		}
		total += int64(len(b))
	}
	again, err := search.Verify(ctx, search.DirFetcher(tmp))
	if err != nil {
		return fmt.Errorf("verifying the export: %w", err)
	}
	sort.Strings(again)
	if strings.Join(again, "\n") != strings.Join(paths, "\n") {
		return fail(string(format.CodeDigest), "the export's reachable paths differ from the source")
	}
	for _, p := range paths {
		b, err := readBounded(filepath.Join(tmp, filepath.FromSlash(p)), exportReadLimit(p))
		if err != nil {
			return err
		}
		if err := checkDigest(p, b); err != nil {
			return err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	// Remove fails unless the destination is still missing or empty.
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(codeDestNotEmpty, "destination %s: %v", dest.v, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return emit(stdout, map[string]any{"paths": paths, "bytes": total})
}

func exportReadLimit(p string) int64 {
	switch {
	case format.IsClientPath(p):
		return format.MaxClientAssetSize
	case p == "head.json":
		return format.MaxHeadSize
	case strings.HasPrefix(p, "manifests/"):
		return format.MaxManifestSize
	default:
		return format.MaxStoredSize
	}
}

// checkDigest checks a content-addressed file against its name. Client
// assets are named by build, not digest; verifying the copy checks them
// against the manifest.
func checkDigest(p string, b []byte) error {
	if p == "head.json" || format.IsClientPath(p) {
		return nil
	}
	want, _, _ := strings.Cut(path.Base(p), ".")
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want {
		return fail(string(format.CodeDigest), "%s does not match its digest", p)
	}
	return nil
}

func runGC(ctx context.Context, args []string, stdout io.Writer) error {
	var retention, lifetime, grace *once
	var retain *many
	var apply *bool
	store, host, _, err := hostFlags("gc", args, func(f *flags) {
		retention = f.str("retention", "", true)
		lifetime = f.str("lifetime", "", true)
		grace = f.str("grace", "", true)
		retain = f.list("retain")
		apply = f.boolean("apply")
	})
	if err != nil {
		return err
	}
	opt := publish.GCOptions{Now: time.Now().UTC()}
	for _, d := range []struct {
		name string
		v    string
		to   *time.Duration
	}{{"retention", retention.v, &opt.Retention}, {"lifetime", lifetime.v, &opt.SnapshotLifetime}, {"grace", grace.v, &opt.CacheGrace}} {
		if *d.to, err = time.ParseDuration(d.v); err != nil {
			return fail(codeUsage, "gc: --%s: %v", d.name, err)
		}
	}
	if len(*retain) > 0 {
		h, err := store.History()
		if err != nil {
			return err
		}
		for _, p := range *retain {
			found := false
			for _, g := range h.Generations {
				if g.Manifest.Path == p {
					opt.Retain = append(opt.Retain, g.Manifest)
					found = true
					break
				}
			}
			if !found {
				return fail(codeUsage, "gc: --retain %s names no recorded generation", p)
			}
		}
	}
	plan, err := publish.PlanGC(store, opt)
	if err != nil {
		return err
	}
	if *apply {
		if err := publish.CollectGarbage(ctx, store, host, plan); err != nil {
			return err
		}
	}
	return emit(stdout, map[string]any{"plan": plan, "applied": *apply})
}

func runServe(ctx context.Context, args []string, stdout io.Writer) error {
	var addr *once
	out, _, err := outFlag("serve", args, 0, 0, func(f *flags) { addr = f.str("addr", "127.0.0.1:8080", false) })
	if err != nil {
		return err
	}
	if info, err := os.Stat(out); err != nil || !info.IsDir() {
		return fail(codeUsage, "serve: --out %s is not a directory", out)
	}
	ln, err := net.Listen("tcp", addr.v)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: web.Handler(out), ReadHeaderTimeout: 10 * time.Second}
	if err := emit(stdout, map[string]string{"listening": "http://" + ln.Addr().String() + "/"}); err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runVersion(_ context.Context, args []string, stdout io.Writer) error {
	f := newFlags("version")
	if _, err := f.parse(args, 0, 0); err != nil {
		return err
	}
	return emit(stdout, map[string]any{
		"version":  version,
		"format":   format.Version{Major: format.Major, Minor: format.Minor},
		"analyser": analysis.AnalyserVersion,
		"ranking":  index.RankingVersion,
	})
}
