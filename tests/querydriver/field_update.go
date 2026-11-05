package querydriver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func InitialiseFieldUpdate(ctx *godog.ScenarioContext) {
	ctx.Step(`^an English edit preserves Portuguese profile roots and analyses only the changed document$`, func() error { return fieldUpdate("profile") })
	ctx.Step(`^a title edit within one profile preserves unchanged holder fingerprints and matches a complete generation$`, func() error { return fieldUpdate("title") })
	ctx.Step(`^a title-only edit preserves body term roots without installing body terms or postings$`, func() error { return fieldUpdate("body") })
	ctx.Step(`^sparse profile statistics change only the edited title length and match an independent tree$`, func() error { return fieldUpdate("stats") })
}

func fieldUpdateDocument(key, language, body, title string) (build.Document, error) {
	e, err := analysis.ExtractHTML(key, []byte(`<html lang="`+language+`"><body>`+body+`</body></html>`))
	return build.Document{SourceKey: key, URL: "/" + key, Title: title, Extraction: e}, err
}

func fieldUpdateProfile(m format.Manifest, name string) (format.Profile, error) {
	for _, p := range m.Profiles {
		if p.Name == name {
			return p, nil
		}
	}
	return format.Profile{}, fmt.Errorf("missing fixture profile %s", name)
}

func fieldUpdateHolders(ctx context.Context, p *build.Plan) ([]format.DocRecord, error) {
	c := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	rows := []format.DocRecord{}
	err := tree.Walk(ctx, p.Reader(), c, p.Pointer.Docs.Native(), nil, func(item tree.Item) (bool, error) {
		v, e := c.Value(item)
		if e != nil {
			return false, e
		}
		row := v.(format.DocRecord)
		if row.SourceKey != "a" {
			rows = append(rows, row)
		}
		return true, nil
	})
	return rows, err
}

func fieldUpdateFull(ctx context.Context, p *build.Plan, documents []build.Document) (index.GenerationResult, error) {
	keys := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	docs := []index.Document{}
	for _, doc := range documents {
		item, ok, err := tree.Lookup(ctx, p.Reader(), keys, p.Pointer.Keys.Native(), format.TextKey(doc.SourceKey))
		if err != nil {
			return index.GenerationResult{}, err
		}
		if !ok {
			return index.GenerationResult{}, fmt.Errorf("missing assigned source %s", doc.SourceKey)
		}
		v, err := keys.Value(item)
		if err != nil {
			return index.GenerationResult{}, err
		}
		holder := v.(format.KeyRow)
		if holder.DocID != uint32(len(docs)) {
			return index.GenerationResult{}, fmt.Errorf("wrong stable fixture ID %s:%d", doc.SourceKey, holder.DocID)
		}
		docs = append(docs, index.Document{ID: holder.DocID, URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction})
	}
	return index.BuildGeneration(ctx, index.GenerationOptions{Lineage: p.Manifest.Lineage, Revision: p.Manifest.Revision}, docs)
}

func fieldUpdateStats(ctx context.Context, p *build.Plan, profile format.Profile) ([]format.StatRow, format.Root, error) {
	expected := []format.StatRow{{DocDelta: 0, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 2}}}, {DocDelta: 1, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}, {DocDelta: 2, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}}
	c := tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 2}
	items := []tree.Item{}
	for _, row := range expected {
		item, err := c.Item(row)
		if err != nil {
			return nil, format.Root{}, err
		}
		items = append(items, item)
	}
	built, err := tree.Build(ctx, c, items)
	if err != nil {
		return nil, format.Root{}, err
	}
	rows := []format.StatRow{}
	err = tree.Walk(ctx, p.Reader(), c, profile.Stats, nil, func(item tree.Item) (bool, error) {
		v, e := c.Value(item)
		if e != nil {
			return false, e
		}
		rows = append(rows, v.(format.StatRow))
		return true, nil
	})
	return rows, built.Root, err
}

