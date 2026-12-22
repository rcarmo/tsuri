package refcorpus

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// BenchOptions configures one staged benchmark run.
type BenchOptions struct {
	SelfBinary  string
	CgroupTool  string
	Work        string
	Profile     Profile
	ChunkKiB    int // 64 (default) or 16
	Batches     []Batch
	ProfileTop  bool
	StepTimeout time.Duration
}

// CorpusStats summarises generated source pages before indexing.
type CorpusStats struct {
	Pages           int   `json:"pages"`
	EnglishPages    int   `json:"english_pages"`
	PortuguesePages int   `json:"portuguese_pages"`
	SourceHTMLBytes int64 `json:"source_html_bytes"`
	TotalWords      int64 `json:"total_words"`
	MeanWords       int   `json:"mean_words"`
	MedianWords     int   `json:"median_words"`
	P95Words        int   `json:"p95_words"`
	MaxWords        int   `json:"max_words"`
}

// RoleStorage summarises stored bytes and percentiles for one role or file class.
type RoleStorage struct {
	Role       string `json:"role"`
	Objects    int    `json:"objects"`
	TotalBytes int64  `json:"total_bytes"`
	MinBytes   int64  `json:"min_bytes"`
	P50Bytes   int64  `json:"p50_bytes"`
	P95Bytes   int64  `json:"p95_bytes"`
	MaxBytes   int64  `json:"max_bytes"`
}

// StepResult records one isolated build/update step.
type StepResult struct {
	Name            string   `json:"name"`
	Status          string   `json:"status"` // "passed", "oom_killed", "failed"
	Error           string   `json:"error,omitempty"`
	WallMS          float64  `json:"wall_ms"`
	UserMS          float64  `json:"user_ms"`
	SystemMS        float64  `json:"system_ms"`
	AllocBytes      uint64   `json:"alloc_bytes"`
	Mallocs         uint64   `json:"mallocs"`
	PeakRSSBytes    int64    `json:"peak_rss_bytes"`
	CgroupPeakBytes int64    `json:"cgroup_peak_bytes"`
	OOMKills        int      `json:"oom_kills"`
	AddedObjects    int      `json:"added_objects"`
	AddedBytes      int64    `json:"added_bytes"`
	RemovedObjects  int      `json:"removed_objects"`
	RemovedBytes    int64    `json:"removed_bytes"`
	HeadChanged     bool     `json:"head_changed"`
	PublicBytes     int64    `json:"public_bytes"`
	PrivateBytes    int64    `json:"private_bytes"`
	TopCPU          []string `json:"top_cpu,omitempty"`
	TopAlloc        []string `json:"top_alloc,omitempty"`
}

// QueryTraceMetrics records cold and warm request, byte and RTT-stage counts.
type QueryTraceMetrics struct {
	Name               string `json:"name"`
	Query              string `json:"query"`
	Filter             string `json:"filter,omitempty"`
	Sort               string `json:"sort,omitempty"`
	Matches            int    `json:"matches"`
	Displayed          int    `json:"displayed"`
	OpenRequests       int    `json:"open_requests"`
	OpenBytes          int64  `json:"open_bytes"`
	QueryRequests      int    `json:"query_requests"`
	QueryBytes         int64  `json:"query_bytes"`
	DataRequests       int    `json:"data_requests"`
	DataBytes          int64  `json:"data_bytes"`
	TotalRequests      int    `json:"total_requests"`
	TotalBytes         int64  `json:"total_bytes"`
	SerialCursorSteps  int    `json:"serial_cursor_steps"`
	DependentRTTStages int    `json:"dependent_rtt_stages"`
	WarmRequests       int    `json:"warm_requests"`
	WarmBytes          int64  `json:"warm_bytes"`
}

