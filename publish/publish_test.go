package publish

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func plan(t *testing.T, st *state.State, key, text string) (*build.Plan, build.MemorySink) {
	t.Helper()
	e, err := analysis.ExtractHTML(key, []byte(fmt.Sprintf(`<html lang="en"><body><p>%s</p></body></html>`, text)))
	if err != nil {
		t.Fatal(err)
	}
	sink := build.MemorySink{}
	p, err := build.Prepare(context.Background(), st, []build.Change{{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Extraction: e}}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	return p, sink
}

func clonePlan(p *build.Plan) *build.Plan {
	c := *p
	c.Uploads = append([]build.Upload(nil), p.Uploads...)
	c.Reused = append([]string(nil), p.Reused...)
	c.Obsolete = append([]string(nil), p.Obsolete...)
	return &c
}

type mutation func(p *build.Plan, s build.MemorySink, inv map[string]uint32)

func TestCheckPlanRejects(t *testing.T) {
	p1, _ := plan(t, state.New("t", build.Defaults(state.Options{})), "a", "heron egret")
	p2, sink := plan(t, p1.Candidate, "b", "kingfisher")
	parent := p1.Candidate.Inventory
	if err := CheckPlan(p2, sink, parent); err != nil {
		t.Fatalf("valid plan: %v", err)
	}
	if len(p2.Reused) == 0 || len(p2.Uploads) < 2 {
		t.Fatalf("fixture plan reuses %d and uploads %d", len(p2.Reused), len(p2.Uploads))
	}
	cases := map[string]mutation{
		"tampered bytes": func(p *build.Plan, s build.MemorySink, _ map[string]uint32) {
			b := append([]byte(nil), s[p.Uploads[0].Path]...)
			b[len(b)-1] ^= 1
			s[p.Uploads[0].Path] = b
		},
		"wrong size": func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) { p.Uploads[0].Size++ },
		"path outside": func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) {
			p.Uploads[0].Path = "../" + p.Uploads[0].Path
		},
		"head path":   func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) { p.Uploads[0].Path = "head.json" },
		"wrong cache": func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) { p.Uploads[0].CacheControl = "no-store" },
		"manifest not last": func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) {
			p.Uploads = append(p.Uploads[1:], p.Uploads[0])
		},
		"missing dependency":   func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) { p.Uploads = p.Uploads[1:] },
		"reused not in parent": func(p *build.Plan, _ build.MemorySink, inv map[string]uint32) { delete(inv, p.Reused[0]) },
		"uploaded and obsolete": func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) {
			p.Obsolete = append(p.Obsolete, p.Uploads[0].Path)
		},
		"already in parent": func(p *build.Plan, _ build.MemorySink, inv map[string]uint32) {
			inv[p.Uploads[0].Path] = p.Uploads[0].Size
		},
		"unreachable upload": func(p *build.Plan, s build.MemorySink, inv map[string]uint32) {
			// The parent's manifest, which the candidate does not reference.
			s[p1.Manifest.Path] = s[p.Uploads[0].Path]
			u := p.Uploads[0]
			u.Path = p1.Manifest.Path
			u.SHA256 = p1.Manifest.Digest
			u.Size = p1.Manifest.Size
			delete(inv, u.Path)
			p.Uploads = append([]build.Upload{u}, p.Uploads...)
		},
		"head names another manifest": func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) { p.Head = p1.Head },
		"unchanged":                   func(p *build.Plan, _ build.MemorySink, _ map[string]uint32) { p.Unchanged = true },
	}
	for name, mutate := range cases {
		p := clonePlan(p2)
		s := build.MemorySink{}
		for k, v := range sink {
			s[k] = v
		}
		inv := map[string]uint32{}
		for k, v := range parent {
			inv[k] = v
		}
		mutate(p, s, inv)
		if err := CheckPlan(p, s, inv); CodeOf(err) != CodeInvalidPlan {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func newHost(t *testing.T) (state.DirStore, *LocalHost, string) {
	dir := t.TempDir()
	return state.DirStore{Dir: filepath.Join(dir, "private")}, &LocalHost{Dir: filepath.Join(dir, "public")}, dir
}

func TestDryRunWritesNothing(t *testing.T) {
	store, host, dir := newHost(t)
	p, sink := plan(t, state.New("t", build.Defaults(state.Options{})), "a", "heron")
	r, rep, err := Publish(context.Background(), store, host, p, sink, Options{DryRun: true})
	if err != nil || !r.DryRun || r.Verified || len(rep.Uploaded) != len(p.Uploads) {
		t.Fatalf("dry run: %v %+v", err, r)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("dry run wrote %v (%v)", entries, err)
	}
}

func TestFirstPublicationThenParentMismatch(t *testing.T) {
	store, host, _ := newHost(t)
	p, sink := plan(t, state.New("t", build.Defaults(state.Options{})), "a", "heron")
	if p.Parent != (format.FileRef{}) || p.ParentHead != nil {
		t.Fatal("first plan has a parent")
	}
	r, _, err := Publish(context.Background(), store, host, p, sink, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Commit(r); err != nil {
		t.Fatal(err)
	}
	// A plan prepared from a state other than the published one is refused.
	stale, staleSink := plan(t, state.New("t", build.Defaults(state.Options{})), "b", "gull")
	if _, _, err := Publish(context.Background(), store, host, stale, staleSink, Options{}); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("stale parent: %v", err)
	}
	if err := host.Put(context.Background(), "head.json", []byte("{}"), "", ""); err == nil {
		t.Fatal("Put wrote the head")
	}
	if ct, cc := build.Metadata("head.json"); ct != "application/json" || cc != "no-cache, must-revalidate" {
		t.Fatalf("head metadata %s %s", ct, cc)
	}
	if ct, cc := build.Metadata(p.Manifest.Path); ct != "application/json" || cc != "public, max-age=31536000, immutable" {
		t.Fatalf("manifest metadata %s %s", ct, cc)
	}
}

func TestRemoteHeadMovedBeforeUpload(t *testing.T) {
	store, host, _ := newHost(t)
	p, sink := plan(t, state.New("t", build.Defaults(state.Options{})), "a", "heron")
	if err := host.SwapHead(context.Background(), "", []byte(`{"other":true}`)); err != nil {
		t.Fatal(err)
	}
	_, rep, err := Publish(context.Background(), store, host, p, sink, Options{})
	if CodeOf(err) != CodeConflict || len(rep.Uploaded) != 0 {
		t.Fatalf("foreign head: %v, uploaded %v", err, rep.Uploaded)
	}
	if err := store.CheckNotBlocked(); state.CodeOf(err) != state.CodeBlocked {
		t.Fatalf("conflict does not block: %v", err)
	}
}

func TestStoreInsidePublicOutputIsRefused(t *testing.T) {
	dir := t.TempDir()
	host := &LocalHost{Dir: filepath.Join(dir, "public")}
	store := state.DirStore{Dir: filepath.Join(dir, "public", "private")}
	p, sink := plan(t, state.New("t", build.Defaults(state.Options{})), "a", "heron")
	if _, _, err := Publish(context.Background(), store, host, p, sink, Options{}); CodeOf(err) != CodeInvalidPlan {
		t.Fatalf("store inside output: %v", err)
	}
	if _, err := os.Stat(store.Dir); !os.IsNotExist(err) {
		t.Fatal("state was written inside the public output")
	}
}

// Filter trees and sort values are reachable, published and verified.
func TestPublishFiltersAndSorts(t *testing.T) {
	store, host, _ := newHost(t)
	st := state.New("t", build.Defaults(state.Options{LeafBytes: 1}))
	for i, text := range []string{
		`heron</p><p data-tsuri-filter="tag:birds" data-tsuri-sort="rank:2">marsh`,
		`heron</p><p data-tsuri-filter="tag:water" data-tsuri-sort="rank:3">tide`,
	} {
		p, sink := plan(t, st, "a", text)
		if p.Candidate.Filters["en"] == nil {
			t.Fatalf("revision %d has no filter tree", i+1)
		}
		r, _, err := Publish(context.Background(), store, host, p, sink, Options{})
		if err != nil {
			t.Fatalf("revision %d: %v", i+1, err)
		}
		if !r.Verified {
			t.Fatalf("revision %d not verified", i+1)
		}
		if err := store.Commit(r); err != nil {
			t.Fatal(err)
		}
		st = p.Candidate
	}
	eng, err := search.Open(context.Background(), Fetcher(host))
	if err != nil {
		t.Fatal(err)
	}
	vals, err := eng.FilterValues(context.Background(), "en")
	if err != nil || len(vals["tag"]) != 1 || vals["tag"]["water"] != 1 {
		t.Fatalf("published filter values %v, %v", vals, err)
	}
}
