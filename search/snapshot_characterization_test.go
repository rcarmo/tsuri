package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

type snapshotFetchCall struct {
	path  string
	limit int64
}

type snapshotRecordingFetcher struct {
	*MapFetcher
	calls []snapshotFetchCall
	after func()
}

func (f *snapshotRecordingFetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	f.calls = append(f.calls, snapshotFetchCall{p, limit})
	b, err := f.MapFetcher.Fetch(ctx, p, limit)
	if f.after != nil {
		f.after()
	}
	return b, err
}

func snapshotJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := format.EncodeJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// These fixtures test snapshot metadata only; their directory is never fetched.
func snapshotFixture(t *testing.T, revision uint64, change func(*format.Manifest)) (format.Head, []byte) {
	t.Helper()
	m := format.Manifest{
		Schema: format.ManifestSchema, Format: format.Version{Major: format.Major},
		Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion,
		Lineage: "snapshot-characterization", Revision: revision,
		Documents: format.Descriptor{Kind: format.KindDirectory, Digest: strings.Repeat("a", 64), StoredSize: 1, DecodedSize: 1},
	}
	if change != nil {
		change(&m)
	}
	b := snapshotJSON(t, m)
	sum := sha256.Sum256(b)
	digest := hex.EncodeToString(sum[:])
	return format.Head{Schema: format.HeadSchema, FormatMajor: format.Major,
		Manifest: format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(b))}}, b
}

func snapshotFetcher(t *testing.T, h format.Head, b []byte) *snapshotRecordingFetcher {
	t.Helper()
	return &snapshotRecordingFetcher{MapFetcher: &MapFetcher{Files: map[string][]byte{
		"head.json": snapshotJSON(t, h), h.Manifest.Path: b,
	}}}
}

func snapshotCalls(t *testing.T, f *snapshotRecordingFetcher, want ...snapshotFetchCall) {
	t.Helper()
	if !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("fetch calls = %v, want %v", f.calls, want)
	}
}

func TestSnapshotCharacterizationOpen(t *testing.T) {
	h, b := snapshotFixture(t, 1, nil)
	for _, cancelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "cancelled"}[cancelled], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if cancelled {
				cancel()
			}
			f := snapshotFetcher(t, h, b)
			e, err := Open(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			snapshotCalls(t, f, snapshotFetchCall{"head.json", format.MaxHeadSize}, snapshotFetchCall{h.Manifest.Path, format.MaxManifestSize})
			if e.head != h || e.manifest.Revision != 1 || e.cache == nil || len(e.cache) != 0 || !e.opened.IsZero() {
				t.Fatalf("unexpected initial state: %+v", e)
			}
			delete(f.Files, "head.json")
			f.calls = nil
			e, err = OpenManifest(ctx, f, h.Manifest)
			if err != nil {
				t.Fatal(err)
			}
			snapshotCalls(t, f, snapshotFetchCall{h.Manifest.Path, format.MaxManifestSize})
			if e.head != h || e.manifest.Revision != 1 || e.cache == nil || !e.opened.IsZero() {
				t.Fatalf("unexpected manifest-only state: %+v", e)
			}
		})
	}
}

// Seed both LRU nodes and descriptor history without loading directory bytes.
func snapshotSeed(e *Engine) {
	d := e.manifest.Documents
	other := d
	other.Digest = strings.Repeat("b", 64)
	resident := &cached{desc: d, bytes: 11}
	pending := &cached{desc: other, bytes: 13, pending: true, older: resident}
	resident.newer = pending
	e.cache = map[string]*cached{d.Digest: resident}
	e.pending = map[string]*cached{other.Digest: pending}
	e.oldest, e.newest, e.cacheBytes = resident, pending, 24
	e.request = &requestState{descriptors: map[string]format.Descriptor{d.Digest: d}}
	e.nextToken = 73
}

func snapshotUnchanged(t *testing.T, e *Engine) func() {
	t.Helper()
	before := *e
	manifest := *e.manifest
	cache, pending := maps.Clone(e.cache), maps.Clone(e.pending)
	oldDescriptors := e.request.descriptors
	descriptors := maps.Clone(oldDescriptors)
	resident, waiting := *e.oldest, *e.newest
	return func() {
		t.Helper()
		if e.head != before.head || e.manifest != before.manifest || !reflect.DeepEqual(*e.manifest, manifest) ||
			e.opened != before.opened || e.request != before.request || e.nextToken != before.nextToken ||
			e.cacheBytes != before.cacheBytes || e.oldest != before.oldest || e.newest != before.newest ||
			!reflect.DeepEqual(e.cache, cache) || !reflect.DeepEqual(e.pending, pending) ||
			!reflect.DeepEqual(e.request.descriptors, descriptors) || *e.oldest != resident || *e.newest != waiting {
			t.Fatal("refresh changed pinned snapshot or request state")
		}
		// Alias probes distinguish replacement maps from the original maps.
		before.cache["probe"] = nil
		before.pending["probe"] = nil
		oldDescriptors["probe"] = format.Descriptor{}
		_, c := e.cache["probe"]
		_, p := e.pending["probe"]
		_, d := e.request.descriptors["probe"]
		delete(before.cache, "probe")
		delete(before.pending, "probe")
		delete(oldDescriptors, "probe")
		if !c || !p || !d {
			t.Fatal("refresh replaced a state map")
		}
	}
}

