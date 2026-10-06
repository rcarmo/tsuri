package publish

import (
	"context"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func TestHotPlanRejectsWrongDFBeforePublication(t *testing.T) {
	p, sink := plan(t, state.New("hot-plan", build.Defaults(state.Options{LeafBytes: 1})), "a", "heron heron")
	e := p.Candidate.Postings["en"][""]
	r, err := format.DecodeRecord(e.Descriptor(), sink[e.Descriptor().Path()])
	if err != nil {
		t.Fatal(err)
	}
	root, ok := r.(*format.PostingsRoot)
	if !ok {
		t.Fatal("fixture root not hot")
	}
	root.DF++
	bytes, d, err := format.Encode(root)
	if err != nil {
		t.Fatal(err)
	}
	p.Candidate.Inventory[d.Path()] = uint32(len(bytes))
	e.Kind, e.Digest, e.StoredSize, e.DecodedSize = d.Kind, d.Digest, d.StoredSize, d.DecodedSize
	p.Candidate.Postings["en"][""] = e
	// The logical private gate must reject even before manifest root comparison.
	if _, err := build.CheckWithColumns(p.Candidate); build.CodeOf(err) != build.CodeInvalidState || !strings.Contains(err.Error(), "wrapper differs from analysed postings") {
		t.Fatalf("wrong DF admitted/private gate: %v", err)
	}
	if err := CheckPlan(p, sink, nil); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("wrong DF public plan admitted: %v", err)
	}
}

func TestHotPlanRejectsOmittedDependency(t *testing.T) {
	p, sink := plan(t, state.New("hot-plan", build.Defaults(state.Options{LeafBytes: 1})), "a", "heron heron")
	e := p.Candidate.Postings["en"][""]
	r, err := format.DecodeRecord(e.Descriptor(), sink[e.Descriptor().Path()])
	if err != nil {
		t.Fatal(err)
	}
	root := r.(*format.PostingsRoot)
	path := root.Blocks.Descriptor().Path()
	delete(p.Candidate.Inventory, path)
	for i, u := range p.Uploads {
		if u.Path == path {
			p.Uploads = append(p.Uploads[:i], p.Uploads[i+1:]...)
			break
		}
	}
	if err := CheckPlan(p, sink, nil); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("omitted hot directory admitted: %v", err)
	}
	store, host, _ := newHost(t)
	if _, _, err := Publish(context.Background(), store, host, p, sink, Options{DryRun: true}); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("dry run accepted missing hot directory: %v", err)
	}
}
