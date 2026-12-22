package refcorpus

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// TestMetricsCLIHelper runs as a child process, allowing the harness to be
// tested without importing or building the indexing implementation.
func TestMetricsCLIHelper(t *testing.T) {
	if os.Getenv("TSURI_METRICS_HELPER") != "1" {
		return
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 2 {
		os.Exit(2)
	}
	args = args[1:]
	flag := func(key string) string {
		for i := range args {
			if args[i] == key && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	switch args[0] {
	case "version":
		fmt.Println(`{"version":"synthetic"}`)
	case "prepare":
		state := flag("--state")
		os.MkdirAll(state, 0755)
		// Initial generation is A, a body edit is B, and reapplying the same
		// records file for the no-op must leave B unchanged.
		generation := "A"
		if path := flag("--records"); path != "" {
			b, _ := os.ReadFile(path)
			if strings.Contains(string(b), `"upsert"`) {
				generation = "B"
			}
		}
		os.WriteFile(filepath.Join(state, "candidate"), []byte(generation), 0644)
		previous, _ := os.ReadFile(filepath.Join(state, "current"))
		json.NewEncoder(os.Stdout).Encode(map[string]bool{"unchanged": string(previous) == generation})
	case "publish":
		state, out := flag("--state"), flag("--index-dir")
		b, _ := os.ReadFile(filepath.Join(state, "candidate"))
		os.MkdirAll(filepath.Join(out, "objects"), 0755)
		os.WriteFile(filepath.Join(out, "objects", string(b)), []byte("object-"+string(b)), 0644)
		manifest, d, err := format.Encode(format.Manifest{Lineage: "synthetic", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking})
		if err != nil {
			os.Exit(3)
		}
		head, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
		if err != nil {
			os.Exit(3)
		}
		os.MkdirAll(filepath.Join(out, "manifests"), 0755)
		os.WriteFile(filepath.Join(out, filepath.FromSlash(d.Path())), manifest, 0644)
		// The synthetic generation marker preserves an observable head change.
		if string(b) == "B" {
			head = append(head, '\n')
		}
		if os.Getenv("TSURI_METRICS_CORRUPT_HEAD") == "1" && string(b) == "A" {
			head = []byte("not a canonical head")
		}
		os.WriteFile(filepath.Join(out, "head.json"), head, 0644)
		os.WriteFile(filepath.Join(state, "current"), b, 0644)
		fmt.Println(`{}`)
	case "search":
		if flag("--trace") == "fail" {
			os.Exit(9)
		}
		if strings.Contains(strings.Join(args, " "), "--trace") && flag("--limit") == "1" {
			switch os.Getenv("TSURI_METRICS_COLD_MODE") {
			case "missing":
				fmt.Println(`{"total":1,"results":[{}],"fetched":[{"path":"head.json","stored_bytes":1}]}`)
			case "mismatch":
				fmt.Println(`{"total":1,"results":[{}],"fetched":[{"path":"head.json","stored_bytes":1}],"fetch_phases":{"open":[],"query":[],"data":[[]]}}`)
			case "no-result":
				fmt.Println(`{"total":0,"results":[],"fetched":[{"path":"head.json","stored_bytes":1}],"fetch_phases":{"open":[{"path":"head.json","stored_bytes":1}],"query":[],"data":[]}}`)
			default:
				fmt.Println(`{"total":1,"results":[{}],"fetched":[{"path":"head.json","stored_bytes":1},{"path":"objects/B","stored_bytes":8}],"fetch_phases":{"open":[{"path":"head.json","stored_bytes":1}],"query":[],"data":[[{"path":"objects/B","stored_bytes":8}]]}}`)
			}
		} else if strings.Contains(strings.Join(args, " "), "--trace") {
			fmt.Println(`{"total":2,"fetched":[{"path":"head.json","stored_bytes":1},{"path":"objects/B","stored_bytes":8}]}`)
		} else {
			fmt.Println(`{"total":2}`)
		}
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

func helperMeasure(t *testing.T, trace bool) (MetricsReport, error) {
	t.Helper()
	t.Setenv("TSURI_METRICS_HELPER", "1")
	binary, _ := os.Executable()
	p := R65k()
	p.Pages = 4
	return Measure(context.Background(), MeasureOptions{Binary: binary, Arguments: []string{"-test.run=^TestMetricsCLIHelper$", "--"}, Work: filepath.Join(t.TempDir(), "work"), Profile: p, Batches: []Batch{{"body", 1}, {"noop", 1}}, Trace: trace})
}
func TestMeasureOutputChangesAndMissingTraces(t *testing.T) {
	r, err := helperMeasure(t, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Schema != "tsuri-metrics-v1" || r.Status != "passed" || len(r.Operations) != 3 || len(r.Queries) < 6 {
		t.Fatalf("incomplete report: %+v", r)
	}
	if err := measureOutputBindings(r); err != nil {
		t.Fatal(err)
	}
	initial, edit, noop := r.Operations[0], r.Operations[1], r.Operations[2]
	if initial.AddedObjects != 2 || initial.AddedBytes <= 8 || !initial.HeadChanged || edit.AddedObjects != 1 || edit.AddedBytes != 8 || !edit.HeadChanged || noop.HeadChanged || noop.AddedObjects != 0 || noop.AddedBytes != 0 {
		t.Fatalf("wrong deltas: %+v", r.Operations)
	}
	for i, op := range r.Operations {
		expected := 2
		if i == 2 {
			expected = 1
		}
		if len(op.Commands) != expected || op.StateBytes == 0 || op.OutputBytes == 0 {
			t.Fatalf("incomplete metrics: %+v", op)
		}
		for _, cmd := range op.Commands {
			if cmd.WallMS <= 0 {
				t.Fatal("no command timing")
			}
		}
	}
	for _, q := range r.Queries {
		if q.Requests != nil || q.Bytes != nil || q.Results != 2 {
			t.Fatalf("wrong untraced query: %+v", q)
		}
	}
	b, err := json.Marshal(r)
	if err != nil || !strings.Contains(string(b), `"requests":null`) {
		t.Fatalf("missing JSON null: %s %v", b, err)
	}
}
func measureOutputBindings(report MetricsReport) error {
	flag := func(args []string) string {
		for i, arg := range args {
			if arg == "--index-dir" && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	if len(report.Operations) == 0 || len(report.Operations[0].Commands) < 2 {
		return fmt.Errorf("missing initial prepare/publication pair")
	}
	output := flag(report.Operations[0].Commands[1].Args)
	if output == "" {
		return fmt.Errorf("publication names no output")
	}
	for _, op := range report.Operations {
		if len(op.Commands) == 0 {
			return fmt.Errorf("operation has no preparation")
		}
		for _, command := range op.Commands {
			if flag(command.Args) != output {
				return fmt.Errorf("operation %s is not bound to its public output", op.Name)
			}
		}
	}
	return nil
}

func TestMeasureExplicitTraces(t *testing.T) {
	r, err := helperMeasure(t, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range r.Queries {
		if q.Requests == nil || *q.Requests != 2 || q.Bytes == nil || *q.Bytes != 9 {
			t.Fatalf("wrong trace: %+v", q)
		}
	}
}
func TestMeasureColdExactTrace(t *testing.T) {
	r, err := helperMeasure(t, true)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Cold *struct {
			Command CommandMetrics       `json:"command"`
			Open    []fetchedPathForTest `json:"open"`
			Query   []fetchedPathForTest `json:"query"`
			Data    []fetchedPathForTest `json:"data"`
		} `json:"cold_exact"`
	}
	if err := json.Unmarshal(encoded, &report); err != nil {
		t.Fatal(err)
	}
	if report.Cold == nil || report.Cold.Open == nil || report.Cold.Query == nil || len(report.Cold.Open) != 1 || len(report.Cold.Data) != 1 || report.Cold.Command.Stdout == "" {
		t.Fatalf("missing cold phase evidence: %s", encoded)
	}
	for _, mode := range []string{"missing", "mismatch", "no-result"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("TSURI_METRICS_COLD_MODE", mode)
			report, err := helperMeasure(t, true)
			if err == nil || report.Status != "failed" {
				t.Fatalf("accepted invalid cold trace %s: %+v, %v", mode, report, err)
			}
		})
	}
}

type fetchedPathForTest struct {
	Path  string `json:"path"`
	Bytes int64  `json:"stored_bytes"`
}

func TestMeasureRetainsGenerationEvidence(t *testing.T) {
	r, err := helperMeasure(t, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		Initial struct {
			Head     []byte `json:"head"`
			Manifest []byte `json:"manifest"`
		} `json:"initial_generation"`
		Before []byte `json:"noop_head_before"`
		After  []byte `json:"noop_head_after"`
	}
	if err := json.Unmarshal(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	if len(evidence.Initial.Head) == 0 || len(evidence.Initial.Manifest) == 0 || len(evidence.Before) == 0 || string(evidence.Before) != string(evidence.After) {
		t.Fatalf("missing retained generation bytes: %s", raw)
	}
	head, err := format.DecodeHead(evidence.Initial.Head)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := format.DecodeManifest(head.Manifest, evidence.Initial.Manifest); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(evidence.Initial.Manifest)
	if fmt.Sprintf("%x", sum) != string(head.Manifest.Digest) {
		t.Fatal("manifest identity differs")
	}
}

func TestMeasureTracedRequiresValidInitialGeneration(t *testing.T) {
	t.Setenv("TSURI_METRICS_CORRUPT_HEAD", "1")
	r, err := helperMeasure(t, true)
	if err == nil || r.Status != "failed" {
		t.Fatalf("accepted invalid initial generation: %+v, %v", r, err)
	}
}

func TestMeasureRecordsVersionCommand(t *testing.T) {
	r, err := helperMeasure(t, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		VersionCommand CommandMetrics `json:"version_command"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.VersionCommand.Stdout == "" || got.VersionCommand.Stderr == "" || got.VersionCommand.WallMS <= 0 {
		t.Fatalf("missing version command resources: %s", b)
	}
}

func TestParseBatchesRejectsInvalidInput(t *testing.T) {
	for _, s := range []string{"", "oops:1", "body:0", "body:-1", "body:100001", "body:x", "noop:2", "body:1,"} {
		if _, err := ParseBatches(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}
func TestMeasureRejectsNonEmptyWorkAndCancellation(t *testing.T) {
	p := R65k()
	p.Pages = 1
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "keep"), []byte("keep"), 0644)
	if _, err := Measure(context.Background(), MeasureOptions{Work: dir, Profile: p}); err == nil {
		t.Fatal("accepted occupied work directory")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Measure(ctx, MeasureOptions{Work: filepath.Join(t.TempDir(), "work"), Profile: p}); err == nil {
		t.Fatal("ignored cancellation")
	}
}
