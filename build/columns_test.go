package build

import (
	"context"
	"math"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func columnPlan(t *testing.T, st *state.State, changes ...Change) (*Plan, MemorySink, *format.Manifest) {
	t.Helper()
	sink := MemorySink{}
	p, err := Prepare(context.Background(), st, changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	if p.Unchanged {
		return p, sink, nil
	}
	m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	return p, sink, m
}

func TestColumnsSparseAndTermless(t *testing.T) {
	st := state.New("columns", Defaults(state.Options{DocsPerLeaf: 2, Fanout: 2}))
	st.NextID = math.MaxUint32
	c := upsert(t, "last", "en", nil)
	p, sink, m := columnPlan(t, st, c)
	if m.Schema != format.ColumnManifestSchema || m.Documents != (format.Descriptor{}) {
		t.Fatalf("want v2 with zero documents root, got %s / %+v", m.Schema, m.Documents)
	}
	if len(m.Languages) != 1 || m.Languages[0].Postings != (format.Descriptor{}) {
		t.Fatal("termless profile lost or has postings")
	}
	l := m.Languages[0]
	if l.QueryValues == nil || l.FragmentRefs == nil {
		t.Fatal("missing columns")
	}
	var walk func(format.Descriptor)
	walk = func(d format.Descriptor) {
		t.Helper()
		if p.Candidate.Inventory[d.Path()] != d.StoredSize {
			t.Fatalf("missing inventory %s", d.Path())
		}
		r, err := format.DecodeRecord(d, sink[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		if dir, ok := r.(*format.Directory); ok {
			for _, e := range dir.Entries {
				walk(e.Descriptor())
			}
		}
		if q, ok := r.(*format.QueryValues); ok {
			if ids := format.ColumnIDs(q.Docs); len(ids) != 1 || ids[0] != math.MaxUint32 {
				t.Fatalf("IDs %v", ids)
			}
		}
	}
	walk(*l.QueryValues)
	walk(*l.FragmentRefs)
}
