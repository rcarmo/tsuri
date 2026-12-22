package refcorpus

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// This constructed report tests admission only; it is not an execution receipt.
func syntheticAcceptance(t *testing.T) (MetricsReport, LayoutBudget, string, string, string) {
	t.Helper()
	work := t.TempDir()
	binary := filepath.Join(work, "cli")
	if err := os.WriteFile(binary, []byte("synthetic binary"), 0600); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("synthetic binary")))
	corpus := strings.Repeat("a", 64)
	stored, d, err := format.Encode(format.Manifest{Lineage: "refcorpus", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking})
	if err != nil {
		t.Fatal(err)
	}
	head, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
	if err != nil {
		t.Fatal(err)
	}
	seq := 0
	command := func(args []string, output any) CommandMetrics {
		t.Helper()
		seq++
		logs := filepath.Join(work, "logs")
		if err := os.MkdirAll(logs, 0700); err != nil {
			t.Fatal(err)
		}
		stdout, stderr := fmt.Sprintf("logs/%04d.stdout.json", seq), fmt.Sprintf("logs/%04d.stderr.log", seq)
		raw, err := json.Marshal(output)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, stdout), raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, stderr), nil, 0600); err != nil {
			t.Fatal(err)
		}
		rss := int64(1024)
		return CommandMetrics{Args: args, WallMS: 1, UserMS: 1, PeakRSSBytes: &rss, Stdout: stdout, Stderr: stderr}
	}
	state, out, site := filepath.Join(work, "state"), filepath.Join(work, "public"), filepath.Join(work, "site")
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "head.json"), head, 0600); err != nil {
		t.Fatal(err)
	}
	headTag := fmt.Sprintf("%x", sha256.Sum256(head))
	version := json.RawMessage(fmt.Sprintf(`{"version":"test","format":{"major":%d,"minor":%d},"analyser":%q,"ranking":%q}`, format.Major, format.Minor, format.Analyser, format.Ranking))
	profile := R65k()
	profile.Pages = 16
	if err := WriteSite(context.Background(), site, profile); err != nil {
		t.Fatal(err)
	}
	r := MetricsReport{Schema: "tsuri-metrics-v1", Status: "passed", Profile: profile, CorpusDigest: corpus, BinaryDigest: digest, Version: version, OS: "linux", Arch: "amd64", CPUs: 2, InitialGeneration: &GenerationEvidence{Head: head, Manifest: stored}, NoopHeadBefore: head, NoopHeadAfter: append([]byte(nil), head...)}
	r.VersionCommand = command([]string{"version"}, json.RawMessage(version))
	names := []string{"initial", "body:1", "body:10", "body:100", "meta:1", "tag:1", "add:1", "remove:1", "noop:1"}
	for i, name := range names {
		args := []string{"prepare", "--state", state, "--index-dir", out}
		if i == 0 {
			args = append(args, "--site", site, "--complete", "--lineage", "refcorpus", "--metadata", "description,summary")
		} else {
			args = append(args, "--records", filepath.Join(work, "inputs", fmt.Sprintf("%03d.jsonl", i-1)), "--lineage", "refcorpus")
		}
		noop := i == len(names)-1
		commands := []CommandMetrics{command(args, map[string]any{"unchanged": noop})}
		if !noop {
			commands = append(commands, command([]string{"publish", "--state", state, "--index-dir", out}, map[string]any{"receipt": map[string]any{"verified": true, "dry_run": false, "manifest": string(d.Digest), "head_tag": headTag}, "report": map[string]any{"verified": true}}))
		}
		op := OperationMetrics{Name: name, Commands: commands, OutputBytes: 100, StateBytes: 100, HeadChanged: !noop}
		if !noop {
			op.AddedObjects, op.AddedBytes = 1, 10
		}
		r.Operations = append(r.Operations, op)
	}
	g, _ := New(r.Profile)
	fetched := []FetchTrace{{"head.json", int64(len(head))}, {d.Path(), int64(len(stored))}, {"objects/test", 4}}
	for _, q := range measurementQueries(g) {
		args := []string{"search", "--index-dir", out, "--profile", q.profile, "--limit", "10", "--trace"}
		if q.filter != "" {
			args = append(args, "--filter", q.filter)
		}
		args = append(args, q.text)
		count, size := len(fetched), fetched[0].Bytes+fetched[1].Bytes+fetched[2].Bytes
		cmd := command(args, map[string]any{"total": 1, "fetched": fetched})
		r.Queries = append(r.Queries, QueryMetrics{Name: q.name, Command: cmd, Results: 1, Requests: &count, Bytes: &size})
	}
	open, query, data := fetched[:2], []FetchTrace{}, fetched[2:]
	coldArgs := []string{"search", "--index-dir", out, "--profile", "en", "--limit", "1", "--trace", measurementQueries(g)[0].text}
	cold := command(coldArgs, map[string]any{"total": 1, "results": []any{map[string]any{}}, "fetched": fetched, "fetch_phases": map[string]any{"open": open, "query": query, "data": [][]FetchTrace{data}}})
	r.ColdExact = &ColdExactMetrics{Command: cold, Total: 1, Open: open, Query: query, Data: data}
	b := LayoutBudget{Schema: "tsuri-layout-budgets-v1", Status: "ratified", Reviewer: "independent reviewer", Date: "2026-11-05", CorpusDigest: corpus, BinaryDigest: digest, ManifestBytes: 65536, QueryRequests: 100, DataRequests: 100, EditObjects: 100, EditBytes: 10000}
	return r, b, work, binary, corpus
}