// BenchReport is the structured P1 benchmark output.
type BenchReport struct {
	Schema       string              `json:"schema"`
	Profile      Profile             `json:"profile"`
	ChunkTarget  int                 `json:"chunk_target_kib"`
	OS           string              `json:"os"`
	Arch         string              `json:"arch"`
	GoVersion    string              `json:"go_version"`
	Corpus       CorpusStats         `json:"corpus"`
	Steps        []StepResult        `json:"steps"`
	PublicRoles  []RoleStorage       `json:"public_roles"`
	PrivateRoles []RoleStorage       `json:"private_roles"`
	Queries      []QueryTraceMetrics `json:"queries"`
}

type stepWorkerSpec struct {
	Kind       string `json:"kind"` // "initial" or "records"
	SiteDir    string `json:"site_dir,omitempty"`
	Records    string `json:"records,omitempty"`
	StateDir   string `json:"state_dir"`
	OutDir     string `json:"out_dir"`
	ScratchDir string `json:"scratch_dir"`
	ChunkKiB   int    `json:"chunk_kib"`
	CPUProfile string `json:"cpu_profile,omitempty"`
	MemProfile string `json:"mem_profile,omitempty"`
}

type stepWorkerOutput struct {
	AllocBytes uint64 `json:"alloc_bytes"`
	Mallocs    uint64 `json:"mallocs"`
}

func applyChunkKiB(chunkKiB int) error {
	tree.DefaultBounds = tree.Bounds{Target: 65536, Min: 16384, Max: 262144}
	switch chunkKiB {
	case 0, 20:
		tree.DefaultTermLeafBounds = tree.Bounds{Target: 20480, Min: 6144, Max: 65536}
		tree.InlineLimit = 24 << 10
	case 16:
		tree.DefaultTermLeafBounds = tree.Bounds{Target: 16384, Min: 4096, Max: 65536}
		tree.InlineLimit = 16 << 10
	case 24:
		tree.DefaultTermLeafBounds = tree.Bounds{Target: 24576, Min: 8192, Max: 65536}
		tree.InlineLimit = 32 << 10
	case 64:
		tree.DefaultTermLeafBounds = tree.Bounds{Target: 65536, Min: 16384, Max: 262144}
		tree.InlineLimit = 64 << 10
	default:
		return fmt.Errorf("unsupported chunk target %d KiB", chunkKiB)
	}
	return nil
}

