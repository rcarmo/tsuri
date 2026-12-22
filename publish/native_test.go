package publish

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

func nativeView(t testing.TB, s *state.Store, p *build.Plan) Candidate {
	t.Helper()
	files := map[string][]byte{}
	for _, o := range p.Public {
		files[o.Descriptor.Path()] = o.Stored
	}
	for _, f := range p.ClientFiles {
		files[f.Path] = f.Bytes
	}
	h, err := format.DecodeHead(p.Head)
	if err != nil {
		t.Fatal(err)
	}
	var parent *format.Head
	if p.Parent != nil {
		raw, err := format.RestoreHead(p.Parent.Pointer.Manifest, p.ParentManifest.Assets, p.Parent.Pointer.HeadTag)
		if err != nil {
			t.Fatal(err)
		}
		parent, err = format.DecodeHead(raw)
		if err != nil {
			t.Fatal(err)
		}
	}
	return Candidate{Head: *h, Manifest: p.Manifest, Parent: parent, Fetch: s.Fetch, Read: func(ctx context.Context, path string, limit uint32) ([]byte, error) {
		b, ok := files[path]
		if !ok {
			return nil, fmt.Errorf("missing fixture path %s", path)
		}
		if len(b) > int(limit) {
			return nil, fmt.Errorf("oversized fixture")
		}
		return b, nil
	}}
}
func TestNativeRejectsUnverifiedCandidate(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"absent", "asset", "fetch", "manifest", "totals", "client", "parent", "oversized", "cancelled-fetch"} {
		t.Run(mode, func(t *testing.T) {
			s, p, _, _ := preparedEnvelope(t)
			v := nativeView(t, s, p)
			switch mode {
			case "absent":
				v = Candidate{}
			case "asset":
				read := v.Read
				v.Read = func(ctx context.Context, path string, limit uint32) ([]byte, error) {
					b, e := read(ctx, path, limit)
					if path == p.Manifest.Assets[0].Path {
						b = []byte("corrupt")
					}
					return b, e
				}
			case "fetch":
				v.Fetch = func(context.Context, format.Descriptor) ([]byte, error) { return nil, protocolFault }
			case "manifest":
				v.Manifest.Revision++
			case "client":
				client := *v.Head.Client
				client.Digest = format.Digest(strings.Repeat("a", 64))
				v.Head.Client = &client
			case "parent":
				parent := v.Head
				v.Parent = &parent
			case "oversized":
				read := v.Read
				v.Read = func(ctx context.Context, path string, limit uint32) ([]byte, error) {
					if path == p.Manifest.Assets[0].Path {
						return make([]byte, int(limit)+1), nil
					}
					return read(ctx, path, limit)
				}
			case "cancelled-fetch":
				cancelled, cancel := context.WithCancel(context.Background())
				fetch := v.Fetch
				v.Fetch = func(_ context.Context, d format.Descriptor) ([]byte, error) {
					raw, err := fetch(cancelled, d)
					cancel()
					return raw, err
				}
				if err := VerifyCandidate(cancelled, v); !errors.Is(err, context.Canceled) {
					t.Fatal("mid-read cancellation lost", err)
				}
				return
			case "totals":
				v.Manifest.Profiles[0].Fields[0].TotalWords++
				raw, d, e := format.Encode(v.Manifest)
				if e != nil {
					t.Fatal(e)
				}
				v.Head.Manifest = format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}
				read := v.Read
				v.Read = func(ctx context.Context, path string, limit uint32) ([]byte, error) {
					if path == d.Path() {
						return raw, nil
					}
					return read(ctx, path, limit)
				}
			}
			if err := VerifyCandidate(context.Background(), v); err == nil {
				t.Fatal("unverified candidate accepted")
			}
		})
	}
}
func TestNativeRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, p, _, _ := preparedEnvelope(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	r, err := Publish(ctx, s, h, p, Options{Verify: VerifyCandidate})
	if err != nil {
		t.Fatal(err)
	}
	// Reopen both sides: recovery must use only persisted state, not the plan.
	s, err = state.Open(s.Dir(), s.OutputDir())
	if err != nil {
		t.Fatal(err)
	}
	h = openHost(t, s.OutputDir(), LocalHostOptions{})
	recovered, err := Recover(ctx, s, h, Options{Verify: VerifyCandidate})
	if err != nil || !reflect.DeepEqual(r, recovered) {
		t.Fatal("recover", err)
	}
	if err = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*recovered) }); err != nil {
		t.Fatal(err)
	}
}
func TestNativeScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	suite := godog.TestSuite{Name: "native-publication", ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a stored candidate published with the native verifier$`, func() { TestNativeRecovery(t) })
		s.Step(`^recovery verifies the visible generation again$`, func() { TestNativeRejectsUnverifiedCandidate(t) })
		s.Step(`^its original receipt can commit the candidate$`, func() {})
		s.Step(`^a chunked published generation and a one-document edit$`, func() { TestNativeSparseContexts(t) })
		s.Step(`^the native verifier checks the candidate$`, func() { TestNativeChunkedNestedLocality(t) })
		s.Step(`^unchanged fragments are not fetched$`, func() {})
		s.Step(`^changed rows are checked through candidate statistics$`, func() { TestNativeRejectsContextualForgeries(t) })
		s.Step(`^a reader opened before a replacement publication$`, func() { TestNativeExpiryAndCollection(t) })
		s.Step(`^its snapshot expires and obsolete objects are collected$`, func() {})
		s.Step(`^its next query refreshes to the current generation$`, func() {})
		s.Step(`^failed refresh leaves its prior metadata intact$`, func() {})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"specs/native.feature"}, Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("native scenarios failed")
	}
}

func nativeCommit(t testing.TB, s *state.Store, p *build.Plan, h Host, now time.Time) {
	t.Helper()
	ctx := context.Background()
	r, err := Publish(ctx, s, h, p, Options{Verify: VerifyCandidate, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); err != nil {
		t.Fatal(err)
	}
}
func TestNativeSparseContexts(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	base := t.TempDir()
	s, err := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if err != nil {
		t.Fatal(err)
	}
	text, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	text.Fields = &analysis.Fields{Filters: map[string][]string{"section": {"all"}}, Sorts: map[string]analysis.SortValue{"number": {Type: analysis.SortNumber, Value: "1"}}}
	docs := make([]build.Document, 1200)
	changes := make([]build.Change, len(docs))
	for i := range docs {
		docs[i] = build.Document{SourceKey: fmt.Sprintf("key-%04d", i), URL: fmt.Sprintf("/%04d", i), Title: "Title", Extraction: text}
		changes[i] = build.Change{Upsert: &docs[i]}
	}
	opts := build.Options{Lineage: "native-sparse", Client: &build.ClientBundle{Entry: "client/0123456789abcdef/tsuri.js", Files: []index.AssetFile{{Path: "client/0123456789abcdef/tsuri.js", Bytes: []byte("export default 1;")}}}}
	first, err := build.Prepare(ctx, s, build.ChangeSet{Changes: changes}, opts)
	if err != nil {
		t.Fatal(err)
	}
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	nativeCommit(t, s, first, h, time.Date(2026, 11, 2, 18, 0, 0, 0, time.UTC))
	opts.Client = nil
	doc := docs[600]
	doc.Title = "replacement"
	doc.Extraction, err = analysis.ExtractText("gamma delta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	doc.Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"section": {"other"}}, Sorts: map[string]analysis.SortValue{"number": {Type: analysis.SortNumber, Value: "2"}}}
	next, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	newFragments := map[format.Digest]bool{}
	for _, o := range next.Public {
		if o.Descriptor.Kind == format.KindFragment {
			newFragments[o.Descriptor.Digest] = true
		}
	}
	fragments := 0
	fetches := 0
	options := Options{Verify: func(ctx context.Context, v Candidate) error {
		fetch := v.Fetch
		v.Fetch = func(ctx context.Context, d format.Descriptor) ([]byte, error) {
			fetches++
			if d.Kind == format.KindFragment {
				fragments++
				if !newFragments[d.Digest] {
					return nil, fmt.Errorf("unchanged fragment fetched")
				}
			}
			return fetch(ctx, d)
		}
		return VerifyCandidate(ctx, v)
	}}
	r, err := Publish(ctx, s, h, next, options)
	if err != nil {
		t.Fatal(err)
	}
	if fragments != len(newFragments) || fetches > 250 {
		t.Fatalf("sparse fragments %d/%d fetches%d", fragments, len(newFragments), fetches)
	}
	if err = s.WithLock(ctx, func(tx *state.Locked) error { return tx.Commit(*r) }); err != nil {
		t.Fatal(err)
	}
	t.Logf("1200 documents: %d descriptor reads, %d changed fragments", fetches, fragments)
}

func TestNativeExpiryAndCollection(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	s, first, doc, opts := preparedEnvelope(t)
	h := openHost(t, s.OutputDir(), LocalHostOptions{})
	now := time.Date(2026, 11, 2, 18, 0, 0, 0, time.UTC)
	nativeCommit(t, s, first, h, now)
	failHead := false
	reads := []string{}
	f := nativeFetcher(func(ctx context.Context, path string, limit int64) ([]byte, error) {
		reads = append(reads, path)
		if path == "head.json" {
			if failHead {
				return nil, protocolFault
			}
			v, e := h.Head(ctx)
			return v.Bytes, e
		}
		return h.Read(ctx, path, uint32(limit))
	})
	reader, err := search.OpenWith(ctx, f, search.Options{CacheBytes: -1, SnapshotLifetime: 10 * time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	old, err := reader.Query(ctx, search.Request{Profile: "en", Text: "alpha"})
	if err != nil || old.Total != 1 {
		t.Fatal("old query", err)
	}
	oldRef := old.Results[0].Reference()
	opts.Client = nil
	doc.Extraction, err = analysis.ExtractText("gamma delta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	next, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &doc}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	nativeCommit(t, s, next, h, now)
	now = now.Add(4 * time.Minute)
	still, err := reader.Query(ctx, search.Request{Profile: "en", Text: "alpha"})
	if err != nil || still.Total != 1 || reader.Generation() != first.Pointer.Manifest.Digest {
		t.Fatal("reader lost retained snapshot", err)
	}
	now = now.Add(55 * time.Minute)
	gc, err := PlanGC(ctx, s, GCOptions{Now: now, Retention: 30 * time.Minute, SnapshotLifetime: 10 * time.Minute, CacheGrace: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err = CollectGarbage(ctx, s, h, gc); err != nil {
		t.Fatal(err)
	}
	if _, err = h.Read(ctx, first.Pointer.Manifest.Path(), first.Pointer.Manifest.StoredSize); err == nil {
		t.Fatal("obsolete manifest survived collection")
	}
	failHead = true
	reads = nil
	if _, err = reader.Query(ctx, search.Request{Profile: "en", Text: "gamma"}); !errors.Is(err, protocolFault) {
		t.Fatal("refresh error", err)
	}
	if reader.Generation() != first.Pointer.Manifest.Digest || len(reads) != 1 || reads[0] != "head.json" {
		t.Fatal("failed refresh mutated metadata or read expired objects", reads)
	}
	failHead = false
	reads = nil
	result, err := reader.Query(ctx, search.Request{Profile: "en", Text: "gamma"})
	if err != nil || result.Total != 1 || reader.Generation() != next.Pointer.Manifest.Digest {
		t.Fatal("fresh query", err)
	}
	if len(reads) < 2 || reads[0] != "head.json" || reads[1] != next.Pointer.Manifest.Path() {
		t.Fatal("refresh did not precede object reads", reads)
	}
	before := len(reads)
	if _, _, err = reader.Data(ctx, oldRef); err == nil {
		t.Fatal("stale data reference accepted")
	}
	if len(reads) != before {
		t.Fatal("stale reference fetched objects")
	}
	// The fresh native closure is independently auditable after collection.
	if _, err = search.Verify(ctx, f); err != nil {
		t.Fatal(err)
	}
	for _, path := range reads {
		if strings.HasPrefix(path, "manifests/") && path == first.Pointer.Manifest.Path() {
			t.Fatal("expired manifest fetched")
		}
	}
}