func TestSnapshotCharacterizationRefreshTiming(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, lifetime := range []time.Duration{0, -time.Minute, time.Minute} {
		t.Run(lifetime.String(), func(t *testing.T) {
			h, b := snapshotFixture(t, 1, nil)
			f := snapshotFetcher(t, h, b)
			now, samples := start, 0
			e, err := OpenWith(context.Background(), f, Options{SnapshotLifetime: lifetime, Now: func() time.Time { samples++; return now }})
			if err != nil {
				t.Fatal(err)
			}
			if e.opened != start || samples != 1 {
				t.Fatal("OpenWith did not sample the configured clock once")
			}
			snapshotSeed(e)
			unchanged := snapshotUnchanged(t, e)
			f.calls, f.Requests = nil, nil
			now = start.Add(59 * time.Second)
			if err := e.refresh(context.Background()); err != nil {
				t.Fatal(err)
			}
			unchanged()
			snapshotCalls(t, f)
			wantSamples := 1
			if lifetime > 0 {
				wantSamples++
			}
			if samples != wantSamples {
				t.Fatalf("clock samples = %d, want %d", samples, wantSamples)
			}
			if lifetime <= 0 {
				return
			}
			now = start.Add(time.Minute)
			beforeFetch := now
			f.after = func() { now = now.Add(5 * time.Minute) }
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := e.refresh(ctx); err != nil {
				t.Fatal(err)
			}
			snapshotCalls(t, f, snapshotFetchCall{"head.json", format.MaxHeadSize})
			if e.opened != beforeFetch || samples != wantSamples+1 {
				t.Fatal("expiry timestamp was sampled after fetch")
			}
			// Only opened changes on a successful unchanged-head refresh.
			e.opened = start
			unchanged()
		})
	}
}

func TestSnapshotCharacterizationChangedRefresh(t *testing.T) {
	for _, failure := range []string{"client", "analyser", "ranking"} {
		t.Run(failure, func(t *testing.T) {
			h1, b1 := snapshotFixture(t, 1, nil)
			h2, b2 := snapshotFixture(t, 2, func(m *format.Manifest) {
				if failure == "analyser" {
					m.Analyser = "unsupported-analyser"
				}
				if failure == "ranking" {
					m.Ranking = "unsupported-ranking"
				}
			})
			badHead := h2
			wantCode, wantPath := format.CodeDescriptor, "head.json"
			switch failure {
			case "client":
				refs, err := format.ClientRefs([]format.ClientFile{
					{Name: "core.wasm", Data: []byte("core")}, {Name: "tsuri.js", Data: []byte("entry")},
					{Name: "wasm_exec.js", Data: []byte("exec")}, {Name: "worker.js", Data: []byte("worker")},
				})
				if err != nil {
					t.Fatal(err)
				}
				entry, ok := format.ClientEntryRef(refs)
				if !ok {
					t.Fatal("fixture lacks client entry")
				}
				badHead.Client = &entry
			case "analyser":
				wantCode, wantPath = format.CodeAnalyser, h2.Manifest.Path
			case "ranking":
				wantCode, wantPath = CodeIncompatibleRanking, h2.Manifest.Path
			}
			f := snapshotFetcher(t, h1, b1)
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			e, err := OpenWith(context.Background(), f, Options{SnapshotLifetime: time.Minute, Now: func() time.Time { return now }})
			if err != nil {
				t.Fatal(err)
			}
			snapshotSeed(e)
			unchanged := snapshotUnchanged(t, e)
			f.Files[h2.Manifest.Path], f.Files["head.json"] = b2, snapshotJSON(t, badHead)
			now = now.Add(time.Minute)
			for attempt := 0; attempt < 2; attempt++ {
				f.calls = nil
				err = e.refresh(context.Background())
				var se *Error
				if !errors.As(err, &se) || se.Code != wantCode || se.Path != wantPath {
					t.Fatalf("attempt %d: error = %v, want %s at %s", attempt, err, wantCode, wantPath)
				}
				snapshotCalls(t, f, snapshotFetchCall{"head.json", format.MaxHeadSize}, snapshotFetchCall{h2.Manifest.Path, format.MaxManifestSize})
				unchanged()
			}
			goodHead, goodBytes := snapshotFixture(t, 2, nil)
			f.Files[goodHead.Manifest.Path], f.Files["head.json"] = goodBytes, snapshotJSON(t, goodHead)
			oldManifest, oldRequest, oldCache := e.manifest, e.request, e.cache
			f.calls = nil
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := e.refresh(ctx); err != nil {
				t.Fatal(err)
			}
			snapshotCalls(t, f, snapshotFetchCall{"head.json", format.MaxHeadSize}, snapshotFetchCall{goodHead.Manifest.Path, format.MaxManifestSize})
			if e.head != goodHead || e.manifest == oldManifest || e.manifest.Revision != 2 || e.opened != now ||
				e.cache == nil || len(e.cache) != 0 || e.pending != nil || e.request != nil ||
				e.oldest != nil || e.newest != nil || e.cacheBytes != 0 || oldRequest.descriptors != nil || e.nextToken != 73 {
				t.Fatal("successful retry did not replace metadata and reset request/cache state")
			}
			oldCache["probe"] = nil
			if _, ok := e.cache["probe"]; ok {
				t.Fatal("success retained the old cache map")
			}
		})
	}
}
