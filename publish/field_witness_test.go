package publish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func fieldWitnessFetcher(h Host) nativeFetcher {
	return func(ctx context.Context, path string, limit int64) ([]byte, error) {
		if path == "head.json" {
			head, err := h.Head(ctx)
			return head.Bytes, err
		}
		return h.Read(ctx, path, uint32(limit))
	}
}

func fieldWitnessPlan(t testing.TB) (*state.Store, *build.Plan, build.Document) {
	t.Helper()
	base := t.TempDir()
	s, err := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if err != nil {
		t.Fatal(err)
	}
	extraction, err := analysis.ExtractText("body only", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	extraction.Fields = &analysis.Fields{Meta: map[string]string{"description": "heron marsh"}}
	doc := build.Document{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: extraction}
	p, err := build.Prepare(context.Background(), s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, build.Options{Lineage: "field-witness", Config: state.Config{Metadata: []string{"description"}}})
	if err != nil {
		t.Fatal(err)
	}
	return s, p, doc
}

func TestFieldPublicationDamagedRecovery(t *testing.T) {
	ctx := context.Background()
	s, p, _ := fieldWitnessPlan(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	damaged := p.Manifest.Profiles[0].Stats.Entries[0].Child
	var original []byte
	r, err := Publish(ctx, s, h, p, Options{Verify: VerifyCandidate, Smoke: func(context.Context, Candidate) error {
		var err error
		original, err = os.ReadFile(filepath.Join(s.OutputDir(), damaged.Path()))
		if err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(s.OutputDir(), damaged.Path())); err != nil {
			return err
		}
		return errors.New("injected field statistics loss")
	}})
	if state.CodeOf(err) != "verification" || r != nil || len(original) == 0 {
		t.Fatalf("A-SC029-036 damaged publication returned receipt: %+v %v", r, err)
	}
	s, err = state.Open(s.Dir(), s.OutputDir())
	if err != nil {
		t.Fatal(err)
	}
	h = openHost(t, s.OutputDir(), LocalHostOptions{})
	if r, err = Recover(ctx, s, h, Options{Verify: VerifyCandidate}); state.CodeOf(err) != "verification" || r != nil {
		t.Fatalf("A-SC029-036 recovery accepted missing statistics: %+v %v", r, err)
	}
	if err := os.WriteFile(filepath.Join(s.OutputDir(), damaged.Path()), original, 0644); err != nil {
		t.Fatal(err)
	}
	r, err = Recover(ctx, s, h, Options{Verify: VerifyCandidate})
	if err != nil || r == nil || !r.Verified {
		t.Fatalf("A-SC029-036 repaired recovery: %+v %v", r, err)
	}
	if err := s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); err != nil {
		t.Fatal(err)
	}
	if _, err := search.Verify(ctx, fieldWitnessFetcher(h)); err != nil {
		t.Fatal(err)
	}
}

func TestFieldPublicationRollbackReader(t *testing.T) {
	ctx := context.Background()
	s, p, doc := fieldWitnessPlan(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	nativeCommit(t, s, p, h, time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC))
	before, err := search.Verify(ctx, fieldWitnessFetcher(h))
	if err != nil {
		t.Fatal(err)
	}
	doc.Title = "replacement"
	next, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, build.Options{Config: state.Config{Metadata: []string{"description"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := Publish(ctx, s, h, next, Options{Verify: VerifyCandidate, Smoke: func(context.Context, Candidate) error { return protocolFault }}); state.CodeOf(err) != "verification" || !errors.Is(err, protocolFault) || r != nil {
		t.Fatalf("A-SC029-039 visible failure: %+v %v", r, err)
	}
	if err := Rollback(ctx, s, h); err != nil {
		t.Fatal(err)
	}
	root, err := s.Root(ctx)
	if err != nil || root.Pointer.Manifest != p.Pointer.Manifest {
		t.Fatal("A-SC029-039 rollback changed committed private root", err)
	}
	e, err := search.Open(ctx, fieldWitnessFetcher(h))
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.Query(ctx, search.Request{Text: `"heron title"`, Profile: "en"})
	if err != nil || out.Total != 1 || len(out.Results) != 1 || len(out.Results[0].Locations) != 1 || out.Results[0].Locations[0].Field != "title" {
		t.Fatalf("A-SC029-039 restored title: %+v %v", out, err)
	}
	resolved, fragment, err := e.Data(ctx, out.Results[0].Reference())
	if err != nil || resolved.URL != "/a" || fragment == nil || fragment.Title != "heron title" {
		t.Fatal("A-SC029-039 restored lazy data", err)
	}
	after, err := search.Verify(ctx, fieldWitnessFetcher(h))
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("A-SC029-039 restored public closure", err)
	}
}
