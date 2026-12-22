package refcorpus

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// LayoutBudget specifies independently ratified limits for one measurement.
type LayoutBudget struct {
	Schema        string `json:"schema"`
	Status        string `json:"status"`
	Reviewer      string `json:"reviewer"`
	Date          string `json:"date"`
	CorpusDigest  string `json:"corpus_digest"`
	BinaryDigest  string `json:"binary_digest"`
	ManifestBytes int64  `json:"manifest_bytes"`
	QueryRequests int64  `json:"query_requests"`
	DataRequests  int64  `json:"data_requests"`
	EditObjects   int64  `json:"edit_objects"`
	EditBytes     int64  `json:"edit_bytes"`
}

func invalidAcceptance(message string) error { return fmt.Errorf("refcorpus acceptance: %s", message) }

func validDigest(s string) bool { return format.Digest(s).Valid() }

// ValidateR65k checks captured measurement inputs against ratified limits.
// It independently regenerates the complete corpus digest.
func ValidateR65k(ctx context.Context, report MetricsReport, budget LayoutBudget, work, binary string) error {
	digest, err := Digest(ctx, R65k())
	if err != nil {
		return err
	}
	return validateR65k(ctx, report, budget, work, binary, digest, R65k())
}

func validateR65k(ctx context.Context, report MetricsReport, budget LayoutBudget, work, binary, corpusDigest string, profile Profile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if report.Schema != "tsuri-metrics-v1" || report.Status != "passed" || report.Error != "" || !reflect.DeepEqual(report.Profile, profile) || report.OS == "" || report.Arch == "" || report.CPUs < 1 {
		return invalidAcceptance("report or full profile is invalid")
	}
	if !validDigest(corpusDigest) || report.CorpusDigest != corpusDigest || budget.CorpusDigest != corpusDigest || !validDigest(report.BinaryDigest) || budget.BinaryDigest != report.BinaryDigest {
		return invalidAcceptance("corpus or binary identity differs")
	}
	actual, err := fileDigest(binary)
	if err != nil || actual != report.BinaryDigest {
		return invalidAcceptance("binary bytes differ")
	}
	if budget.Schema != "tsuri-layout-budgets-v1" || budget.Status != "ratified" || strings.TrimSpace(budget.Reviewer) == "" {
		return invalidAcceptance("budget is not ratified")
	}
	if _, err := time.Parse("2006-01-02", budget.Date); err != nil {
		return invalidAcceptance("budget date is invalid")
	}
	if budget.ManifestBytes <= 0 || budget.ManifestBytes > 64<<10 || budget.QueryRequests <= 0 || budget.DataRequests <= 0 || budget.EditObjects <= 0 || budget.EditBytes <= 0 {
		return invalidAcceptance("budget limits are invalid")
	}
	if !filepath.IsAbs(work) || !filepath.IsAbs(binary) {
		return invalidAcceptance("work and binary paths must be absolute")
	}
	work, err = filepath.EvalSymlinks(work)
	if err != nil {
		return err
	}
	if err := validateInitialSite(ctx, filepath.Join(work, "site"), profile); err != nil {
		return err
	}
	seenLogs := map[string]bool{}
	readCommand := func(c CommandMetrics, expected []string) ([]byte, error) {
		if !reflect.DeepEqual(c.Args, expected) || c.WallMS <= 0 || math.IsNaN(c.WallMS) || math.IsInf(c.WallMS, 0) || c.UserMS < 0 || math.IsNaN(c.UserMS) || math.IsInf(c.UserMS, 0) || c.SystemMS < 0 || math.IsNaN(c.SystemMS) || math.IsInf(c.SystemMS, 0) || c.PeakRSSBytes == nil || *c.PeakRSSBytes <= 0 {
			return nil, invalidAcceptance("command or resource record differs")
		}
		read := func(path string, limit int64) ([]byte, error) {
			if !fs.ValidPath(path) || path == "." || !strings.HasPrefix(path, "logs/") || strings.Contains(path, "\\") || seenLogs[path] {
				return nil, invalidAcceptance("invalid or repeated log path")
			}
			seenLogs[path] = true
			full := filepath.Join(work, filepath.FromSlash(path))
			canonical, e := filepath.EvalSymlinks(full)
			if e != nil || canonical != full {
				return nil, invalidAcceptance("log path missing or symbolic")
			}
			return readBoundedFile(full, limit)
		}
		out, e := read(c.Stdout, 16<<20)
		if e != nil {
			return nil, e
		}
		if _, e = read(c.Stderr, 16<<20); e != nil {
			return nil, e
		}
		return out, nil
	}
	versionRaw, err := readCommand(report.VersionCommand, []string{"version"})
	if err != nil {
		return err
	}
	var version struct {
		Version string `json:"version"`
		Format  struct {
			Major uint32 `json:"major"`
			Minor uint32 `json:"minor"`
		} `json:"format"`
		Analyser string `json:"analyser"`
		Ranking  string `json:"ranking"`
	}
	var observed, recorded any
	if json.Unmarshal(versionRaw, &observed) != nil || json.Unmarshal(report.Version, &recorded) != nil || !reflect.DeepEqual(observed, recorded) || json.Unmarshal(report.Version, &version) != nil || version.Version == "" || version.Format.Major != format.Major || version.Format.Minor != format.Minor || version.Analyser != format.Analyser || version.Ranking != format.Ranking {
		return invalidAcceptance("version output differs")
	}
	if report.InitialGeneration == nil {
		return invalidAcceptance("initial generation missing")
	}
	head, err := format.DecodeHead(report.InitialGeneration.Head)
	if err != nil {
		return invalidAcceptance("initial head invalid")
	}
	if _, err = format.DecodeManifest(head.Manifest, report.InitialGeneration.Manifest); err != nil || int64(len(report.InitialGeneration.Manifest)) > budget.ManifestBytes {
		return invalidAcceptance("initial manifest invalid or over budget")
	}
	if len(report.NoopHeadBefore) == 0 || !bytes.Equal(report.NoopHeadBefore, report.NoopHeadAfter) {
		return invalidAcceptance("no-op head changed")
	}
	finalHead, err := format.DecodeHead(report.NoopHeadBefore)
	if err != nil {
		return invalidAcceptance("no-op head invalid")
	}
	actualHead, err := readBoundedFile(filepath.Join(work, "public", "head.json"), format.MaxHeadSize)
	if err != nil || !bytes.Equal(actualHead, report.NoopHeadAfter) {
		return invalidAcceptance("retained final head differs")
	}
	finalHeadTag := fmt.Sprintf("%x", sha256.Sum256(report.NoopHeadBefore))
	initialHeadTag := fmt.Sprintf("%x", sha256.Sum256(report.InitialGeneration.Head))
	lastManifest, lastHeadTag := "", ""
	state, out, site := filepath.Join(work, "state"), filepath.Join(work, "public"), filepath.Join(work, "site")
	names := []string{"initial", "body:1", "body:10", "body:100", "meta:1", "tag:1", "add:1", "remove:1", "noop:1"}
	generator, err := New(profile)
	if err != nil {
		return err
	}
	mutator, err := NewMutator(profile, profile.Seed)
	if err != nil {
		return err
	}
	if len(report.Operations) != len(names) {
		return invalidAcceptance("operation set incomplete")
	}
	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		op := report.Operations[i]
		if op.Name != name || op.AddedObjects < 0 || op.AddedBytes < 0 || op.RemovedObjects < 0 || op.RemovedBytes < 0 || op.OutputBytes <= 0 || op.StateBytes <= 0 || len(op.Commands) < 1 || len(op.Commands) > 2 {
			return invalidAcceptance("operation metrics invalid")
		}
		args := []string{"prepare", "--state", state, "--index-dir", out}
		if i == 0 {
			args = append(args, "--site", site, "--complete", "--lineage", "refcorpus", "--metadata", "description,summary")
		} else {
			input := filepath.Join(work, "inputs", fmt.Sprintf("%03d.jsonl", i-1))
			if err := validateMutationInput(ctx, input, names[i], generator, mutator); err != nil {
				return err
			}
			args = append(args, "--records", input, "--lineage", "refcorpus")
		}
		raw, e := readCommand(op.Commands[0], args)
		if e != nil {
			return e
		}
		var plan struct {
			Unchanged *bool `json:"unchanged"`
		}
		if json.Unmarshal(raw, &plan) != nil || plan.Unchanged == nil {
			return invalidAcceptance("prepare log invalid")
		}
		if *plan.Unchanged != (len(op.Commands) == 1) {
			return invalidAcceptance("publication sequence differs")
		}
		if len(op.Commands) == 2 {
			raw, e = readCommand(op.Commands[1], []string{"publish", "--state", state, "--index-dir", out})
			if e != nil {
				return e
			}
			var result struct {
				Receipt *struct {
					Verified bool   `json:"verified"`
					DryRun   bool   `json:"dry_run"`
					Manifest string `json:"manifest"`
					HeadTag  string `json:"head_tag"`
				} `json:"receipt"`
				Report *struct {
					Verified bool `json:"verified"`
				} `json:"report"`
			}
			if json.Unmarshal(raw, &result) != nil || result.Receipt == nil || !result.Receipt.Verified || result.Receipt.DryRun || result.Report == nil || !result.Report.Verified || !validDigest(result.Receipt.Manifest) || !validDigest(result.Receipt.HeadTag) {
				return invalidAcceptance("publication receipt not verified")
			}
			lastManifest, lastHeadTag = result.Receipt.Manifest, result.Receipt.HeadTag
			if i == 0 && (lastManifest != string(head.Manifest.Digest) || lastHeadTag != initialHeadTag) {
				return invalidAcceptance("initial publication identity differs")
			}
		}
		if i == 0 && (*plan.Unchanged || !op.HeadChanged) {
			return invalidAcceptance("initial publication absent")
		}
		if i == len(names)-1 && (!*plan.Unchanged || op.HeadChanged || op.AddedObjects != 0 || op.AddedBytes != 0 || op.RemovedObjects != 0 || op.RemovedBytes != 0) {
			return invalidAcceptance("no-op wrote public files")
		}
		if (name == "body:1" || name == "meta:1" || name == "tag:1") && (int64(op.AddedObjects) > budget.EditObjects || op.AddedBytes > budget.EditBytes) {
			return invalidAcceptance("one-page edit exceeds budget")
		}
	}
	if lastManifest != string(finalHead.Manifest.Digest) || lastHeadTag != finalHeadTag {
		return invalidAcceptance("final publication identity differs")
	}
	g, _ := New(profile)
	queries := measurementQueries(g)
	if len(report.Queries) != len(queries) {
		return invalidAcceptance("query set incomplete")
	}
	for i, q := range queries {
		m := report.Queries[i]
		args := []string{"search", "--index-dir", out, "--profile", q.profile, "--limit", "10", "--trace"}
		if q.filter != "" {
			args = append(args, "--filter", q.filter)
		}
		args = append(args, q.text)
		raw, e := readCommand(m.Command, args)
		if e != nil {
			return e
		}
		var result struct {
			Total   *int         `json:"total"`
			Fetched []FetchTrace `json:"fetched"`
		}
		if m.Name != q.name || json.Unmarshal(raw, &result) != nil || result.Total == nil || *result.Total != m.Results || m.Results < 0 || result.Fetched == nil || m.Requests == nil || *m.Requests != len(result.Fetched) || m.Bytes == nil {
			return invalidAcceptance("query trace missing or differs")
		}
		var size int64
		for _, f := range result.Fetched {
			if f.Path == "" || f.Bytes < 0 || size > math.MaxInt64-f.Bytes {
				return invalidAcceptance("invalid query fetch")
			}
			size += f.Bytes
		}
		if size != *m.Bytes || len(result.Fetched) < 2 || result.Fetched[0] != (FetchTrace{Path: "head.json", Bytes: int64(len(report.NoopHeadAfter))}) || result.Fetched[1] != (FetchTrace{Path: finalHead.Manifest.Path, Bytes: int64(finalHead.Manifest.Size)}) {
			return invalidAcceptance("query bytes or generation differs")
		}
	}
	if report.ColdExact == nil {
		return invalidAcceptance("cold exact trace missing")
	}
	cold := report.ColdExact
	args := []string{"search", "--index-dir", out, "--profile", "en", "--limit", "1", "--trace", queries[0].text}
	raw, err := readCommand(cold.Command, args)
	if err != nil {
		return err
	}
	parsed, err := parseColdExact(cold.Command, raw)
	if err != nil || !reflect.DeepEqual(parsed, cold) || len(cold.Open) != 2 || len(cold.Data) == 0 || cold.Open[0] != (FetchTrace{Path: "head.json", Bytes: int64(len(report.NoopHeadAfter))}) || cold.Open[1] != (FetchTrace{Path: finalHead.Manifest.Path, Bytes: int64(finalHead.Manifest.Size)}) {
		return invalidAcceptance("cold exact trace or generation differs")
	}
	if int64(len(cold.Open)+len(cold.Query)) > budget.QueryRequests || int64(len(cold.Data)) > budget.DataRequests {
		return invalidAcceptance("cold query or data exceeds budget")
	}
	return nil
}

