package build

import (
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"testing"
)

func TestQueryStatsEmissionAndNoop(t *testing.T) {
	st := state.New("query-stats", Defaults(state.Options{DocsPerLeaf: 2, Fanout: 2}))
	p, sink, m := columnPlan(t, st, upsert(t, "a", "en", nil))
	if m.Schema != format.QueryManifestSchema || m.Languages[0].QueryStats == nil {
		t.Fatalf("no v4 query-only metadata: %s", m.Schema)
	}
	root := *m.Languages[0].QueryStats
	var walk func(format.Descriptor)
	walk = func(d format.Descriptor) {
		if p.Candidate.Inventory[d.Path()] != d.StoredSize {
			t.Fatal("missing stats inventory")
		}
		r, err := format.DecodeRecord(d, sink[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		if dir, ok := r.(*format.Directory); ok {
			for _, e := range dir.Entries {
				walk(e.Descriptor())
			}
			return
		}
		q, ok := r.(*format.QueryStats)
		if !ok || q.Profile != "en" || len(q.Docs) != 1 {
			t.Fatalf("stats %T %+v", r, r)
		}
	}
	walk(root)
	if _, err := CheckWithColumns(p.Candidate); err != nil {
		t.Fatal(err)
	}
	next, _, _ := columnPlan(t, p.Candidate)
	if !next.Unchanged {
		t.Fatal("second identical batch rewrote stats")
	}
}
