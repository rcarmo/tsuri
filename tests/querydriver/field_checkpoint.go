package querydriver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

type fieldCheckpointWorld struct{ tmp string }

func fieldCheckpointDocument() (build.Document, error) {
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	return build.Document{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}, err
}
func (w *fieldCheckpointWorld) store() (*state.Store, error) {
	base := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(base) {
		return nil, fmt.Errorf("scoped absolute scratch required")
	}
	tmp, err := os.MkdirTemp(base, "field-checkpoint-")
	if err != nil {
		return nil, err
	}
	w.tmp = tmp
	return state.Open(filepath.Join(tmp, "private"), filepath.Join(tmp, "public"))
}
func fieldCheckpointPrepare(s *state.Store, doc build.Document) (*build.Plan, error) {
	return build.Prepare(context.Background(), s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, build.Options{Lineage: "field-checkpoint", Config: state.Config{Metadata: []string{"description"}}})
}
func fieldCheckpointPublish(s *state.Store, p *build.Plan) error {
	ctx := context.Background()
	host, err := publish.NewLocalHost(ctx, s.OutputDir(), publish.LocalHostOptions{})
	if err != nil {
		return err
	}
	receipt, pubErr := publish.Publish(ctx, s, host, p, publish.Options{Verify: publish.VerifyCandidate})
	if err = errors.Join(pubErr, host.Close()); err != nil {
		return err
	}
	if receipt == nil || !receipt.Verified || receipt.DryRun {
		return fmt.Errorf("field checkpoint publication lacks verified receipt")
	}
	return s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*receipt) })
}
func fieldCheckpointFiles(s *state.Store) (map[string][]byte, error) {
	files, err := filterFiles(s.Dir())
	if err != nil {
		return nil, err
	}
	public, err := filterFiles(s.OutputDir())
	if err != nil {
		return nil, err
	}
	both := map[string][]byte{}
	for k, v := range files {
		both["private/"+k] = v
	}
	for k, v := range public {
		both["public/"+k] = v
	}
	return both, nil
}
func fieldCheckpointSelection(p *build.Plan) error {
	if !slices.Equal(p.Pointer.Config.Metadata, []string{"description"}) || len(p.Manifest.Profiles) != 1 {
		return fmt.Errorf("A-SC029-015 lost selection")
	}
	profile := p.Manifest.Profiles[0]
	if profile.Name != "en" || profile.Documents != 1 || len(profile.Fields) != 3 {
		return fmt.Errorf("A-SC029-015 field profile %+v", profile)
	}
	for i, name := range []string{"body", "title", "meta:description"} {
		if profile.Fields[i].Name != name || profile.Fields[i].Documents != 1 || profile.Fields[i].TotalWords != 2 {
			return fmt.Errorf("A-SC029-015 field %+v", profile.Fields[i])
		}
	}
	return nil
}
func (w *fieldCheckpointWorld) checkpoint() error {
	s, err := w.store()
	if err != nil {
		return err
	}
	defer os.RemoveAll(w.tmp)
	doc, err := fieldCheckpointDocument()
	if err != nil {
		return err
	}
	baseline, err := fieldCheckpointPrepare(s, doc)
	if err != nil {
		return err
	}
	if err = fieldCheckpointPublish(s, baseline); err != nil {
		return err
	}
	committed, err := s.Root(context.Background())
	if err != nil || committed == nil {
		return fmt.Errorf("A-SC029-012 missing published baseline: %v", err)
	}
	doc.Extraction.Fields.Meta["description"] = "heron reeds"
	p, err := fieldCheckpointPrepare(s, doc)
	if err != nil {
		return err
	}
	if err = fieldCheckpointSelection(p); err != nil {
		return err
	}
	saved, err := build.SavePlan(context.Background(), s, p)
	if err != nil {
		return err
	}
	before, err := fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	reopenedStore, err := state.Open(s.Dir(), s.OutputDir())
	if err != nil {
		return err
	}
	s = reopenedStore
	persisted, err := s.ReadPlan(context.Background())
	if err != nil || !bytes.Equal(saved, persisted) {
		return fmt.Errorf("A-SC029-012 persisted plan differs: %v", err)
	}
	q, err := build.DecodePlan(context.Background(), s, persisted)
	if err != nil {
		return err
	}
	again, err := build.EncodePlan(q)
	if err != nil {
		return err
	}
	if !bytes.Equal(q.Head, p.Head) || !reflect.DeepEqual(q.Manifest, p.Manifest) {
		// Canonical encoded manifests, rather than nil/empty slice identity, define equality.
		raw, d, e := format.Encode(q.Manifest)
		if e != nil || d != p.ManifestObject.Descriptor || !bytes.Equal(raw, p.ManifestObject.Stored) || !bytes.Equal(q.Head, p.Head) {
			return fmt.Errorf("A-SC029-012 restored generation differs: %v", e)
		}
	}
	if err = publish.CheckPlan(context.Background(), s, q); err != nil {
		return fmt.Errorf("A-SC029-012 restored plan: %w", err)
	}
	for i, plan := range []*build.Plan{p, q} {
		output, e := plan.Output(context.Background(), nil)
		if e != nil {
			return e
		}
		destination := filepath.Join(w.tmp, fmt.Sprintf("export-%d", i))
		if e = output.Write(context.Background(), destination); e != nil {
			return e
		}
		files, e := indexFiles(destination)
		if e != nil {
			return e
		}
		verified, e := search.Verify(context.Background(), &defectFetcher{files: files})
		if e != nil || len(verified) != len(files) {
			return fmt.Errorf("A-SC029-012 reopened export closure: %v", e)
		}
		if i == 1 {
			original, e := indexFiles(filepath.Join(w.tmp, "export-0"))
			if e != nil {
				return e
			}
			if !reflect.DeepEqual(files, original) {
				return fmt.Errorf("A-SC029-012 export bytes differ")
			}
		}
	}
	after, err := fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	o := fieldCheckpointObservation{saved: saved, reopened: again, before: before, after: after, noPartial: true}
	// Corrupt an actual selected-field term object on disk, then restore exact bytes.
	var target tree.Object
	for _, object := range p.Public {
		if object.Descriptor.Kind == format.KindTermLeaf {
			record, e := format.DecodeRecord(object.Stored, object.Descriptor, format.Context{})
			if e != nil {
				return e
			}
			if slices.ContainsFunc(record.(*format.TermLeaf).Terms, func(t format.Term) bool { return t.Field == "meta:description" }) {
				target = object
				break
			}
		}
	}
	if target.Descriptor.Kind == 0 {
		return fmt.Errorf("A-SC029-013 selected term corruption target absent")
	}
	path := filepath.Join(s.Dir(), "objects", string(target.Descriptor.Digest)+".cbor.gz")
	for _, missing := range []bool{true, false} {
		if missing {
			err = os.Remove(path)
		} else {
			err = os.WriteFile(path, []byte("broken"), 0644)
		}
		if err != nil {
			return err
		}
		injected, e := fieldCheckpointFiles(s)
		if e != nil {
			return e
		}
		partial, e := build.DecodePlan(context.Background(), s, saved)
		o.corruptions = append(o.corruptions, state.CodeOf(e))
		o.noPartial = o.noPartial && partial == nil
		observed, e := fieldCheckpointFiles(s)
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(injected, observed) {
			return fmt.Errorf("A-SC029-013 failed decode changed store")
		}
		if err = os.WriteFile(path, target.Stored, 0644); err != nil {
			return err
		}
	}
	// These are false in-memory plans, independently reopened for each mutation.
	for _, mode := range []string{"false-words", "extra-object", "selection"} {
		bad, e := build.DecodePlan(context.Background(), s, saved)
		if e != nil {
			return e
		}
		switch mode {
		case "false-words":
			bad.Manifest.Profiles[0].Fields[2].TotalWords++
			// Keep the forged envelope internally consistent so delta verification,
			// rather than a model/bytes mismatch, rejects the false field total.
			stored, d, e := format.Encode(bad.Manifest)
			if e != nil {
				return e
			}
			previous := bad.ManifestObject.Descriptor
			bad.ManifestObject = tree.Object{Descriptor: d, Stored: stored}
			bad.Pointer.Manifest = d
			bad.Head, e = format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
			if e != nil {
				return e
			}
			bad.Pointer.HeadTag = format.Digest(fmt.Sprintf("%x", sha256.Sum256(bad.Head)))
			replaced := false
			for i := range bad.Public {
				if bad.Public[i].Descriptor == previous {
					bad.Public[i] = bad.ManifestObject
					replaced = true
				}
			}
			if !replaced {
				return fmt.Errorf("A-SC029-013 manifest mutation target missing")
			}
		case "extra-object":
			stored, d, e := format.Encode(format.Fragment{DocID: 99, URL: "/extra", Title: "", Text: "", Spans: []format.Span{}, Anchors: []format.Anchor{}, Meta: []format.Meta{}, Filters: []format.Filter{}})
			if e != nil {
				return e
			}
			bad.Public = append(bad.Public, tree.Object{Descriptor: d, Stored: stored})
		case "selection":
			bad.Pointer.Config.Metadata = []string{"other"}
			bad.Changes.Complete = true // exercise field-index agreement, not the incomplete-config guard
		}
		e = publish.CheckPlan(context.Background(), s, bad)
		o.corruptions = append(o.corruptions, state.CodeOf(e))
	}
	after, err = fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(before, after) {
		return fmt.Errorf("A-SC029-013 checking false plans changed stored bytes")
	}
	doc.Title = "changed title"
	replacement, err := fieldCheckpointPrepare(s, doc)
	if err != nil {
		return err
	}
	replacementBefore, err := fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	stale, e := build.DecodePlan(context.Background(), s, saved)
	o.stale = state.CodeOf(e)
	o.noPartial = o.noPartial && stale == nil
	replacementRaw, err := build.EncodePlan(replacement)
	if err != nil {
		return err
	}
	if bytes.Equal(replacementRaw, saved) || replacement.Pointer.Manifest == p.Pointer.Manifest {
		return fmt.Errorf("A-SC029-014 replacement did not change candidate")
	}
	if _, err = build.DecodePlan(context.Background(), s, replacementRaw); err != nil {
		return err
	}
	replacementAfter, err := fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(replacementBefore, replacementAfter) {
		return fmt.Errorf("A-SC029-014 stale/replacement decode mutated store")
	}
	current, err := s.Root(context.Background())
	if err != nil || current == nil || current.Digest != committed.Digest {
		return fmt.Errorf("A-SC029-014 preparation changed published root: %v", err)
	}
	return checkFieldCheckpoint(o)
}
func fieldCheckpointFull(s *state.Store, p *build.Plan, doc build.Document) error {
	ctx := context.Background()
	collection := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	item, present, err := tree.Lookup(ctx, s.Fetch, collection, p.Pointer.Keys.Native(), format.TextKey(doc.SourceKey))
	if err != nil || !present {
		return fmt.Errorf("A-SC029-015 missing assigned holder: %v", err)
	}
	value, err := collection.Value(item)
	if err != nil {
		return err
	}
	id := value.(format.KeyRow).DocID
	if id != 0 {
		return fmt.Errorf("A-SC029-015 stable assigned ID %d want0", id)
	}
	full, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: p.Pointer.Lineage, Revision: p.Pointer.Revision, Metadata: p.Pointer.Config.Metadata}, []index.Document{{ID: id, URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction}})
	if err != nil {
		return err
	}
	if full.ManifestObject.Descriptor != p.ManifestObject.Descriptor || !bytes.Equal(full.ManifestObject.Stored, p.ManifestObject.Stored) {
		return fmt.Errorf("A-SC029-015 stored field generation differs from complete build")
	}
	return nil
}