func validateInitialSite(ctx context.Context, site string, profile Profile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	canonical, err := filepath.EvalSymlinks(site)
	if err != nil || canonical != site {
		return invalidAcceptance("initial site missing or symbolic")
	}
	generator, err := New(profile)
	if err != nil {
		return err
	}
	index := 0
	err = filepath.WalkDir(site, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return invalidAcceptance("symbolic initial site entry")
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() || index >= profile.Pages {
			return invalidAcceptance("unexpected initial site entry")
		}
		page, err := generator.Page(index, Rev{})
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(site, path)
		if err != nil || filepath.ToSlash(rel) != page.Key {
			return invalidAcceptance("initial site paths differ")
		}
		data, err := readBoundedFile(path, int64(len(page.HTML)))
		if err != nil || !bytes.Equal(data, []byte(page.HTML)) {
			return invalidAcceptance("initial site contents differ")
		}
		index++
		return nil
	})
	if err != nil {
		return err
	}
	if index != profile.Pages {
		return invalidAcceptance("initial site is incomplete")
	}
	return ctx.Err()
}

// validateMutationInput regenerates the ordered final records of a batch.
func validateMutationInput(ctx context.Context, path, name string, g *Generator, m *Mutator) error {
	batches, err := ParseBatches(name)
	if err != nil || len(batches) != 1 {
		return invalidAcceptance("invalid mutation batch")
	}
	batch := batches[0]
	changes := make(map[int]Op)
	if batch.Kind == "noop" {
		live := m.Snapshot()
		if len(live) == 0 {
			return invalidAcceptance("no live page for no-op")
		}
		changes[live[0].Index] = live[0]
	} else {
		for range batch.Count {
			if err := ctx.Err(); err != nil {
				return err
			}
			change, err := m.Apply(batch.Kind)
			if err != nil {
				return err
			}
			changes[change.Index] = change
		}
	}
	ids := make([]int, 0, len(changes))
	for id := range changes {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var expected bytes.Buffer
	enc := json.NewEncoder(&expected)
	enc.SetEscapeHTML(false)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		change := changes[id]
		var rec Record
		if change.Kind == "remove" {
			rec = Record{Remove: change.Key}
		} else {
			page, err := g.Page(id, change.Rev)
			if err != nil {
				return err
			}
			rec = PageRecord(page)
		}
		if err := enc.Encode(rec); err != nil {
			return err
		}
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return invalidAcceptance("mutation input missing or symbolic")
	}
	actual, err := readBoundedFile(path, int64(expected.Len()))
	if err != nil || !bytes.Equal(actual, expected.Bytes()) {
		return invalidAcceptance("mutation input differs from seeded batch")
	}
	return nil
}
