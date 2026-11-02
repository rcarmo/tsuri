package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestObjectIndependentCodecGoldens(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/fixtures/rewrite-format/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Cases []struct {
			Name, File string
			Descriptor format.Descriptor
			Context    format.Context
			Code       format.Code
		}
	}
	if err = json.Unmarshal(raw, &suite); err != nil {
		t.Fatal(err)
	}
	kinds := map[format.Kind]bool{}
	failures := 0
	for _, g := range suite.Cases {
		if g.Descriptor.Kind == format.KindManifest || g.Descriptor.Kind.Private() || g.Context.Private {
			continue
		}
		t.Run(g.Name, func(t *testing.T) {
			e, f, ds := objectFixture(t)
			q := e.beginRequest()
			loadObject(t, q, ds[0])
			raw, err := os.ReadFile(filepath.Join("../../../testdata/fixtures/rewrite-format", g.File))
			if err != nil {
				t.Fatal(err)
			}
			f.files[g.Descriptor.Path()] = raw
			record, err := q.recordCursor(g.Descriptor, g.Context, nil).run(context.Background())
			if g.Code != "" {
				failures++
				if record != nil || CodeOf(err) != g.Code || e.CacheStats().PendingObjects != 0 {
					t.Fatalf("record=%v err=%v want=%s stats=%+v", record, err, g.Code, e.CacheStats())
				}
				return
			}
			if err != nil || record == nil || recordBytes(record) <= 0 {
				t.Fatalf("record=%v err=%v", record, err)
			}
			kinds[record.Kind()] = true
			if err = q.finish(context.Background()); err != nil || e.CacheStats().ResidentObjects < 1 {
				t.Fatalf("admission=%v", err)
			}
		})
	}
	if len(kinds) != 9 || failures < 30 {
		t.Fatalf("incomplete public fixture coverage: kinds=%v failures=%d", kinds, failures)
	}
}

func TestObjectCancellationTokensAndCachedContext(t *testing.T) {
	ctx := context.Background()
	for _, stage := range []string{"before-need", "after-supply", "before-finish", "fetch-error", "exhausted-token", "cached-parent", "cached-descriptor", "private-context", "foreign-engine"} {
		t.Run(stage, func(t *testing.T) {
			e, f, ds := objectFixture(t)
			q := e.beginRequest()
			loadObject(t, q, ds[0])
			var err error
			want := CodeInconsistent
			c := q.recordCursor(ds[1], format.Context{}, nil)
			switch stage {
			case "before-need":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				_, err = c.Next(cancelled)
			case "after-supply":
				n := objectNeed(t, c)
				if err = c.Supply(ctx, n, f.files[n.Path], nil); err != nil {
					t.Fatal(err)
				}
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				_, err = c.Next(cancelled)
			case "before-finish":
				if _, err = c.run(ctx); err != nil {
					t.Fatal(err)
				}
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				err = q.finish(cancelled)
			case "fetch-error":
				n := objectNeed(t, c)
				err = c.Supply(ctx, n, nil, errors.New("host unavailable"))
				want = CodeFetch
			case "exhausted-token":
				e.nextToken = ^uint64(0)
				_, err = c.Next(ctx)
			case "cached-parent":
				q.abort()
				q = e.beginRequest()
				loadObject(t, q, ds[0])
				if err = q.finish(ctx); err != nil {
					t.Fatal(err)
				}
				f.requests = nil
				q = e.beginRequest()
				loadObject(t, q, ds[1])
				_, err = q.recordCursor(ds[0], format.Context{}, func(format.Record) error { return &format.Error{Code: format.CodeInvalid, Message: "bad parent count"} }).run(ctx)
				want = format.CodeInvalid
				if len(f.requests) != 1 {
					t.Fatal("resident parent validation fetched again")
				}
			case "cached-descriptor":
				q.abort()
				q = e.beginRequest()
				loadObject(t, q, ds[0])
				if err = q.finish(ctx); err != nil {
					t.Fatal(err)
				}
				f.requests = nil
				q = e.beginRequest()
				bad := ds[0]
				bad.DecodedSize++
				_, err = q.recordCursor(bad, format.Context{}, nil).run(ctx)
				want = format.CodeDescriptor
				if len(f.requests) != 0 {
					t.Fatal("cached descriptor conflict fetched")
				}
			case "private-context":
				_, err = q.recordCursor(ds[1], format.Context{Private: true}, nil).run(ctx)
				want = format.CodeDescriptor
			case "foreign-engine":
				n := objectNeed(t, c)
				other, _, otherds := objectFixture(t)
				otherq := other.beginRequest()
				loadObject(t, otherq, otherds[0])
				otherc := otherq.recordCursor(otherds[1], format.Context{}, nil)
				foreign := objectNeed(t, otherc)
				if n.Token != foreign.Token || n.Path != foreign.Path {
					t.Fatal("foreign fixture did not align token and path")
				}
				err = c.Supply(ctx, foreign, f.files[n.Path], nil)
				otherq.abort()
			}
			if stage == "before-need" || stage == "after-supply" || stage == "before-finish" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel=%v", err)
				}
			} else if CodeOf(err) != want {
				t.Fatalf("err=%v want=%s", err, want)
			}
			if e.CacheStats().PendingObjects != 0 || q.live || len(q.seen) != 0 {
				t.Fatalf("aborted request retained state: %+v", e.CacheStats())
			}
		})
	}
}