func TestR65kRetainedInitialSite(t *testing.T) {
	profile := R65k()
	profile.Pages = 4
	root := filepath.Join(t.TempDir(), "site")
	if err := WriteSite(context.Background(), root, profile); err != nil {
		t.Fatal(err)
	}
	if err := validateInitialSite(context.Background(), root, profile); err != nil {
		t.Fatalf("valid site: %v", err)
	}
	page := filepath.Join(root, "p", "000001", "index.html")
	original, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		alter   func() error
		restore func() error
	}{
		{"missing", func() error { return os.Remove(page) }, func() error { return os.WriteFile(page, original, 0600) }},
		{"changed", func() error { return os.WriteFile(page, []byte("altered"), 0600) }, func() error { return os.WriteFile(page, original, 0600) }},
		{"extra", func() error { return os.WriteFile(filepath.Join(root, "extra.html"), []byte("extra"), 0600) }, func() error { return os.Remove(filepath.Join(root, "extra.html")) }},
		{"file symlink", func() error {
			if err := os.Remove(page); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(root, "p", "000000", "index.html"), page)
		}, func() error {
			if err := os.Remove(page); err != nil {
				return err
			}
			return os.WriteFile(page, original, 0600)
		}},
		{"directory symlink", func() error { return os.Symlink(filepath.Join(root, "p", "000000"), filepath.Join(root, "linked")) }, func() error { return os.Remove(filepath.Join(root, "linked")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.alter(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := tc.restore(); err != nil {
					t.Error(err)
				}
			})
			if err := validateInitialSite(context.Background(), root, profile); err == nil {
				t.Fatal("accepted altered site")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := validateInitialSite(ctx, root, profile); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestR65kAcceptanceRejectsMissingMutationInput(t *testing.T) {
	r, b, work, binary, digest := syntheticAcceptance(t)
	if err := validateR65k(context.Background(), r, b, work, binary, digest, r.Profile); err == nil {
		t.Fatal("accepted a report whose mutation inputs do not exist")
	}
}

// writeSyntheticInputs reproduces the measurement's JSONL output for admission tests.
// This fixture remains synthetic and is not an execution receipt.
func writeSyntheticInputs(t *testing.T, work string, profile Profile) {
	t.Helper()
	g, err := New(profile)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewMutator(profile, profile.Seed)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(work, "inputs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	batches, err := ParseBatches("body:1,body:10,body:100,meta:1,tag:1,add:1,remove:1,noop:1")
	if err != nil {
		t.Fatal(err)
	}
	for j, batch := range batches {
		changes := map[int]Op{}
		if batch.Kind == "noop" {
			live := m.Snapshot()[0]
			changes[live.Index] = live
		} else {
			for range batch.Count {
				op, err := m.Apply(batch.Kind)
				if err != nil {
					t.Fatal(err)
				}
				changes[op.Index] = op
			}
		}
		ids := make([]int, 0, len(changes))
		for id := range changes {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%03d.jsonl", j)))
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(f)
		enc.SetEscapeHTML(false)
		for _, id := range ids {
			op := changes[id]
			var rec Record
			if op.Kind == "remove" {
				rec.Remove = op.Key
			} else {
				page, err := g.Page(id, op.Rev)
				if err != nil {
					t.Fatal(err)
				}
				rec = PageRecord(page)
			}
			if err := enc.Encode(rec); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestR65kAcceptanceRejectsIncompleteEvidence(t *testing.T) {
	r, b, work, binary, digest := syntheticAcceptance(t)
	writeSyntheticInputs(t, work, r.Profile)
	if err := validateR65k(context.Background(), r, b, work, binary, digest, r.Profile); err != nil {
		t.Fatalf("complete synthetic fixture: %v", err)
	}
	sitePage := filepath.Join(work, "site", "p", "000001", "index.html")
	originalPage, err := os.ReadFile(sitePage)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sitePage, []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateR65k(context.Background(), r, b, work, binary, digest, r.Profile); err == nil {
		t.Fatal("accepted changed initial site")
	}
	if err := os.WriteFile(sitePage, originalPage, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*MetricsReport, *LayoutBudget)
	}{
		{"slice", func(r *MetricsReport, b *LayoutBudget) { r.Profile.Pages = 8192 }},
		{"missing query", func(r *MetricsReport, b *LayoutBudget) { r.Queries = r.Queries[:6] }},
		{"missing trace", func(r *MetricsReport, b *LayoutBudget) { r.Queries[0].Requests = nil }},
		{"missing cold data", func(r *MetricsReport, b *LayoutBudget) { r.ColdExact.Data = nil }},
		{"missing initial manifest", func(r *MetricsReport, b *LayoutBudget) { r.InitialGeneration.Manifest = nil }},
		{"altered no-op head", func(r *MetricsReport, b *LayoutBudget) { r.NoopHeadAfter = []byte("different") }},
		{"no-op write", func(r *MetricsReport, b *LayoutBudget) { r.Operations[8].AddedObjects = 1 }},
		{"missing resources", func(r *MetricsReport, b *LayoutBudget) { r.VersionCommand.PeakRSSBytes = nil }},
		{"binary mismatch", func(r *MetricsReport, b *LayoutBudget) { r.BinaryDigest = strings.Repeat("b", 64) }},
		{"unratified", func(r *MetricsReport, b *LayoutBudget) { b.Status = "draft" }},
		{"no reviewer", func(r *MetricsReport, b *LayoutBudget) { b.Reviewer = "" }},
		{"manifest limit", func(r *MetricsReport, b *LayoutBudget) { b.ManifestBytes = 1 }},
		{"edit limit", func(r *MetricsReport, b *LayoutBudget) { b.EditBytes = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyRaw, _ := json.Marshal(r)
			var copyReport MetricsReport
			_ = json.Unmarshal(copyRaw, &copyReport)
			copyBudget := b
			tc.mutate(&copyReport, &copyBudget)
			if err := validateR65k(context.Background(), copyReport, copyBudget, work, binary, digest, r.Profile); err == nil {
				t.Fatal("accepted incomplete or mismatched evidence")
			}
		})
	}
	input := filepath.Join(work, "inputs", "001.jsonl")
	original, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func() error
	}{
		{"missing", func() error { return os.Remove(input) }},
		{"modified", func() error { return os.WriteFile(input, append([]byte(nil), original[:len(original)-1]...), 0600) }},
		{"symlink", func() error {
			if err := os.Remove(input); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(work, "inputs", "000.jsonl"), input)
		}},
	} {
		t.Run("input "+tc.name, func(t *testing.T) {
			if err := tc.change(); err != nil {
				t.Fatal(err)
			}
			if err := validateR65k(context.Background(), r, b, work, binary, digest, r.Profile); err == nil {
				t.Fatal("accepted missing or altered mutation input")
			}
			if err := os.Remove(input); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := os.WriteFile(input, original, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := os.WriteFile(filepath.Join(work, r.Queries[0].Command.Stdout), []byte(`{"total":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateR65k(context.Background(), r, b, work, binary, digest, r.Profile); err == nil {
		t.Fatal("accepted changed query log")
	}
}
