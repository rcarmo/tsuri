package build

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func TestPublicFieldsEmissionMigration(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	changes := []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}
	old, err := Prepare(ctx, state.New("fields", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(ctx, old.Candidate, nil, sink, WithSearchableFields([]string{"description"}))
	if err != nil {
		t.Fatalf("A-SC029-015 public fields: %v", err)
	}
	if p.Unchanged || p.Revision != old.Revision+1 || !reflect.DeepEqual(p.Candidate.QueryValues, old.Candidate.QueryValues) || !reflect.DeepEqual(p.Candidate.FragmentRefs, old.Candidate.FragmentRefs) {
		t.Fatal("field migration changed lazy columns or failed revision")
	}
	m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	if m.Schema != format.FieldManifestSchema || len(m.Languages[0].Fields) != 3 || m.Languages[0].Postings != (format.Descriptor{}) {
		t.Fatalf("v5 roots: %+v", m)
	}
	for path, size := range p.Candidate.FieldTrees.Objects {
		if p.Candidate.Inventory[path] != size {
			t.Fatalf("field closure missing %s", path)
		}
	}
	if _, err := CheckWithColumns(p.Candidate); err != nil {
		t.Fatal(err)
	}
	same, err := Prepare(ctx, p.Candidate, nil, sink)
	if err != nil || !same.Unchanged {
		t.Fatalf("persistent field no-op: %+v %v", same, err)
	}
	changed, err := Prepare(ctx, p.Candidate, []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "new title", Extraction: e}}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := format.DecodeManifest(changed.Manifest, sink[changed.Manifest.Path])
	if err != nil || cm.Schema != format.FieldManifestSchema {
		t.Fatalf("changed field generation: %+v %v", cm, err)
	}
	if _, err := CheckWithColumns(changed.Candidate); err != nil {
		t.Fatal(err)
	}
}
