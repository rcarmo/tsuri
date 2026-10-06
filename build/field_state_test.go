package build

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func fieldStateFixture(t *testing.T) *state.State {
	t.Helper()
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(context.Background(), state.New("fields", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}, MemorySink{})
	if err != nil {
		t.Fatal(err)
	}
	st, _, err := PrepareFieldTrees(p.Candidate, []string{"description"})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestFieldStateFaults(t *testing.T) {
	for _, mode := range []string{"layout", "selection", "missing-object", "extra-object", "size", "false-words", "false-count", "missing-root", "missing-stats", "malformed-path"} {
		t.Run(mode, func(t *testing.T) {
			st := fieldStateFixture(t)
			f := st.FieldTrees
			switch mode {
			case "layout":
				f.Layout = "unknown"
			case "selection":
				f.Metadata = []string{"other"}
			case "missing-object":
				for path := range f.Objects {
					delete(f.Objects, path)
					break
				}
			case "extra-object":
				f.Objects["objects/"+strings.Repeat("a", 64)+".cbor.gz"] = 1
			case "size":
				for path := range f.Objects {
					f.Objects[path]++
					break
				}
			case "false-words":
				f.Roots["en"][0].TotalWords++
			case "false-count":
				f.Roots["en"][0].Documents++
			case "missing-root":
				f.Roots["en"] = f.Roots["en"][1:]
			case "missing-stats":
				f.Roots["en"][0].QueryStats = format.Descriptor{}
			case "malformed-path":
				f.Objects["objects/../bad.cbor.gz"] = 1
			}
			before, _ := json.Marshal(st)
			files, err := CheckFieldTrees(st)
			if err == nil || files != nil {
				t.Fatalf("A-SC029-013 accepted fault %s", mode)
			}
			after, _ := json.Marshal(st)
			if string(before) != string(after) {
				t.Fatal("fault validation mutated state")
			}
		})
	}
}

func TestFieldStateInvalidatedByChangedBuild(t *testing.T) {
	st := fieldStateFixture(t)
	original, _ := json.Marshal(st)
	p, err := Prepare(context.Background(), st, nil, MemorySink{})
	if err != nil || !p.Unchanged {
		t.Fatalf("no-op checkpoint: %+v %v", p, err)
	}
	doc := st.Docs[st.IDs["a"]]
	p, err = Prepare(context.Background(), st, []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "changed title", Extraction: doc.Extraction}}}, MemorySink{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Candidate.FieldTrees != nil {
		t.Fatal("A-SC029-014 changed v4 build retained stale field checkpoint")
	}
	after, _ := json.Marshal(st)
	if string(original) != string(after) {
		t.Fatal("changed build mutated original")
	}
}

func TestFieldStatePreparePreservesSource(t *testing.T) {
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(context.Background(), state.New("fields", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}, MemorySink{})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(p.Candidate)
	got, files, err := PrepareFieldTrees(p.Candidate, []string{"description"})
	if err != nil || got == nil || len(files) == 0 {
		t.Fatalf("A-SC029-012 field state: %+v %v", got, err)
	}
	after, _ := json.Marshal(p.Candidate)
	if string(before) != string(after) {
		t.Fatal("mutated original state")
	}
	if !reflect.DeepEqual(got.Inventory, p.Candidate.Inventory) || !reflect.DeepEqual(got.Head, p.Candidate.Head) {
		t.Fatal("checkpoint changed public v4 generation")
	}
	checked, err := CheckFieldTrees(got)
	if err != nil || !reflect.DeepEqual(files, checked) {
		t.Fatalf("A-SC029-012 reconstruction: %v", err)
	}
	clone := got.Clone()
	again, err := CheckFieldTrees(clone)
	if err != nil || !reflect.DeepEqual(checked, again) {
		t.Fatalf("checkpoint clone: %v", err)
	}
	gotAgain, againFiles, err := PrepareFieldTrees(got, []string{"description"})
	if err != nil || !reflect.DeepEqual(gotAgain, got) || !reflect.DeepEqual(files, againFiles) {
		t.Fatal("non-deterministic state", err)
	}
	if _, _, err := PrepareFieldTrees(p.Candidate, []string{"title"}); err == nil {
		t.Fatal("reserved metadata selection accepted")
	}
}
