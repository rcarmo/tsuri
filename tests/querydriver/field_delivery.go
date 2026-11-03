package querydriver

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

func InitialiseFieldDelivery(ctx *godog.ScenarioContext) {
	ctx.Step(`^candidate field pages preserve exact totals and all-match facets with owned selected local locations and no eager page reads$`, fieldDeliveryPage)
	ctx.Step(`^a disposable host publishes, commits and verifies the exact public field closure with lazy title and metadata results$`, fieldDeliveryHost)
}

func fieldDeliveryPage() error {
	ctx := context.Background()
	docs := []index.Document{}
	for i, name := range []string{"a", "b", "c"} {
		e, err := analysis.ExtractHTML(name, []byte(`<html lang="en"><body data-tsuri-filter="tag:bird">heron marsh</body></html>`))
		if err != nil {
			return err
		}
		docs = append(docs, index.Document{ID: uint32(i), URL: "/" + name, Title: "heron title", Extraction: e})
	}
	g, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "field-page", Revision: 1}, docs)
	if err != nil {
		return err
	}
	files, err := filterGenerationFiles(g)
	if err != nil {
		return err
	}
	// Traverse values independently to identify forbidden eager page reads.
	routes := &compactWorld{manifest: g.Manifest, files: files}
	pagePaths := map[string]bool{}
	for _, doc := range docs {
		paths, row, e := routes.valuesRoute(doc.ID)
		if e != nil {
			return e
		}
		for _, p := range paths {
			pagePaths[p] = true
		}
		pagePaths[row.Fragment.Path()] = true
	}
	fetcher := &fixtureFetcher{files: files}
	engine, err := search.OpenWith(ctx, fetcher, search.Options{CacheBytes: -1})
	if err != nil {
		return err
	}
	fetcher.calls = nil
	request := search.Request{Text: "heron", Profile: "en", Facets: true, Page: &search.Page{Offset: 1, Limit: 1}}
	var o fieldPageObservation
	o.page, err = engine.Query(ctx, request)
	if err != nil {
		return err
	}
	if len(o.page.Results) != 1 {
		return fmt.Errorf("A-SC029-030 missing page result")
	}
	result := &o.page.Results[0]
	if !checkFieldDeliveryResult(*result, 1, false) {
		return fmt.Errorf("A-SC029-030 wrong selected field coordinates: %+v", *result)
	}
	o.referenceBefore = result.Reference()
	changed := result.Reference()
	changed.Positions[0] = 99
	changed.Weights[0] = 99
	for i := range changed.Locations {
		changed.Locations[i].Positions[0] = 99
		changed.Locations[i].Weights[0] = 99
	}
	o.resultAfter = result.Reference()
	// Mutating result storage must not alter an earlier independently owned reference.
	result.Positions[0] = 88
	result.Weights[0] = 88
	for i := range result.Locations {
		result.Locations[i].Positions[0] = 88
		result.Locations[i].Weights[0] = 88
	}
	o.referenceAfter = o.referenceBefore
	restore := o.resultAfter
	result.Positions = slices.Clone(restore.Positions)
	result.Weights = slices.Clone(restore.Weights)
	result.Locations = restore.Locations
	o.repeated, err = engine.Query(ctx, request)
	if err != nil {
		return err
	}
	request.Page = &search.Page{Offset: 10, Limit: 1}
	o.beyond, err = engine.Query(ctx, request)
	if err != nil {
		return err
	}
	for _, path := range fetcher.calls {
		if pagePaths[path] {
			o.pageReads = append(o.pageReads, path)
		}
	}
	o.expectedClosure, _, err = indexClosure(files, g.ManifestObject.Descriptor)
	if err != nil {
		return err
	}
	o.verifiedClosure, err = search.Verify(ctx, &fixtureFetcher{files: files})
	if err != nil {
		return err
	}
	slices.Sort(o.verifiedClosure)
	return checkFieldPage(o)
}

func fieldDeliveryHost() error {
	ctx := context.Background()
	world := &fieldCheckpointWorld{}
	store, err := world.store()
	if err != nil {
		return err
	}
	defer os.RemoveAll(world.tmp)
	document, err := fieldCheckpointDocument()
	if err != nil {
		return err
	}
	plan, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &document}}}, build.Options{Lineage: "field-host", Config: state.Config{Metadata: []string{"description"}}})
	if err != nil {
		return err
	}
	o := fieldHostObservation{expected: map[string][]byte{"head.json": slices.Clone(plan.Head)}}
	for _, obj := range plan.Public {
		o.expected[obj.Descriptor.Path()] = slices.Clone(obj.Stored)
	}
	o.expectedClosure, _, err = indexClosure(o.expected, plan.ManifestObject.Descriptor)
	if err != nil {
		return err
	}
	if len(o.expected) != len(o.expectedClosure) {
		return fmt.Errorf("A-SC029-040 preparation includes unreachable objects")
	}
	host, err := publish.NewLocalHost(ctx, store.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		return err
	}
	defer host.Close()
	receipt, err := publish.Publish(ctx, store, host, plan, publish.Options{Verify: publish.VerifyCandidate})
	if err != nil {
		return err
	}
	if receipt == nil {
		return fmt.Errorf("A-SC029-040 missing receipt")
	}
	o.verified, o.dryRun = receipt.Verified, receipt.DryRun
	if !o.verified || o.dryRun {
		return checkFieldHost(o)
	}
	if err = store.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) }); err != nil {
		return err
	}
	reopened, err := state.Open(store.Dir(), store.OutputDir())
	if err != nil {
		return err
	}
	root, err := reopened.Root(ctx)
	if err != nil {
		return err
	}
	journal, err := reopened.Journal(ctx)
	if err != nil {
		return err
	}
	o.committed = root != nil && root.Pointer.Manifest == plan.ManifestObject.Descriptor && journal == nil
	o.public, err = filterFiles(store.OutputDir())
	if err != nil {
		return err
	}
	o.verifiedClosure, err = search.Verify(ctx, &fixtureFetcher{files: o.public})
	if err != nil {
		return err
	}
	slices.Sort(o.verifiedClosure)
	engine, err := search.Open(ctx, &fixtureFetcher{files: o.public})
	if err != nil {
		return err
	}
	o.response, err = engine.Query(ctx, search.Request{Text: "heron", Profile: "en"})
	if err != nil {
		return err
	}
	if len(o.response.Results) != 1 {
		return fmt.Errorf("A-SC029-040 missing compact field result")
	}
	var fragment *format.Fragment
	o.resolved, fragment, err = engine.Data(ctx, o.response.Results[0].Reference())
	if err != nil {
		return err
	}
	if fragment == nil || !reflect.DeepEqual(fragment.Meta, []format.Meta{{Key: "description", Value: "heron marsh"}}) {
		return fmt.Errorf("A-SC029-040 lazy fragment metadata differs")
	}
	return checkFieldHost(o)
}