func fieldUpdate(mode string) error {
	ctx := context.Background()
	world := &fieldCheckpointWorld{}
	store, err := world.store()
	if err != nil {
		return err
	}
	defer os.RemoveAll(world.tmp)
	var documents []build.Document
	count := 2
	if mode == "stats" {
		count = 3
	}
	for i := 0; i < count; i++ {
		key := string(rune('a' + i))
		language, body, title := "en", "heron marsh", "heron"
		if mode == "profile" {
			body, title = "heron", "title"
			if i == 1 {
				language, body = "pt", "garça"
			}
		}
		doc, e := fieldUpdateDocument(key, language, body, title)
		if e != nil {
			return e
		}
		documents = append(documents, doc)
	}
	changes := []build.Change{}
	for i := range documents {
		changes = append(changes, build.Change{Upsert: &documents[i]})
	}
	parent, err := build.Prepare(ctx, store, build.ChangeSet{Changes: changes}, build.Options{Lineage: "field-update-" + mode})
	if err != nil {
		return err
	}
	if err = fieldCheckpointPublish(store, parent); err != nil {
		return err
	}
	o := fieldUpdateObservation{mode: mode}
	snapshot, err := store.Root(ctx)
	if err != nil {
		return err
	}
	o.beforeRoot, err = state.EncodePointer(snapshot.Pointer)
	if err != nil {
		return err
	}
	o.beforeHost, err = filterFiles(store.OutputDir())
	if err != nil {
		return err
	}
	o.beforeHolders, err = fieldUpdateHolders(ctx, parent)
	if err != nil {
		return err
	}
	beforeEN, err := fieldUpdateProfile(parent.Manifest, "en")
	if err != nil {
		return err
	}
	o.beforeBody, err = fieldTerms(beforeEN, parent.Public, "body")
	if err != nil {
		return err
	}
	if mode == "profile" {
		o.beforePT, err = fieldUpdateProfile(parent.Manifest, "pt")
		if err != nil {
			return err
		}
	}
	updated := documents[0]
	if mode == "profile" {
		updated, err = fieldUpdateDocument("a", "en", "heron marsh", "title")
		if err != nil {
			return err
		}
	} else {
		updated.Title = "heron title"
	}
	input := build.ChangeSet{Changes: []build.Change{{Upsert: &updated}}}
	o.beforeInput, err = json.Marshal(input)
	if err != nil {
		return err
	}
	candidate, err := build.Prepare(ctx, store, input, build.Options{})
	if err != nil {
		return err
	}
	o.afterInput, err = json.Marshal(input)
	if err != nil {
		return err
	}
	o.documentsAnalysed = candidate.Counters.DocumentsAnalysed
	snapshot, err = store.Root(ctx)
	if err != nil {
		return err
	}
	o.afterRoot, err = state.EncodePointer(snapshot.Pointer)
	if err != nil {
		return err
	}
	o.afterHost, err = filterFiles(store.OutputDir())
	if err != nil {
		return err
	}
	o.afterHolders, err = fieldUpdateHolders(ctx, candidate)
	if err != nil {
		return err
	}
	afterEN, err := fieldUpdateProfile(candidate.Manifest, "en")
	if err != nil {
		return err
	}
	o.afterBody, err = fieldTerms(afterEN, append(slices.Clone(parent.Public), candidate.Public...), "body")
	if err != nil {
		return err
	}
	if mode == "profile" {
		o.afterPT, err = fieldUpdateProfile(candidate.Manifest, "pt")
		if err != nil {
			return err
		}
	}
	for _, obj := range candidate.Public {
		record, e := format.DecodeRecord(obj.Stored, obj.Descriptor, format.Context{})
		if e != nil {
			return e
		}
		switch r := record.(type) {
		case *format.PostingChunk:
			if r.Field == "body" {
				o.bodyInstalls++
			}
		}
	}
	final := slices.Clone(documents)
	final[0] = updated
	full, err := fieldUpdateFull(ctx, candidate, final)
	if err != nil {
		return err
	}
	o.fullManifest, o.candidateManifest = full.ManifestObject.Descriptor, candidate.ManifestObject.Descriptor
	o.fullBytes, o.candidateBytes = full.ManifestObject.Stored, candidate.ManifestObject.Stored
	if mode == "stats" {
		o.stats = afterEN.Stats
		o.rows, o.expectedStats, err = fieldUpdateStats(ctx, candidate, afterEN)
		if err != nil {
			return err
		}
	}
	if err = publish.CheckPlan(ctx, store, candidate); err != nil {
		return err
	}
	if err = checkFieldUpdate(o); err != nil {
		return err
	}
	return nil
}