// RunBenchStep executes one isolated build/update step inside a child process.
func RunBenchStep(ctx context.Context, specPath, outPath string) (err error) {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return err
	}
	var spec stepWorkerSpec
	if err = json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	if err = applyChunkKiB(spec.ChunkKiB); err != nil {
		return err
	}
	var cpuFile *os.File
	if spec.CPUProfile != "" {
		cpuFile, err = os.Create(spec.CPUProfile)
		if err != nil {
			return err
		}
		if err = pprof.StartCPUProfile(cpuFile); err != nil {
			_ = cpuFile.Close()
			return err
		}
		defer func() {
			pprof.StopCPUProfile()
			_ = cpuFile.Close()
		}()
	}

	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)

	store, err := state.Open(spec.StateDir, spec.OutDir)
	if err != nil {
		return err
	}
	cfg := state.Config{FormatMinor: format.Minor, Metadata: []string{"description", "summary"}}
	opts := build.Options{IndexDir: store.IndexDir(), Lineage: "refcorpus", Config: cfg, ScratchDir: spec.ScratchDir}

	var plan *build.Plan
	if spec.Kind == "initial" {
		var htmlPaths []string
		err = filepath.WalkDir(spec.SiteDir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".html") {
				htmlPaths = append(htmlPaths, p)
			}
			return walkErr
		})
		if err != nil {
			return err
		}
		at := 0
		plan, err = build.PrepareStream(ctx, store, true, func() (build.Change, bool, error) {
			if at >= len(htmlPaths) {
				return build.Change{}, false, nil
			}
			p := htmlPaths[at]
			at++
			rel, e := filepath.Rel(spec.SiteDir, p)
			if e != nil {
				return build.Change{}, false, e
			}
			rel = filepath.ToSlash(rel)
			htmlBytes, e := os.ReadFile(p)
			if e != nil {
				return build.Change{}, false, e
			}
			ex, e := analysis.ExtractHTML(rel, htmlBytes)
			if e != nil {
				return build.Change{}, false, e
			}
			urlPath := "/" + strings.TrimSuffix(rel, "index.html")
			doc := build.Document{SourceKey: rel, URL: urlPath, Extraction: ex}
			return build.Change{Upsert: &doc}, true, nil
		}, opts)
	} else {
		f, e := os.Open(spec.Records)
		if e != nil {
			return e
		}
		defer f.Close()
		dec := json.NewDecoder(f)
		plan, err = build.PrepareStream(ctx, store, false, func() (build.Change, bool, error) {
			var rec Record
			if e := dec.Decode(&rec); errors.Is(e, io.EOF) {
				return build.Change{}, false, nil
			} else if e != nil {
				return build.Change{}, false, e
			}
			if rec.Remove != "" {
				return build.Change{Remove: rec.Remove}, true, nil
			}
			ex, e := analysis.ExtractHTML(rec.Upsert.Key, []byte(rec.Upsert.HTML))
			if e != nil {
				return build.Change{}, false, e
			}
			doc := build.Document{SourceKey: rec.Upsert.Key, URL: rec.Upsert.URL, Title: rec.Upsert.Title, Extraction: ex}
			return build.Change{Upsert: &doc}, true, nil
		}, opts)
	}
	if err != nil {
		return err
	}
	if !plan.Unchanged {
		if _, err = publish.Publish(ctx, store, plan, publish.Options{}); err != nil {
			return err
		}
	}

	runtime.ReadMemStats(&m1)
	if spec.MemProfile != "" {
		mf, e := os.Create(spec.MemProfile)
		if e != nil {
			return e
		}
		if e = pprof.Lookup("allocs").WriteTo(mf, 0); e != nil {
			_ = mf.Close()
			return e
		}
		_ = mf.Close()
	}
	out := stepWorkerOutput{
		AllocBytes: m1.TotalAlloc - m0.TotalAlloc,
		Mallocs:    m1.Mallocs - m0.Mallocs,
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return os.WriteFile(outPath, encoded, 0o600)
}

