package build_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

func htmlDoc(t *testing.T, key, url, lang, title, body, section string) build.Document {
	t.Helper()
	raw := fmt.Sprintf(`<!doctype html><html lang="%s"><head><title>%s</title></head><body><main><h1>%s</h1><p>%s</p></main><div hidden><span data-tsuri-meta="description:%s"></span><span data-tsuri-filter="section:%s"></span><span data-tsuri-sort="title:%s"></span></div></body></html>`,
		lang, title, title, body, title+" description", section, title)
	ex, err := analysis.ExtractHTML(key, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return build.Document{SourceKey: key, URL: url, Extraction: ex}
}

type fsFetcher string

func (dir fsFetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(string(dir), filepath.FromSlash(p)))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("exceeds limit")
	}
	return raw, nil
}

func TestSingleWriterCleanLeafReuseAndDeepEquivalence(t *testing.T) {
	oldBounds := tree.DefaultBounds
	tree.DefaultBounds = tree.Bounds{Target: 2048, Min: 512, Max: 8192}
	defer func() { tree.DefaultBounds = oldBounds }()

	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "index"))
	if err != nil {
		t.Fatal(err)
	}
	opts := build.Options{
		IndexDir: store.IndexDir(),
		Lineage:  "single-writer-test",
		Config:   state.Config{FormatMinor: format.Minor, Metadata: []string{"description"}},
	}

	var initialChanges []build.Change
	for i := range 40 {
		lang := "en"
		if i%4 == 3 {
			lang = "pt"
		}
		d := htmlDoc(t,
			fmt.Sprintf("p/%03d.html", i),
			fmt.Sprintf("/p/%03d/", i),
			lang,
			fmt.Sprintf("Article %03d", i),
			fmt.Sprintf("unique_%03d shared_corpus_term word_%03d extra padding text for chunking %d", i, i%7, i*17),
			fmt.Sprintf("sec-%d", i%3),
		)
		initialChanges = append(initialChanges, build.Change{Upsert: &d})
	}

	plan1, err := build.Prepare(ctx, store, build.ChangeSet{Changes: initialChanges, Complete: true}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if plan1.Counters.DocumentsAnalysed != 40 {
		t.Fatalf("initial analysed = %d, want 40", plan1.Counters.DocumentsAnalysed)
	}
	if _, err := publish.Publish(ctx, store, plan1, publish.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := build.VerifyDeep(ctx, store); err != nil {
		t.Fatalf("VerifyDeep after initial: %v", err)
	}

	// No-op sparse update: zero documents analysed, Unchanged == true.
	unchangedDoc := *initialChanges[5].Upsert
	noopPlan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &unchangedDoc}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !noopPlan.Unchanged || noopPlan.Counters.DocumentsAnalysed != 0 {
		t.Fatalf("expected unchanged plan with 0 analyses, got unchanged=%v analysed=%d", noopPlan.Unchanged, noopPlan.Counters.DocumentsAnalysed)
	}

	// Edit 1 page, remove 1 page, add 1 page.
	edited := htmlDoc(t, "p/010.html", "/p/010/", "en", "Article 010 Updated", "kingfisher heron replacement_010 shared_corpus_term", "sec-1")
	added := htmlDoc(t, "p/040.html", "/p/040/", "en", "Article 040 Added", "osprey falcon added_040 shared_corpus_term", "sec-2")
	plan2, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{
		{Upsert: &unchangedDoc}, // unchanged in same batch: must be skipped!
		{Upsert: &edited},
		{Remove: "p/002.html"},
		{Upsert: &added},
	}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Counters.DocumentsAnalysed != 2 {
		t.Fatalf("incremental analysed = %d, want 2 (edited + added only)", plan2.Counters.DocumentsAnalysed)
	}
	if _, err := publish.Publish(ctx, store, plan2, publish.Options{}); err != nil {
		t.Fatal(err)
	}

	// VerifyDeep rebuilds every tree from scratch with clean-leaf reuse disabled
	// and checks byte-for-byte Manifest and object digest equality!
	if err := build.VerifyDeep(ctx, store); err != nil {
		t.Fatalf("VerifyDeep after incremental update: %v", err)
	}
	if _, err := search.Verify(ctx, fsFetcher(store.IndexDir())); err != nil {
		t.Fatalf("search.Verify failed: %v", err)
	}

	eng, err := search.Open(ctx, fsFetcher(store.IndexDir()))
	if err != nil {
		t.Fatal(err)
	}
	// Removed document's unique term must return 0 hits.
	resGone, err := eng.Query(ctx, search.Request{Text: "unique_002", Profile: "en"})
	if err != nil || resGone.Total != 0 {
		t.Fatalf("removed document still matched: %+v %v", resGone, err)
	}
	// Edited and added terms must match.
	resNew, err := eng.Query(ctx, search.Request{Text: "kingfisher", Profile: "en"})
	if err != nil || resNew.Total != 1 {
		t.Fatalf("edited term hits = %+v %v, want 1", resNew, err)
	}
	resAdded, err := eng.Query(ctx, search.Request{Text: "osprey", Profile: "en"})
	if err != nil || resAdded.Total != 1 {
		t.Fatalf("added term hits = %+v %v, want 1", resAdded, err)
	}
}

func TestDryRunAndConfigChangeValidation(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "state"), filepath.Join(base, "index"))
	if err != nil {
		t.Fatal(err)
	}
	doc := htmlDoc(t, "a.html", "/a/", "en", "Alpha", "alpha body", "notes")
	opts := build.Options{
		IndexDir: store.IndexDir(),
		Lineage:  "dry-test",
		Config:   state.Config{FormatMinor: format.Minor},
	}

	// DryRun on empty store leaves root nil.
	dryOpts := opts
	dryOpts.DryRun = true
	dryPlan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}, Complete: true}, dryOpts)
	if err != nil || !dryPlan.DryRun {
		t.Fatalf("DryRun failed: %v", err)
	}
	if snap, _ := store.Root(ctx); snap != nil {
		t.Fatal("DryRun mutated published root")
	}

	// Real initial publish
	plan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}, Complete: true}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publish.Publish(ctx, store, plan, publish.Options{}); err != nil {
		t.Fatal(err)
	}

	// Config change without Complete: true must fail with CodeConfigChangeRequiresComplete.
	changedCfg := opts
	changedCfg.Config.Metadata = []string{"description"}
	if _, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, changedCfg); state.CodeOf(err) != state.CodeConfigChangeRequiresComplete {
		t.Fatalf("expected CodeConfigChangeRequiresComplete, got %v", err)
	}
	// With Complete: true, config change succeeds.
	planCfg, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}, Complete: true}, changedCfg)
	if err != nil {
		t.Fatalf("complete config change failed: %v", err)
	}
	if _, err := publish.Publish(ctx, store, planCfg, publish.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := build.VerifyDeep(ctx, store); err != nil {
		t.Fatal(err)
	}
}
