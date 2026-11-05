package publish

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

type retainedChunkFetcher struct {
	host     Host
	requests []string
}

func (f *retainedChunkFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	f.requests = append(f.requests, path)
	return f.host.Read(ctx, path, uint32(limit))
}

func retainedChunkClosure(t testing.TB, s *state.Store, manifest format.Descriptor) map[format.Digest]format.Descriptor {
	t.Helper()
	closure := map[format.Digest]format.Descriptor{}
	queue := []format.Descriptor{manifest}
	for len(queue) > 0 {
		d := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if prior, ok := closure[d.Digest]; ok {
			if prior != d {
				t.Fatal("closure descriptor conflict")
			}
			continue
		}
		closure[d.Digest] = d
		raw, err := s.Fetch(context.Background(), d)
		if err != nil {
			t.Fatal(err)
		}
		record, err := format.DecodeRecord(raw, d, format.Context{})
		if err != nil {
			t.Fatal(err)
		}
		switch r := record.(type) {
		case *format.Manifest:
			for _, p := range r.Profiles {
				roots := []format.Root{p.Stats, p.Values, p.Filters}
				for _, f := range p.Fields {
					roots = append(roots, f.Terms)
				}
				for _, sort := range p.Sorts {
					roots = append(roots, sort.Root)
				}
				for _, root := range roots {
					for _, e := range root.Entries {
						queue = append(queue, e.Child)
					}
				}
			}
		case *format.Node:
			for _, e := range r.Entries {
				queue = append(queue, e.Child)
			}
		case *format.TermLeaf:
			for _, term := range r.Terms {
				if term.Body.Chunked {
					for _, e := range term.Body.Root.Entries {
						queue = append(queue, e.Child)
					}
				}
			}
		case *format.FilterLeaf:
			for _, member := range r.Memberships {
				if member.Body.Chunked {
					for _, e := range member.Body.Root.Entries {
						queue = append(queue, e.Child)
					}
				}
			}
		case *format.ValuesLeaf:
			for _, row := range r.Rows {
				queue = append(queue, row.Fragment)
			}
		}
	}
	return closure
}

