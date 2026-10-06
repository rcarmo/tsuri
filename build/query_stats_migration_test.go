package build

import (
	"crypto/sha256"
	"encoding/hex"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"reflect"
	"testing"
)

func TestQueryStatsV3MigrationPreservesLazyColumns(t *testing.T) {
	p, _, m := columnPlan(t, state.New("stats-migration", Defaults(state.Options{DocsPerLeaf: 1, Fanout: 2})), upsert(t, "a", "en", []string{"heron"}))
	old := p.Candidate.Clone()
	old.QueryStats = nil
	m.Schema = format.HotManifestSchema
	for i := range m.Languages {
		m.Languages[i].QueryStats = nil
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	prep := validationPreparer(old)
	if _, _, _, err := checkColumns(prep, old); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := checkRoots(prep, old); err != nil {
		t.Fatal(err)
	}
	if err := checkPostings(old, func(string) bool { return true }, prep); err != nil {
		t.Fatal(err)
	}
	raw, err := format.EncodeJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	old.Manifest = format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(raw))}
	old.Head, err = format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: old.Manifest})
	if err != nil {
		t.Fatal(err)
	}
	old.Inventory = map[string]uint32{old.Manifest.Path: old.Manifest.Size}
	for path, b := range prep.encoded {
		old.Inventory[path] = uint32(len(b))
	}
	for _, d := range old.Docs {
		old.Inventory[d.Fragment.Path()] = d.Fragment.StoredSize
	}
	if _, err := CheckWithColumns(old); err != nil {
		t.Fatal(err)
	}
	before := old.Clone()
	next, _, current := columnPlan(t, old)
	if next.Unchanged || current.Schema != format.QueryManifestSchema {
		t.Fatal("migration skipped")
	}
	if !reflect.DeepEqual(old, before) || !reflect.DeepEqual(next.Candidate.QueryValues, old.QueryValues) || !reflect.DeepEqual(next.Candidate.FragmentRefs, old.FragmentRefs) || !reflect.DeepEqual(next.Candidate.Postings, old.Postings) {
		t.Fatal("migration changed owned or unaffected columns")
	}
	noop, _, _ := columnPlan(t, next.Candidate)
	if !noop.Unchanged {
		t.Fatal("repeat migration")
	}
}