// Bench executes the full staged benchmark and cleans up temporary profiles/work.
func Bench(ctx context.Context, o BenchOptions) (BenchReport, error) {
	if o.ChunkKiB == 0 {
		o.ChunkKiB = 20
	}
	if err := applyChunkKiB(o.ChunkKiB); err != nil {
		return BenchReport{}, err
	}
	if len(o.Batches) == 0 {
		o.Batches = []Batch{
			{"noop", 1},
			{"typo", 1},
			{"insert3", 1},
			{"add", 1},
			{"remove", 1},
			{"body", 10},
		}
	}
	if err := prepareWork(o.Work); err != nil {
		return BenchReport{}, err
	}
	report := BenchReport{
		Schema:      "tsuri-bench-v1",
		Profile:     o.Profile,
		ChunkTarget: o.ChunkKiB,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		GoVersion:   runtime.Version(),
	}

	siteDir := filepath.Join(o.Work, "site")
	stateDir := filepath.Join(o.Work, "state")
	outDir := filepath.Join(o.Work, "public")
	inputsDir := filepath.Join(o.Work, "inputs")
	if err := os.MkdirAll(inputsDir, 0o755); err != nil {
		return report, err
	}

	corpusStats, phraseQuery, err := writeMeasuredSite(ctx, siteDir, o.Profile)
	if err != nil {
		return report, err
	}
	report.Corpus = corpusStats

	runStep := func(name, kind, recordsPath string, captureProfiles bool) StepResult {
		stepScratch := filepath.Join(o.Work, "scratch-"+strings.ReplaceAll(name, ":", "-"))
		_ = os.MkdirAll(stepScratch, 0o700)
		defer os.RemoveAll(stepScratch)

		beforeFiles, _, _ := inventory(outDir)
		beforeHead, _ := os.ReadFile(filepath.Join(outDir, "head.json"))

		specFile := filepath.Join(stepScratch, "spec.json")
		outFile := filepath.Join(stepScratch, "out.json")
		cgFile := filepath.Join(stepScratch, "cg.json")
		var cpuProf, memProf string
		if captureProfiles {
			cpuProf = filepath.Join(stepScratch, "cpu.pprof")
			memProf = filepath.Join(stepScratch, "alloc.pprof")
		}
		spec := stepWorkerSpec{
			Kind:       kind,
			SiteDir:    siteDir,
			Records:    recordsPath,
			StateDir:   stateDir,
			OutDir:     outDir,
			ScratchDir: filepath.Join(stepScratch, "inner"),
			ChunkKiB:   o.ChunkKiB,
			CPUProfile: cpuProf,
			MemProfile: memProf,
		}
		_ = os.MkdirAll(spec.ScratchDir, 0o700)
		b, _ := json.Marshal(spec)
		_ = os.WriteFile(specFile, b, 0o600)

		var cmd *exec.Cmd
		var stderr bytes.Buffer
		stepTimeout := o.StepTimeout
		if stepTimeout <= 0 {
			stepTimeout = 120 * time.Second
		}
		if kind == "initial" && stepTimeout < 900*time.Second {
			stepTimeout = 600 * time.Second
		}
		stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
		defer cancel()
		if o.CgroupTool != "" {
			safeName := strings.NewReplacer(":", "-", "/", "-").Replace(name)
			cmd = exec.CommandContext(stepCtx, "bash", o.CgroupTool, "bench-"+safeName, o.SelfBinary, "bench-step", "--spec", specFile, "--out", outFile)
			cmd.Env = append(os.Environ(), "CG_SUMMARY_FILE="+cgFile)
		} else {
			cmd = exec.CommandContext(stepCtx, o.SelfBinary, "bench-step", "--spec", specFile, "--out", outFile)
		}
		cmd.Stderr = &stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return nil
			}
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		cmd.WaitDelay = 3 * time.Second
		fmt.Fprintf(os.Stderr, "[bench] %s (%d pages, %d KiB)...\n", name, o.Profile.Pages, o.ChunkKiB)
		t0 := time.Now()
		runErr := cmd.Run()
		wallMS := float64(time.Since(t0)) / float64(time.Millisecond)

		res := StepResult{Name: name, Status: "passed", WallMS: wallMS}
		if cmd.ProcessState != nil {
			res.UserMS = float64(cmd.ProcessState.UserTime()) / float64(time.Millisecond)
			res.SystemMS = float64(cmd.ProcessState.SystemTime()) / float64(time.Millisecond)
			if rss := peakRSS(cmd.ProcessState); rss != nil {
				res.PeakRSSBytes = *rss
			}
		}
		if cgRaw, e := os.ReadFile(cgFile); e == nil {
			var cg struct {
				ExitCode  int   `json:"exit_code"`
				PeakBytes int64 `json:"peak_bytes"`
				OOMKills  int   `json:"oom_kills"`
			}
			if json.Unmarshal(cgRaw, &cg) == nil {
				res.CgroupPeakBytes = cg.PeakBytes
				res.OOMKills = cg.OOMKills
			}
		}
		if runErr != nil {
			if errors.Is(stepCtx.Err(), context.DeadlineExceeded) {
				res.Status = "timeout"
			} else if res.OOMKills > 0 || strings.Contains(runErr.Error(), "137") || strings.Contains(runErr.Error(), "killed") {
				res.Status = "oom_killed"
			} else {
				res.Status = "failed"
			}
			res.Error = strings.TrimSpace(stderr.String())
			if res.Error == "" {
				res.Error = runErr.Error()
			}
			return res
		}
		if outRaw, e := os.ReadFile(outFile); e == nil {
			var wo stepWorkerOutput
			if json.Unmarshal(outRaw, &wo) == nil {
				res.AllocBytes = wo.AllocBytes
				res.Mallocs = wo.Mallocs
			}
		}
		if captureProfiles {
			res.TopCPU = pprofTop(cpuProf, "-cum")
			res.TopAlloc = pprofTop(memProf, "-alloc_space")
			_ = os.Remove(cpuProf)
			_ = os.Remove(memProf)
		}
		afterFiles, pubTotal, _ := inventory(outDir)
		privTotal, _ := directorySize(stateDir)
		afterHead, _ := os.ReadFile(filepath.Join(outDir, "head.json"))
		res.HeadChanged = !bytes.Equal(beforeHead, afterHead)
		res.PublicBytes = pubTotal
		res.PrivateBytes = privTotal
		for p, entry := range afterFiles {
			if p == "head.json" {
				continue
			}
			if _, ok := beforeFiles[p]; !ok {
				res.AddedObjects++
				res.AddedBytes += entry.size
			}
		}
		for p, entry := range beforeFiles {
			if p == "head.json" {
				continue
			}
			if _, ok := afterFiles[p]; !ok {
				res.RemovedObjects++
				res.RemovedBytes += entry.size
			}
		}
		return res
	}

	initialRes := runStep("initial", "initial", "", o.ProfileTop)
	report.Steps = append(report.Steps, initialRes)
	if initialRes.Status != "passed" {
		return report, nil
	}

	report.PublicRoles, report.PrivateRoles, err = classifyStorage(outDir, stateDir)
	if err != nil {
		return report, err
	}

	g, err := New(o.Profile)
	if err != nil {
		return report, err
	}
	report.Queries, err = traceColdAndWarmQueries(ctx, outDir, g, phraseQuery)
	if err != nil {
		return report, err
	}

	mutator, err := NewMutator(o.Profile, o.Profile.Seed)
	if err != nil {
		return report, err
	}
	for idx, batch := range o.Batches {
		recPath := filepath.Join(inputsDir, fmt.Sprintf("%03d.jsonl", idx))
		if err := writeBatchRecords(g, mutator, batch, recPath); err != nil {
			return report, err
		}
		backupState := filepath.Join(o.Work, "backup-state")
		backupOut := filepath.Join(o.Work, "backup-public")
		_ = os.RemoveAll(backupState)
		_ = os.RemoveAll(backupOut)
		_ = copyHardlinkTree(stateDir, backupState)
		_ = copyHardlinkTree(outDir, backupOut)

		capture := o.ProfileTop && (batch.Kind == "typo" || batch.Kind == "insert3")
		step := runStep(fmt.Sprintf("%s:%d", batch.Kind, batch.Count), "records", recPath, capture)
		report.Steps = append(report.Steps, step)
		if step.Status != "passed" {
			_ = os.RemoveAll(stateDir)
			_ = os.RemoveAll(outDir)
			_ = os.Rename(backupState, stateDir)
			_ = os.Rename(backupOut, outDir)
		} else {
			_ = os.RemoveAll(backupState)
			_ = os.RemoveAll(backupOut)
		}
	}
	return report, nil
}