func TestChunkedPublicationRetainedClosure(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	s, err := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if err != nil {
		t.Fatal(err)
	}
	text, err := analysis.ExtractText(strings.Repeat("alpha beta ", 640), "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	docs := make([]build.Document, 400)
	input := build.ChangeSet{Complete: true}
	for i := range docs {
		docs[i] = build.Document{SourceKey: fmt.Sprintf("key-%04d", i), URL: fmt.Sprintf("/doc-%04d", i), Title: "Title", Extraction: text}
		input.Changes = append(input.Changes, build.Change{Upsert: &docs[i]})
	}
	opts := build.Options{Lineage: "retained-chunks"}
	first, err := build.Prepare(ctx, s, input, opts)
	if err != nil {
		t.Fatal(err)
	}
	host := openHost(t, s.OutputDir(), LocalHostOptions{})
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	nativeCommit(t, s, first, host, now)
	oldClosure := retainedChunkClosure(t, s, first.Pointer.Manifest)
	oldChunks := 0
	for _, d := range oldClosure {
		if d.Kind == format.KindPostingChunk {
			oldChunks++
		}
	}
	if oldChunks < 3 {
		t.Fatalf("fixture has only %d posting chunks", oldChunks)
	}
	fetcher := &retainedChunkFetcher{host: host}
	reader, err := search.OpenWith(ctx, fetcher, search.Options{CacheBytes: -1, SnapshotLifetime: 10 * time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	before, err := reader.Query(ctx, search.Request{Text: "alpha", Profile: "en", Page: &search.Page{Offset: 200, Limit: 1}})
	if err != nil || before.Total != 400 || len(before.Results) != 1 || before.Results[0].DocID != 200 {
		t.Fatal("independent old query", before, err)
	}
	oldRef := before.Results[0].Reference()
	docs[200].Extraction, err = analysis.ExtractText("gamma delta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	second, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &docs[200]}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	assigned := make([]index.Document, len(docs))
	for i, doc := range docs {
		assigned[i] = index.Document{ID: uint32(i), URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction}
	}
	full, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: second.Pointer.Lineage, Revision: second.Pointer.Revision, Assets: second.Manifest.Assets}, assigned)
	if err != nil {
		t.Fatal(err)
	}
	if full.ManifestObject.Descriptor != second.ManifestObject.Descriptor || !bytes.Equal(full.ManifestObject.Stored, second.ManifestObject.Stored) {
		t.Fatal("A-SC026-025: incremental/full manifest differs")
	}
	for _, object := range full.Objects {
		raw, err := s.Fetch(ctx, object.Descriptor)
		if err != nil || !bytes.Equal(raw, object.Stored) {
			t.Fatal("incremental/full reachable bytes differ", err)
		}
	}
	output, err := second.Output(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	export := filepath.Join(base, "export")
	if err = output.Write(ctx, export); err != nil {
		t.Fatal(err)
	}
	headBytes, err := os.ReadFile(filepath.Join(export, "head.json"))
	if err != nil || !bytes.Equal(headBytes, second.Head) {
		t.Fatal("export head bytes differ", err)
	}
	wantPaths := []string{"head.json"}
	for _, object := range full.Objects {
		wantPaths = append(wantPaths, object.Descriptor.Path())
		raw, err := os.ReadFile(filepath.Join(export, object.Descriptor.Path()))
		if err != nil || !bytes.Equal(raw, object.Stored) {
			t.Fatal("export lost exact public bytes", err)
		}
	}
	sort.Strings(wantPaths)
	exportedPaths := []string{}
	if err := filepath.WalkDir(export, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			relative, err := filepath.Rel(export, path)
			if err != nil {
				return err
			}
			exportedPaths = append(exportedPaths, filepath.ToSlash(relative))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(exportedPaths)
	if !slices.Equal(exportedPaths, wantPaths) {
		t.Fatal("export contains missing or surplus files", exportedPaths, wantPaths)
	}
	exportFetch := nativeFetcher(func(ctx context.Context, path string, limit int64) ([]byte, error) {
		file, err := os.Open(filepath.Join(export, path))
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return io.ReadAll(io.LimitReader(file, limit+1))
	})
	paths, err := search.Verify(ctx, exportFetch)
	if err != nil || !slices.Equal(paths, wantPaths) {
		t.Fatal("export closure differs", err)
	}
	now = now.Add(time.Minute)
	nativeCommit(t, s, second, host, now)
	now = now.Add(4 * time.Minute)
	retained, err := reader.Query(ctx, search.Request{Text: "alpha", Profile: "en", Page: &search.Page{Offset: 200, Limit: 1}})
	if err != nil || retained.Total != 400 || len(retained.Results) != 1 || retained.Results[0].DocID != 200 || reader.Generation() != first.Pointer.Manifest.Digest {
		t.Fatal("retained chunked query", err)
	}
	resolved, fragment, err := reader.Data(ctx, oldRef)
	if err != nil || resolved.URL != "/doc-0200" || fragment == nil || fragment.Text != text.DisplayText {
		t.Fatal("retained lazy data", err)
	}
	currentClosure := retainedChunkClosure(t, s, second.Pointer.Manifest)
	oldOnly := []string{}
	obsoleteChunks, reusedChunks := 0, 0
	for digest, d := range oldClosure {
		if _, ok := currentClosure[digest]; !ok {
			oldOnly = append(oldOnly, d.Path())
			if d.Kind == format.KindPostingChunk {
				obsoleteChunks++
			}
		} else if d.Kind == format.KindPostingChunk {
			reusedChunks++
		}
	}
	sort.Strings(oldOnly)
	if obsoleteChunks == 0 || reusedChunks < 2 {
		t.Fatalf("collection fixture obsolete %d reused %d", obsoleteChunks, reusedChunks)
	}
	current, err := search.OpenWith(ctx, &retainedChunkFetcher{host: host}, search.Options{CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := current.Query(ctx, search.Request{Text: "gamma", Profile: "en"})
	if err != nil || fresh.Total != 1 || len(fresh.Results) != 1 || fresh.Results[0].DocID != 200 {
		t.Fatal("new query", err)
	}
	oldMembers := retainedChunkClosure(t, s, first.Pointer.Manifest)
	for digest, d := range gcRootClosure(t, s, first.Pointer.Docs, first.Pointer.Keys, first.Pointer.URLs) {
		oldMembers[digest] = d
	}
	liveMembers := retainedChunkClosure(t, s, second.Pointer.Manifest)
	for digest, d := range gcRootClosure(t, s, second.Pointer.Docs, second.Pointer.Keys, second.Pointer.URLs) {
		liveMembers[digest] = d
	}
	wantHost := []string{}
	for digest, d := range oldMembers {
		if _, live := liveMembers[digest]; !live {
			wantHost = append(wantHost, d.Path())
		}
	}
	sort.Strings(wantHost)
	root, err := s.Root(ctx)
	if err != nil {
		t.Fatal(err)
	}
	protected := gcRootClosure(t, s, root.Pointer.Intervals)
	for digest, d := range liveMembers {
		protected[digest] = d
	}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantPrivate := []string{}
	for _, digest := range inventory {
		if _, keep := protected[digest]; !keep {
			wantPrivate = append(wantPrivate, "objects/"+string(digest)+".cbor.gz")
		}
	}
	sort.Strings(wantPrivate)
	now = now.Add(55 * time.Minute)
	privateBeforeGC := objectFiles(t, s)
	plan, err := PlanGC(ctx, s, GCOptions{Now: now, Retention: 30 * time.Minute, SnapshotLifetime: 10 * time.Minute, CacheGrace: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(privateBeforeGC, objectFiles(t, s)) {
		t.Fatal("collection planning changed private bytes")
	}
	if !slices.Equal(plan.HostPaths, wantHost) || !slices.Equal(plan.PrivatePaths, wantPrivate) || !slices.Equal(plan.Expired, []uint64{1}) || !slices.Equal(plan.Retained, []uint64{2}) {
		t.Fatal("A-SC026-025: GC differs from independent membership worklists", plan.HostPaths, wantHost, plan.PrivatePaths, wantPrivate)
	}
	if err = CollectGarbage(ctx, s, host, plan); err != nil {
		t.Fatal(err)
	}
	for _, path := range oldOnly {
		if _, err = host.Read(ctx, path, format.MaxStoredSize); err == nil {
			t.Fatal("obsolete public object survived", path)
		}
	}
	for _, path := range wantPrivate {
		if _, err := os.Stat(filepath.Join(s.Dir(), path)); !os.IsNotExist(err) {
			t.Fatal("obsolete private object survived", path, err)
		}
	}
	for _, d := range liveMembers {
		if _, err = s.Fetch(ctx, d); err != nil {
			t.Fatal("live private membership deleted", err)
		}
	}
	for _, d := range currentClosure {
		if _, err = s.Fetch(ctx, d); err != nil {
			t.Fatal("live private object deleted", err)
		}
		if _, err = host.Read(ctx, d.Path(), d.StoredSize); err != nil {
			t.Fatal("live public object deleted", err)
		}
	}
	fetcher.requests = nil
	refreshed, err := reader.Query(ctx, search.Request{Text: "gamma", Profile: "en"})
	if err != nil || refreshed.Total != 1 || reader.Generation() != second.Pointer.Manifest.Digest || len(fetcher.requests) < 2 || fetcher.requests[0] != "head.json" || fetcher.requests[1] != second.Pointer.Manifest.Path() {
		t.Fatal("expired-reader refresh", err)
	}
	calls := len(fetcher.requests)
	if _, _, err = reader.Data(ctx, oldRef); search.CodeOf(err) != search.CodeInconsistent || len(fetcher.requests) != calls {
		t.Fatal("stale reference performed I/O", err)
	}
	liveAlpha, err := reader.Query(ctx, search.Request{Text: "alpha", Profile: "en"})
	if err != nil || liveAlpha.Total != 399 || len(liveAlpha.Results) != 399 {
		t.Fatal("current chunked query after collection", err)
	}
	for _, result := range liveAlpha.Results {
		if result.DocID == 200 || len(result.Positions) != 640 || result.Positions[0] != 0 || result.Positions[639] != 1278 {
			t.Fatal("current chunked occurrence vector", result)
		}
	}
	paths, err = search.Verify(ctx, fetcher)
	if err != nil || !slices.Equal(paths, wantPaths) {
		t.Fatal("current closure after collection", err)
	}
	privateBefore := objectFiles(t, s)
	noop, err := build.Prepare(ctx, s, build.ChangeSet{Changes: []build.Change{{Upsert: &docs[200]}}}, opts)
	if err != nil || !noop.Unchanged || noop.Counters.BytesWritten != 0 || len(noop.Public) != 0 || len(noop.Private) != 0 || !reflect.DeepEqual(privateBefore, objectFiles(t, s)) {
		t.Fatal("canonical no-op changed storage", err)
	}
}
