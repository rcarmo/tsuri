package publish

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/state"
)

func fieldPlan(t *testing.T) (*build.Plan, build.MemorySink) {
	t.Helper()
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(context.Background(), state.New("fields", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}, sink, build.WithSearchableFields([]string{"description"}))
	if err != nil {
		t.Fatal(err)
	}
	return p, sink
}

func TestFieldPublishPendingReaderRejectsBeforeWrites(t *testing.T) {
	p, sink := fieldPlan(t)
	dir := t.TempDir()
	store := state.DirStore{Dir: filepath.Join(dir, "state")}
	host := LocalHost{Dir: filepath.Join(dir, "out")}
	_, _, err := Publish(context.Background(), store, &host, p, sink, Options{})
	if CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("pending reader publish: %v", err)
	}
	if _, err := os.Stat(host.Dir); !os.IsNotExist(err) {
		t.Fatalf("v5 publication wrote output before reader ready: %v", err)
	}
}

func TestFieldPlanPublicationClosure(t *testing.T) {
	p, sink := fieldPlan(t)
	if err := CheckPlan(p, sink, nil); err != nil {
		t.Fatalf("A-SC029-016 field plan: %v", err)
	}
	for _, mode := range []string{"root", "object", "inventory"} {
		t.Run(mode, func(t *testing.T) {
			p, sink := fieldPlan(t)
			switch mode {
			case "root":
				p.Candidate.FieldTrees.Roots["en"][0].TotalWords++
			case "object":
				for path := range p.Candidate.FieldTrees.Objects {
					delete(p.Candidate.FieldTrees.Objects, path)
					break
				}
			case "inventory":
				for path := range p.Candidate.FieldTrees.Objects {
					delete(p.Candidate.Inventory, path)
					break
				}
			}
			if err := CheckPlan(p, sink, nil); CodeOf(err) != CodeInvalidPlan {
				t.Fatalf("A-SC029-017 admitted %s: %v", mode, err)
			}
		})
	}
}