func writeMeasuredSite(ctx context.Context, dir string, p Profile) (CorpusStats, string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return CorpusStats{}, "", err
	}
	var stats CorpusStats
	words := make([]int, 0, p.Pages)
	phrase := ""
	for page, err := range Generate(p) {
		if err != nil {
			return CorpusStats{}, "", err
		}
		if err := ctx.Err(); err != nil {
			return CorpusStats{}, "", err
		}
		dest := filepath.Join(dir, filepath.FromSlash(page.Key))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return CorpusStats{}, "", err
		}
		if err := os.WriteFile(dest, []byte(page.HTML), 0o644); err != nil {
			return CorpusStats{}, "", err
		}
		stats.Pages++
		if page.Lang == "en" {
			stats.EnglishPages++
			if phrase == "" {
				if ex, e := analysis.ExtractHTML(page.Key, []byte(page.HTML)); e == nil && len(ex.Tokens) >= 12 {
					phrase = `"` + ex.Tokens[8].Text + " " + ex.Tokens[9].Text + `"`
				}
			}
		} else {
			stats.PortuguesePages++
		}
		stats.SourceHTMLBytes += int64(len(page.HTML))
		stats.TotalWords += int64(page.BodyTokens)
		words = append(words, page.BodyTokens)
	}
	if len(words) > 0 {
		sort.Ints(words)
		stats.MeanWords = int((stats.TotalWords + int64(len(words))/2) / int64(len(words)))
		stats.MedianWords = words[(len(words)-1)/2]
		stats.P95Words = words[(95*len(words)-1)/100]
		stats.MaxWords = words[len(words)-1]
	}
	return stats, phrase, nil
}

