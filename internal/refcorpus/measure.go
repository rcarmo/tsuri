package refcorpus

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
)

// Batch groups mutations into one prepare/publication operation.
type Batch struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// ParseBatches reads an ordered list such as body:1,body:10,noop:1.
func ParseBatches(text string) ([]Batch, error) {
	var out []Batch
	for _, item := range strings.Split(text, ",") {
		parts := strings.Split(item, ":")
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid operation batch %q", item)
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil || n < 1 || n > 100000 {
			return nil, fmt.Errorf("invalid batch size %q", item)
		}
		switch parts[0] {
		case "body", "typo", "insert3", "meta", "tag", "add", "remove":
		case "noop":
			if n != 1 {
				return nil, fmt.Errorf("noop count must be one")
			}
		default:
			return nil, fmt.Errorf("unknown operation %q", parts[0])
		}
		out = append(out, Batch{parts[0], n})
	}
	return out, nil
}

// MeasureOptions contains explicit CLI capabilities; unsupported requested
// flags fail the run. There is no automatic fallback to another command.
type MeasureOptions struct {
	Binary    string
	Arguments []string
	Work      string
	Profile   Profile
	Batches   []Batch
	Trace     bool
	Metadata  string
}

// CommandMetrics records resources for one child command, excluding corpus
// generation and output inventories.
type CommandMetrics struct {
	Args         []string `json:"args"`
	WallMS       float64  `json:"wall_ms"`
	UserMS       float64  `json:"user_ms"`
	SystemMS     float64  `json:"system_ms"`
	PeakRSSBytes *int64   `json:"peak_rss_bytes"`
	Stdout       string   `json:"stdout_log"`
	Stderr       string   `json:"stderr_log"`
}

// OperationMetrics records physical output changes separately from head.
type OperationMetrics struct {
	Name           string           `json:"name"`
	Commands       []CommandMetrics `json:"commands"`
	AddedObjects   int              `json:"added_objects"`
	AddedBytes     int64            `json:"added_bytes"`
	RemovedObjects int              `json:"removed_objects"`
	RemovedBytes   int64            `json:"removed_bytes"`
	HeadChanged    bool             `json:"head_changed"`
	OutputBytes    int64            `json:"output_bytes"`
	StateBytes     int64            `json:"state_bytes"`
}

// QueryMetrics distinguishes unavailable request traces from zero fetches.
type QueryMetrics struct {
	Name     string         `json:"name"`
	Command  CommandMetrics `json:"command"`
	Results  int            `json:"result_count"`
	Requests *int           `json:"requests"`
	Bytes    *int64         `json:"stored_bytes"`
}

// FetchTrace records one successful public read.
type FetchTrace struct {
	Path  string `json:"path"`
	Bytes int64  `json:"stored_bytes"`
}

// ColdExactMetrics records the phases of one fresh, one-result search.
type ColdExactMetrics struct {
	Command CommandMetrics `json:"command"`
	Total   int            `json:"total"`
	Open    []FetchTrace   `json:"open"`
	Query   []FetchTrace   `json:"query"`
	Data    []FetchTrace   `json:"data"`
}

// GenerationEvidence retains the exact initial publication bytes.
type GenerationEvidence struct {
	Head     []byte `json:"head"`
	Manifest []byte `json:"manifest"`
}

// MetricsReport is the portable, layout-independent measurement record.
type MetricsReport struct {
	Schema            string              `json:"schema"`
	Status            string              `json:"status"`
	Error             string              `json:"error,omitempty"`
	Profile           Profile             `json:"profile"`
	CorpusDigest      string              `json:"corpus_digest"`
	BinaryDigest      string              `json:"binary_digest"`
	Version           json.RawMessage     `json:"version"`
	VersionCommand    CommandMetrics      `json:"version_command"`
	OS                string              `json:"os"`
	Arch              string              `json:"arch"`
	CPUs              int                 `json:"cpus"`
	Operations        []OperationMetrics  `json:"operations"`
	Queries           []QueryMetrics      `json:"queries"`
	ColdExact         *ColdExactMetrics   `json:"cold_exact,omitempty"`
	InitialGeneration *GenerationEvidence `json:"initial_generation,omitempty"`
	NoopHeadBefore    []byte              `json:"noop_head_before,omitempty"`
	NoopHeadAfter     []byte              `json:"noop_head_after,omitempty"`
}