func TestObjectMetadataReplacement(t *testing.T) {
	ctx := context.Background()
	for _, finish := range []bool{false, true} {
		t.Run(fmt.Sprint(finish), func(t *testing.T) {
			e, f, ds := objectFixture(t)
			now := time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC)
			e.options.Now = func() time.Time { return now }
			e.options.SnapshotLifetime = time.Minute
			e.opened = now.Add(-time.Minute)
			q := e.beginRequest()
			loadObject(t, q, ds[0])
			before := e.Generation()
			f.callback = func(string) {
				f.callback = nil
				if finish {
					if err := q.finish(ctx); err != nil {
						t.Fatal(err)
					}
				} else {
					newer := e.beginRequest()
					loadObject(t, newer, ds[1])
					if err := newer.finish(ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			err := e.Refresh(ctx)
			if CodeOf(err) != CodeInconsistent || e.Generation() != before || e.CacheStats().ResidentObjects != 1 || e.CacheStats().PendingObjects != 0 {
				t.Fatalf("replaced metadata=%v stats=%+v", err, e.CacheStats())
			}
		})
	}
}

func TestObjectRecordByteAccounting(t *testing.T) {
	spans := make([]format.Span, 1, 5)
	r := &format.Fragment{URL: "/fish", Text: "fish", Title: "Fish", Spans: spans}
	want := int64(unsafe.Sizeof(*r)) + 13 + 5*int64(unsafe.Sizeof(format.Span{}))
	if got := recordBytes(r); got != want {
		t.Fatalf("fragment bytes=%d want=%d", got, want)
	}
	root := format.Root{Entries: []format.Entry{{Low: format.TextKey("a"), High: format.TextKey("z"), Child: format.Descriptor{Digest: "digest"}, Aggregate: make([]uint64, 1, 3)}}}
	n := &format.Node{Entries: root.Entries}
	want = int64(unsafe.Sizeof(*n)) + int64(unsafe.Sizeof(format.Entry{})) + 8 + 3*8
	if got := recordBytes(n); got != want {
		t.Fatalf("node bytes=%d want=%d", got, want)
	}
	if recordBytes(&format.Manifest{}) != -1 || recordBytes(&format.DocLeaf{}) != -1 {
		t.Fatal("metadata/private record admitted into object cache")
	}
	if err := format.CheckContext((*format.Fragment)(nil), format.Context{}); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("nil cached record=%v", err)
	}
	if err := format.CheckContext(&format.DocLeaf{}, format.Context{}); format.CodeOf(err) != format.CodeDescriptor {
		t.Fatalf("private cached record=%v", err)
	}
	if err := format.CheckContext(format.StatsLeaf{Profile: "en"}, format.Context{Profile: "pt"}); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("non-decoded record bypassed context checking: %v", err)
	}
}