func writeBatchRecords(g *Generator, m *Mutator, batch Batch, dest string) error {
	var records []Record
	if batch.Kind == "noop" {
		live := m.Snapshot()
		if len(live) == 0 {
			return fmt.Errorf("no live pages for noop")
		}
		page, err := g.Page(live[0].Index, live[0].Rev)
		if err != nil {
			return err
		}
		records = append(records, PageRecord(page))
	} else {
		changes := map[int]Op{}
		for range batch.Count {
			op, err := m.Apply(batch.Kind)
			if err != nil {
				return err
			}
			changes[op.Index] = op
		}
		ids := make([]int, 0, len(changes))
		for id := range changes {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, id := range ids {
			c := changes[id]
			if c.Kind == "remove" {
				records = append(records, Record{Remove: c.Key})
			} else {
				page, err := g.Page(id, c.Rev)
				if err != nil {
					return err
				}
				records = append(records, PageRecord(page))
			}
		}
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, r := range records {
		if err := enc.Encode(r); err != nil {
			_ = f.Close()
			return err
		}
	}
	return f.Close()
}

func copyHardlinkTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return os.Link(p, target)
	})
}

func kindName(k format.Kind) string {
	switch k {
	case format.KindManifest:
		return "Manifest"
	case format.KindProfileIndex:
		return "ProfileIndex"
	case format.KindNode:
		return "Node"
	case format.KindTermLeaf:
		return "TermLeaf"
	case format.KindPostingChunk:
		return "PostingChunk"
	case format.KindFilterLeaf:
		return "FilterLeaf"
	case format.KindMemberChunk:
		return "MemberChunk"
	case format.KindSortLeaf:
		return "SortLeaf"
	case format.KindFragment:
		return "Fragment"
	case format.KindPageLeaf:
		return "PageLeaf"
	default:
		return fmt.Sprintf("Kind(%d)", k)
	}
}

func inspectObjectKind(path string) (format.Kind, int64, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return 0, 0, err
	}
	defer zr.Close()
	var header [16]byte
	n, _ := io.ReadFull(zr, header[:])
	if n < 10 || header[0] != 0x85 || header[1] != 0x65 || string(header[2:7]) != format.Magic {
		return 0, 0, fmt.Errorf("unexpected envelope header in %s", path)
	}
	// Envelope: [ "tsuri", major, minor, kind, payload ]
	pos := 7
	for range 2 {
		if pos >= n {
			return 0, 0, fmt.Errorf("short version in %s", path)
		}
		b := header[pos]
		pos++
		if b >= 24 {
			pos += 1 << (b - 24)
		}
	}
	if pos >= n {
		return 0, 0, fmt.Errorf("short kind in %s", path)
	}
	kb := header[pos]
	var kind uint8
	if kb < 24 {
		kind = kb
	} else if kb == 24 && pos+1 < n {
		kind = header[pos+1]
	}
	return format.Kind(kind), st.Size(), nil
}

func summarizeRoles(buckets map[string][]int64) []RoleStorage {
	names := make([]string, 0, len(buckets))
	for name := range buckets {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]RoleStorage, 0, len(names))
	for _, name := range names {
		sizes := buckets[name]
		if len(sizes) == 0 {
			continue
		}
		slices.Sort(sizes)
		var sum int64
		for _, sz := range sizes {
			sum += sz
		}
		out = append(out, RoleStorage{
			Role:       name,
			Objects:    len(sizes),
			TotalBytes: sum,
			MinBytes:   sizes[0],
			P50Bytes:   sizes[(len(sizes)-1)/2],
			P95Bytes:   sizes[(95*len(sizes)-1)/100],
			MaxBytes:   sizes[len(sizes)-1],
		})
	}
	return out
}