func (w *fieldCheckpointWorld) selection() error {
	s, err := w.store()
	if err != nil {
		return err
	}
	defer os.RemoveAll(w.tmp)
	doc, err := fieldCheckpointDocument()
	if err != nil {
		return err
	}
	p, err := fieldCheckpointPrepare(s, doc)
	if err != nil {
		return err
	}
	if err = fieldCheckpointSelection(p); err != nil {
		return err
	}
	if err = fieldCheckpointPublish(s, p); err != nil {
		return err
	}
	root, err := s.Root(context.Background())
	if err != nil || root == nil {
		return fmt.Errorf("A-SC029-015 missing committed root: %v", err)
	}
	initialFiles, err := filterFiles(s.OutputDir())
	if err != nil {
		return err
	}
	initialEngine, err := search.Open(context.Background(), &defectFetcher{files: initialFiles})
	if err != nil {
		return err
	}
	initialResponse, err := initialEngine.Query(context.Background(), search.Request{Text: "marsh", Profile: "en"})
	if err != nil || initialResponse.Total != 1 || len(initialResponse.Results) != 1 || initialResponse.Results[0].DocID != 0 {
		return fmt.Errorf("A-SC029-015 selected description not searchable: %+v %v", initialResponse, err)
	}
	before, err := fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	same, err := fieldCheckpointPrepare(s, doc)
	if err != nil {
		return err
	}
	if !same.Unchanged || same.Counters.DocumentsAnalysed != 0 || same.Counters.BytesWritten != 0 || same.Counters.PointerBytesWritten != 0 || len(same.Counters.ObjectsWritten) != 0 || !bytes.Equal(same.Head, p.Head) {
		return fmt.Errorf("A-SC029-015 no-op writes/analysis/head: %+v", same.Counters)
	}
	if err = fieldCheckpointSelection(same); err != nil {
		return err
	}
	after, err := fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(before, after) {
		return fmt.Errorf("A-SC029-015 no-op changed bytes")
	}
	doc.Title = "changed title"
	changed, err := fieldCheckpointPrepare(s, doc)
	if err != nil {
		return err
	}
	if changed.Unchanged || changed.Counters.DocumentsAnalysed != 1 || changed.Pointer.IDs.Next != root.Pointer.IDs.Next || changed.Pointer.Revision != root.Pointer.Revision+1 {
		return fmt.Errorf("A-SC029-015 changed batch identity/work")
	}
	if err = fieldCheckpointSelection(changed); err != nil {
		return err
	}
	if err = fieldCheckpointFull(s, changed, doc); err != nil {
		return err
	}
	// The committed pointer remains unchanged until verified publication and Commit.
	current, err := s.Root(context.Background())
	if err != nil || current == nil || current.Digest != root.Digest {
		return fmt.Errorf("A-SC029-015 Prepare changed committed pointer: %v", err)
	}
	if err = fieldCheckpointPublish(s, changed); err != nil {
		return err
	}
	before, err = fieldCheckpointFiles(s)
	if err != nil {
		return err
	}
	opts := build.Options{Config: state.Config{Metadata: []string{"other"}}}
	denied, err := build.Prepare(context.Background(), s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if state.CodeOf(err) != state.CodeConfigChangeRequiresComplete || denied != nil {
		return fmt.Errorf("A-SC029-015 partial selection change: %v", err)
	}
	after, e := fieldCheckpointFiles(s)
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(before, after) {
		return fmt.Errorf("A-SC029-015 rejected selection changed bytes")
	}
	full, err := build.Prepare(context.Background(), s, build.ChangeSet{Complete: true, Changes: []build.Change{{Upsert: &doc}}}, opts)
	if err != nil {
		return err
	}
	if full.Unchanged || full.Counters.DocumentsAnalysed != 1 || !slices.Equal(full.Pointer.Config.Metadata, []string{"other"}) || len(full.Manifest.Profiles) != 1 {
		return fmt.Errorf("A-SC029-015 complete selection not rebuilt")
	}
	fields := full.Manifest.Profiles[0].Fields
	if len(fields) != 3 || fields[2].Name != "meta:other" || fields[2].Documents != 0 || fields[2].TotalWords != 0 {
		return fmt.Errorf("A-SC029-015 complete selection membership %+v", fields)
	}
	if err = fieldCheckpointFull(s, full, doc); err != nil {
		return err
	}
	if err = fieldCheckpointPublish(s, full); err != nil {
		return err
	}
	public, err := filterFiles(s.OutputDir())
	if err != nil {
		return err
	}
	engine, err := search.Open(context.Background(), &defectFetcher{files: public})
	if err != nil {
		return err
	}
	response, err := engine.Query(context.Background(), search.Request{Text: "marsh", Profile: "en"})
	if err != nil || response.Total != 0 {
		return fmt.Errorf("A-SC029-015 deselected description remains searchable: %+v %v", response, err)
	}
	return nil
}
func InitialiseFieldCheckpoint(ctx *godog.ScenarioContext) {
	w := &fieldCheckpointWorld{}
	ctx.Step(`^private field checkpoints reconstruct exact roots and reject corrupted closure without changing published state$`, w.checkpoint)
	ctx.Step(`^configured field emission preserves selection across no-op and changed batches and requires complete input for a selection change$`, w.selection)
}