// WriteReport publishes a report atomically on its destination filesystem.
func WriteReport(path string, r MetricsReport) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".metrics-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Measure drives the supplied binary through its standalone CLI.
func Measure(ctx context.Context, o MeasureOptions) (report MetricsReport, err error) {
	report = MetricsReport{Schema: "tsuri-metrics-v1", Status: "failed", Profile: o.Profile, OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU()}
	defer func() {
		if err != nil {
			report.Error = err.Error()
		}
	}()
	if err = ctx.Err(); err != nil {
		return
	}
	if _, err = New(o.Profile); err != nil {
		return
	}
	if o.Profile.Pages < 1 {
		err = fmt.Errorf("refcorpus: measurement needs live pages")
		return
	}
	if err = prepareWork(o.Work); err != nil {
		return
	}
	o.Work, err = filepath.Abs(o.Work)
	if err != nil {
		return
	}
	o.Binary, err = exec.LookPath(o.Binary)
	if err != nil {
		return
	}
	o.Binary, err = filepath.Abs(o.Binary)
	if err != nil {
		return
	}
	report.BinaryDigest, err = fileDigest(o.Binary)
	if err != nil {
		return
	}
	report.CorpusDigest, err = Digest(ctx, o.Profile)
	if err != nil {
		return
	}
	runner := metricRunner{binary: o.Binary, prefix: o.Arguments, work: o.Work}
	versionCommand, version, runErr := runner.run(ctx, "version")
	report.VersionCommand = versionCommand
	if runErr != nil {
		err = runErr
		return
	}
	if !json.Valid(version) {
		err = fmt.Errorf("refcorpus: version did not return JSON")
		return
	}
	report.Version = json.RawMessage(version)
	site := filepath.Join(o.Work, "site")
	if err = WriteSite(ctx, site, o.Profile); err != nil {
		return
	}
	state, out := filepath.Join(o.Work, "state"), filepath.Join(o.Work, "public")
	initial := []string{"prepare", "--state", state, "--index-dir", out, "--site", site, "--complete", "--lineage", "refcorpus"}
	if o.Metadata != "" {
		initial = append(initial, "--metadata", o.Metadata)
	}
	op, opErr := runner.operation(ctx, "initial", initial, state, out)
	report.Operations = append(report.Operations, op)
	if opErr != nil {
		err = opErr
		return
	}
	report.InitialGeneration, err = captureGeneration(out)
	if err != nil {
		return
	}
	g, _ := New(o.Profile)
	m, _ := NewMutator(o.Profile, o.Profile.Seed)
	for j, batch := range o.Batches {
		if _, e := ParseBatches(fmt.Sprintf("%s:%d", batch.Kind, batch.Count)); e != nil {
			err = e
			return
		}
		input := filepath.Join(o.Work, "inputs", fmt.Sprintf("%03d.jsonl", j))
		if err = os.MkdirAll(filepath.Dir(input), 0755); err != nil {
			return
		}
		var records []Record
		if batch.Kind == "noop" {
			live := m.Snapshot()
			if len(live) == 0 {
				err = fmt.Errorf("refcorpus: no-op needs a live page")
				return
			}
			page, e := g.Page(live[0].Index, live[0].Rev)
			if e != nil {
				err = e
				return
			}
			records = append(records, PageRecord(page))
		} else {
			// Multiple edits may select one page. Emit each final identity once.
			changes := map[int]Op{}
			for k := 0; k < batch.Count; k++ {
				change, e := m.Apply(batch.Kind)
				if e != nil {
					err = e
					return
				}
				changes[change.Index] = change
			}
			ids := make([]int, 0, len(changes))
			for id := range changes {
				ids = append(ids, id)
			}
			sort.Ints(ids)
			for _, id := range ids {
				change := changes[id]
				if change.Kind == "remove" {
					records = append(records, Record{Remove: change.Key})
				} else {
					page, e := g.Page(id, change.Rev)
					if e != nil {
						err = e
						return
					}
					records = append(records, PageRecord(page))
				}
			}
		}
		f, e := os.OpenFile(input, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if e != nil {
			err = e
			return
		}
		enc := json.NewEncoder(f)
		enc.SetEscapeHTML(false)
		for _, rec := range records {
			if err = enc.Encode(rec); err != nil {
				break
			}
		}
		closeErr := f.Close()
		if err != nil {
			return
		}
		if closeErr != nil {
			err = closeErr
			return
		}
		if batch.Kind == "noop" {
			report.NoopHeadBefore, err = readBoundedFile(filepath.Join(out, "head.json"), format.MaxHeadSize)
			if err != nil {
				return
			}
		}
		op, e = runner.operation(ctx, fmt.Sprintf("%s:%d", batch.Kind, batch.Count), []string{"prepare", "--state", state, "--index-dir", out, "--records", input, "--lineage", "refcorpus"}, state, out)
		report.Operations = append(report.Operations, op)
		if e != nil {
			err = e
			return
		}
		if batch.Kind == "noop" {
			report.NoopHeadAfter, err = readBoundedFile(filepath.Join(out, "head.json"), format.MaxHeadSize)
			if err != nil {
				return
			}
		}
	}
	for _, q := range measurementQueries(g) {
		args := []string{"search", "--index-dir", out, "--profile", q.profile, "--limit", "10"}
		if o.Trace {
			args = append(args, "--trace")
		}
		if q.filter != "" {
			args = append(args, "--filter", q.filter)
		}
		args = append(args, q.text)
		cmd, b, e := runner.run(ctx, args...)
		metric := QueryMetrics{Name: q.name, Command: cmd}
		if e != nil {
			report.Queries = append(report.Queries, metric)
			err = e
			return
		}
		var result struct {
			Total   *int `json:"total"`
			Fetched *[]struct {
				Path  string `json:"path"`
				Bytes int64  `json:"stored_bytes"`
			} `json:"fetched"`
		}
		if e = json.Unmarshal(b, &result); e != nil || result.Total == nil || *result.Total < 0 {
			err = fmt.Errorf("refcorpus: invalid search result for %s", q.name)
			return
		}
		metric.Results = *result.Total
		if result.Fetched != nil {
			n := len(*result.Fetched)
			var bytes int64
			for _, f := range *result.Fetched {
				if f.Path == "" || f.Bytes < 0 {
					err = fmt.Errorf("refcorpus: invalid fetch trace")
					return
				}
				bytes += f.Bytes
			}
			metric.Requests = &n
			metric.Bytes = &bytes
		} else if o.Trace {
			err = fmt.Errorf("refcorpus: requested trace absent from query %s", q.name)
			return
		}
		report.Queries = append(report.Queries, metric)
	}
	if o.Trace {
		q := measurementQueries(g)[0]
		args := []string{"search", "--index-dir", out, "--profile", q.profile, "--limit", "1", "--trace", q.text}
		cmd, raw, e := runner.run(ctx, args...)
		if e != nil {
			err = e
			return
		}
		report.ColdExact, err = parseColdExact(cmd, raw)
		if err != nil {
			return
		}
	}
	report.Status = "passed"
	return
}

func parseColdExact(command CommandMetrics, raw []byte) (*ColdExactMetrics, error) {
	var response struct {
		Total   *int              `json:"total"`
		Results []json.RawMessage `json:"results"`
		Fetched []FetchTrace      `json:"fetched"`
		Phases  *struct {
			Open  []FetchTrace   `json:"open"`
			Query []FetchTrace   `json:"query"`
			Data  [][]FetchTrace `json:"data"`
		} `json:"fetch_phases"`
	}
	if err := json.Unmarshal(raw, &response); err != nil || response.Total == nil || *response.Total < 1 || len(response.Results) != 1 || response.Fetched == nil || response.Phases == nil || response.Phases.Open == nil || response.Phases.Query == nil || len(response.Phases.Data) != 1 || response.Phases.Data[0] == nil {
		return nil, fmt.Errorf("refcorpus: incomplete cold exact trace")
	}
	phases := response.Phases
	joined := append(append(append([]FetchTrace{}, phases.Open...), phases.Query...), phases.Data[0]...)
	if len(joined) != len(response.Fetched) {
		return nil, fmt.Errorf("refcorpus: cold trace phases do not partition fetches")
	}
	var total int64
	for i, fetch := range joined {
		if fetch.Path == "" || fetch.Bytes < 0 || total > math.MaxInt64-fetch.Bytes || fetch != response.Fetched[i] {
			return nil, fmt.Errorf("refcorpus: invalid cold trace fetch")
		}
		total += fetch.Bytes
	}
	return &ColdExactMetrics{Command: command, Total: *response.Total, Open: phases.Open, Query: phases.Query, Data: phases.Data[0]}, nil
}