func classifyStorage(outDir, stateDir string) ([]RoleStorage, []RoleStorage, error) {
	pubBuckets := map[string][]int64{}
	pubDigests := map[string]bool{}
	err := filepath.WalkDir(outDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		rel, _ := filepath.Rel(outDir, p)
		rel = filepath.ToSlash(rel)
		if rel == "head.json" {
			pubBuckets["head.json"] = append(pubBuckets["head.json"], st.Size())
			return nil
		}
		if strings.HasSuffix(rel, ".cbor.gz") {
			k, sz, e := inspectObjectKind(p)
			if e != nil {
				return e
			}
			pubBuckets[kindName(k)] = append(pubBuckets[kindName(k)], sz)
			pubDigests[filepath.Base(rel)] = true
		} else {
			pubBuckets["client_asset"] = append(pubBuckets["client_asset"], st.Size())
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	privBuckets := map[string][]int64{}
	err = filepath.WalkDir(stateDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		base := d.Name()
		if strings.HasSuffix(base, ".cbor.gz") {
			if pubDigests[base] {
				privBuckets["duplicated_public_object"] = append(privBuckets["duplicated_public_object"], st.Size())
				return nil
			}
			k, sz, e := inspectObjectKind(p)
			if e != nil {
				return e
			}
			privBuckets[kindName(k)] = append(privBuckets[kindName(k)], sz)
		} else {
			privBuckets[base] = append(privBuckets[base], st.Size())
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return summarizeRoles(pubBuckets), summarizeRoles(privBuckets), nil
}

type benchDirFetcher struct {
	root    string
	fetched []FetchTrace
}

func (f *benchDirFetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	data, err := readBoundedFile(filepath.Join(f.root, filepath.FromSlash(p)), limit)
	if err == nil {
		f.fetched = append(f.fetched, FetchTrace{Path: p, Bytes: int64(len(data))})
	}
	return data, err
}

func traceColdAndWarmQueries(ctx context.Context, outDir string, g *Generator, phrase string) ([]QueryTraceMetrics, error) {
	en := g.words[0].words
	mid := en[1000]
	pref := []rune(mid)
	if len(pref) > 5 {
		pref = pref[:5]
	}
	if phrase == "" {
		phrase = `"` + en[0] + " " + en[1] + `"`
	}
	specs := []struct {
		name, text, filter, sortField string
	}{
		{"single_term", mid, "", ""},
		{"common_word", en[0], "", ""},
		{"two_words", en[0] + " " + mid, "", ""},
		{"exact_phrase", phrase, "", ""},
		{"prefix", string(pref) + "*", "", ""},
		{"filtered_sort", en[0], "section:notes", "date"},
	}

	var out []QueryTraceMetrics
	for _, sp := range specs {
		fetcher := &benchDirFetcher{root: outDir}
		engine, err := search.Open(ctx, fetcher)
		if err != nil {
			return nil, err
		}
		openCount := len(fetcher.fetched)
		var openBytes int64
		for _, ft := range fetcher.fetched[:openCount] {
			openBytes += ft.Bytes
		}

		req := search.Request{
			Text:    sp.text,
			Profile: "en",
			Page:    &search.Page{Limit: 10},
		}
		if sp.filter != "" {
			field, val, _ := strings.Cut(sp.filter, ":")
			req.Filters = []search.Filter{{Field: field, Any: []string{val}}}
		}
		if sp.sortField != "" {
			req.Sort = &search.Sort{Field: sp.sortField, Descending: true}
		}

		resp, err := engine.Query(ctx, req)
		if err != nil {
			return nil, err
		}
		queryTraces := fetcher.fetched[openCount:]
		var queryBytes int64
		hasProfileIdx, hasNode, hasLeaf, hasChunk := false, false, false, false
		for _, ft := range queryTraces {
			queryBytes += ft.Bytes
			if strings.HasPrefix(ft.Path, "manifests/") {
				hasProfileIdx = true
			} else if strings.HasPrefix(ft.Path, "objects/") {
				if k, _, e := inspectObjectKind(filepath.Join(outDir, filepath.FromSlash(ft.Path))); e == nil {
					switch k {
					case format.KindNode:
						hasNode = true
					case format.KindTermLeaf, format.KindFilterLeaf, format.KindSortLeaf, format.KindPageLeaf:
						hasLeaf = true
					case format.KindPostingChunk, format.KindMemberChunk:
						hasChunk = true
					}
				}
			}
		}

		dataStart := len(fetcher.fetched)
		for _, hit := range resp.Results {
			_, frag, e := engine.Data(ctx, hit.BorrowedReference())
			if e != nil {
				return nil, e
			}
			_ = hit.Excerpt(frag, search.DefaultWindow)
		}
		dataTraces := fetcher.fetched[dataStart:]
		var dataBytes int64
		for _, ft := range dataTraces {
			dataBytes += ft.Bytes
		}

		// Dependent RTT depth: head -> manifest (2) + [routing node if any] + [leaf batch] + [overflow chunk batch] + [fragment batch]
		stages := openCount
		if hasProfileIdx {
			// ProfileIndex is prefetched alongside Manifest when using head.Profiles in browser,
			// or 1 step on sequential Go Engine.
			stages++
		}
		if hasNode {
			stages++
		}
		if hasLeaf {
			stages++
		}
		if hasChunk {
			stages++
		}
		if len(dataTraces) > 0 {
			stages++
		}

		// Warm repeat on the same engine
		warmStart := len(fetcher.fetched)
		warmResp, err := engine.Query(ctx, req)
		if err != nil {
			return nil, err
		}
		for _, hit := range warmResp.Results {
			if _, _, e := engine.Data(ctx, hit.BorrowedReference()); e != nil {
				return nil, e
			}
		}
		warmTraces := fetcher.fetched[warmStart:]
		var warmBytes int64
		for _, ft := range warmTraces {
			warmBytes += ft.Bytes
		}

		out = append(out, QueryTraceMetrics{
			Name:               sp.name,
			Query:              sp.text,
			Filter:             sp.filter,
			Sort:               sp.sortField,
			Matches:            resp.Total,
			Displayed:          len(resp.Results),
			OpenRequests:       openCount,
			OpenBytes:          openBytes,
			QueryRequests:      len(queryTraces),
			QueryBytes:         queryBytes,
			DataRequests:       len(dataTraces),
			DataBytes:          dataBytes,
			TotalRequests:      len(fetcher.fetched) - len(warmTraces),
			TotalBytes:         openBytes + queryBytes + dataBytes,
			SerialCursorSteps:  len(fetcher.fetched) - len(warmTraces),
			DependentRTTStages: stages,
			WarmRequests:       len(warmTraces),
			WarmBytes:          warmBytes,
		})
	}
	return out, nil
}

func pprofTop(profilePath, sortFlag string) []string {
	if profilePath == "" {
		return nil
	}
	if _, err := os.Stat(profilePath); err != nil {
		return nil
	}
	out, err := exec.Command("go", "tool", "pprof", "-top", "-nodecount=10", sortFlag, profilePath).Output()
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "File:") || strings.HasPrefix(trimmed, "Build ID:") || strings.HasPrefix(trimmed, "Type:") ||
			strings.HasPrefix(trimmed, "Time:") || strings.HasPrefix(trimmed, "Duration:") ||
			strings.HasPrefix(trimmed, "Showing nodes") || strings.HasPrefix(trimmed, "Dropped ") ||
			strings.HasPrefix(trimmed, "flat ") {
			continue
		}
		lines = append(lines, trimmed)
		if len(lines) == 10 {
			break
		}
	}
	return lines
}
