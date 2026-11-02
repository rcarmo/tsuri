package search

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"github.com/cucumber/godog"
)

type metadataFixture struct {
	files    map[string][]byte
	requests []Need
	callback func(string)
}

func (f *metadataFixture) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	f.requests = append(f.requests, Need{Path: p, Limit: limit})
	if f.callback != nil {
		f.callback(p)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, ok := f.files[p]
	if !ok {
		return nil, errors.New("missing fixture " + p)
	}
	return raw, nil // Deliberately exercises reader-side length checks too.
}
func fixture(t testing.TB) (*metadataFixture, format.Head, format.Head) {
	t.Helper()
	f := &metadataFixture{files: map[string][]byte{}}
	var heads []format.Head
	for _, rev := range []uint64{1, 2} {
		raw, d, err := format.Encode(format.Manifest{Lineage: "snapshots", Revision: rev, Analyser: format.Analyser, Ranking: format.Ranking})
		if err != nil {
			t.Fatal(err)
		}
		f.files[d.Path()] = raw
		heads = append(heads, format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
	}
	setHead(t, f, heads[0])
	return f, heads[0], heads[1]
}
func setHead(t testing.TB, f *metadataFixture, h format.Head) {
	t.Helper()
	raw, err := format.EncodeHead(h)
	if err != nil {
		t.Fatal(err)
	}
	f.files["head.json"] = raw
}
func mustNext(t *testing.T, c *SnapshotCursor) Need {
	t.Helper()
	s, err := c.Next(context.Background())
	if err != nil || s.Need == nil || s.Done {
		t.Fatalf("step=%v err=%v", s, err)
	}
	return *s.Need
}
func supply(t *testing.T, c *SnapshotCursor, f *metadataFixture, n Need) {
	t.Helper()
	if err := c.Supply(context.Background(), n, f.files[n.Path], nil); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotOpening(t *testing.T) {
	ctx := context.Background()
	f, h, _ := fixture(t)
	e, err := Open(ctx, f)
	if err != nil || e == nil {
		t.Fatalf("open=%v err=%v", e, err)
	}
	want := []Need{{Path: "head.json", Limit: format.MaxHeadSize}, {Path: h.Manifest.Path, Limit: format.MaxManifestStoredSize}}
	if !reflect.DeepEqual(f.requests, want) || e.Generation() != h.Manifest.Digest {
		t.Fatalf("requests=%v generation=%s", f.requests, e.Generation())
	}
	f.requests = nil
	e, err = OpenManifest(ctx, f, h.Manifest)
	if err != nil || e.Generation() != h.Manifest.Digest || !reflect.DeepEqual(f.requests, want[1:]) {
		t.Fatalf("manifest open requests=%v err=%v", f.requests, err)
	}
	staged, c, err := BeginOpen(f, Options{})
	if err != nil {
		t.Fatal(err)
	}
	n := mustNext(t, c)
	again := mustNext(t, c)
	if n != again {
		t.Fatal("need changed while outstanding")
	}
	supply(t, c, f, n)
	m := mustNext(t, c)
	if m.Token <= n.Token || m.Path != h.Manifest.Path {
		t.Fatal("manifest need", m)
	}
	if staged.Generation() != "" {
		t.Fatal("head committed before manifest")
	}
	supply(t, c, f, m)
	if staged.Generation() != "" {
		t.Fatal("supply committed before outer success")
	}
	step, err := c.Next(ctx)
	if err != nil || !step.Done || staged.Generation() != h.Manifest.Digest {
		t.Fatalf("step=%v err=%v", step, err)
	}
	for _, mode := range []string{"wrong", "duplicate", "closed"} {
		t.Run(mode, func(t *testing.T) {
			e, c, _ := BeginOpen(f, Options{})
			n := mustNext(t, c)
			switch mode {
			case "wrong":
				n.Token++
			case "duplicate":
				supply(t, c, f, n)
			case "closed":
				c.Close()
			}
			err := c.Supply(ctx, n, f.files[n.Path], nil)
			if CodeOf(err) != CodeInconsistent || e.Generation() != "" {
				t.Fatalf("supply=%v generation=%s", err, e.Generation())
			}
		})
	}
}

func TestSnapshotRefresh(t *testing.T) {
	ctx := context.Background()
	f, h1, h2 := fixture(t)
	now := time.Date(2026, 11, 2, 19, 0, 0, 0, time.UTC)
	e, err := OpenWith(ctx, f, Options{SnapshotLifetime: 10 * time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	opened := e.opened
	old := e.manifest
	setHead(t, f, h2)
	f.requests = nil
	now = opened.Add(10*time.Minute - time.Nanosecond)
	if err = e.Refresh(ctx); err != nil || len(f.requests) != 0 {
		t.Fatalf("early refresh %v %v", err, f.requests)
	}
	now = opened.Add(10 * time.Minute)
	raw := f.files[h2.Manifest.Path]
	f.files[h2.Manifest.Path] = append([]byte{0}, raw[1:]...)
	err = e.Refresh(ctx)
	if CodeOf(err) != format.CodeDigest || e.Generation() != h1.Manifest.Digest || e.manifest != old || !e.opened.Equal(opened) {
		t.Fatalf("failed refresh changed snapshot: %v", err)
	}
	if len(f.requests) != 2 || f.requests[0].Path != "head.json" || f.requests[1].Path != h2.Manifest.Path {
		t.Fatal("refresh request order", f.requests)
	}
	f.files[h2.Manifest.Path] = raw
	f.requests = nil
	sampled := now
	f.callback = func(string) { now = now.Add(time.Second) }
	if err = e.Refresh(ctx); err != nil || e.Generation() != h2.Manifest.Digest || !e.opened.Equal(sampled) {
		t.Fatalf("refresh=%v time=%v want=%v", err, e.opened, sampled)
	}
	f.callback = nil
	current := e.manifest
	f.requests = nil
	now = e.opened.Add(10 * time.Minute)
	if err = e.Refresh(ctx); err != nil || e.manifest != current || len(f.requests) != 1 || f.requests[0].Path != "head.json" {
		t.Fatalf("same generation refresh=%v requests=%v", err, f.requests)
	}
	f.requests = nil
	fixed, err := Open(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	f.requests = nil
	if err = fixed.Refresh(ctx); err != nil || len(f.requests) != 0 {
		t.Fatalf("unexpiring refresh=%v", err)
	}
}

func TestSnapshotInterruption(t *testing.T) {
	ctx := context.Background()
	f, h1, h2 := fixture(t)
	for _, stage := range []string{"advance", "supply", "fetch"} {
		t.Run(stage, func(t *testing.T) {
			cancelled, cancel := context.WithCancel(ctx)
			defer cancel()
			e, c, _ := BeginOpen(f, Options{})
			var err error
			switch stage {
			case "advance":
				cancel()
				_, err = c.Next(cancelled)
			case "supply":
				n := mustNext(t, c)
				cancel()
				err = c.Supply(cancelled, n, f.files[n.Path], nil)
			case "fetch":
				f.callback = func(string) { cancel() }
				err = c.run(cancelled)
				f.callback = nil
			}
			if !errors.Is(err, context.Canceled) || e.Generation() != "" {
				t.Fatalf("cancel=%v generation=%s", err, e.Generation())
			}
		})
	}
	e, c, _ := BeginOpen(f, Options{})
	stale := mustNext(t, c)
	replacement := e.start(false)
	newNeed := mustNext(t, replacement)
	if newNeed.Token <= stale.Token {
		t.Fatal("token reused")
	}
	if err := c.Supply(ctx, stale, f.files[stale.Path], nil); CodeOf(err) != CodeInconsistent {
		t.Fatalf("replaced supply=%v", err)
	}
	if err := replacement.run(ctx); err != nil || e.Generation() != h1.Manifest.Digest {
		t.Fatalf("newer open=%v", err)
	}
	// A fetch callback can synchronously complete a newer operation.
	e, c, _ = BeginOpen(f, Options{})
	f.callback = func(string) {
		f.callback = nil
		setHead(t, f, h2)
		if err := e.start(false).run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	err := c.run(ctx)
	if CodeOf(err) != CodeInconsistent || e.Generation() != h2.Manifest.Digest {
		t.Fatalf("reentrant fetch=%v generation=%s", err, e.Generation())
	}
	// The configured clock is a callback too: it cannot re-open under the old cursor.
	setHead(t, f, h1)
	e, c, _ = BeginOpen(f, Options{})
	e.options.Now = func() time.Time {
		e.options.Now = time.Now
		setHead(t, f, h2)
		if err := e.start(false).run(ctx); err != nil {
			t.Fatal(err)
		}
		return time.Now()
	}
	err = c.run(ctx)
	if CodeOf(err) != CodeInconsistent || e.Generation() != h2.Manifest.Digest {
		t.Fatalf("reentrant clock=%v generation=%s", err, e.Generation())
	}
	e, c, _ = BeginOpen(f, Options{})
	e.nextToken = ^uint64(0)
	if _, err = c.Next(ctx); CodeOf(err) != CodeInconsistent || e.Generation() != "" {
		t.Fatalf("token exhaustion=%v", err)
	}
}

func TestSnapshotMetadataFailures(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"oversized-head", "oversized-manifest", "bad-head", "missing-manifest", "client", "cancel-before-commit"} {
		t.Run(mode, func(t *testing.T) {
			f, h, _ := fixture(t)
			e, c, _ := BeginOpen(f, Options{})
			var want format.Code
			switch mode {
			case "oversized-head":
				f.files["head.json"] = make([]byte, format.MaxHeadSize+1)
				want = format.CodeSize
			case "oversized-manifest":
				f.files[h.Manifest.Path] = make([]byte, format.MaxManifestStoredSize+1)
				want = format.CodeSize
			case "bad-head":
				f.files["head.json"] = []byte(`{"schema":"other"}`)
				want = format.CodeMalformed
			case "missing-manifest":
				delete(f.files, h.Manifest.Path)
				want = CodeFetch
			case "client":
				h.Client = &format.FileRef{Path: "client/0000000000000000/tsuri.js", Digest: format.Digest(fmt.Sprintf("%x", sha256.Sum256([]byte("client")))), Size: 6}
				setHead(t, f, h)
				want = format.CodeInvalid
			case "cancel-before-commit":
				n := mustNext(t, c)
				supply(t, c, f, n)
				m := mustNext(t, c)
				supply(t, c, f, m)
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				_, err := c.Next(cancelled)
				if !errors.Is(err, context.Canceled) || e.Generation() != "" {
					t.Fatalf("late cancellation=%v", err)
				}
				return
			}
			err := c.run(ctx)
			var se *Error
			if CodeOf(err) != want || !errors.As(err, &se) || se.Path == "" || e.Generation() != "" {
				t.Fatalf("err=%v want=%s generation=%s", err, want, e.Generation())
			}
		})
	}
	if _, err := OpenWith(ctx, &metadataFixture{}, Options{SnapshotLifetime: -1}); CodeOf(err) != format.CodeInvalid {
		t.Fatalf("negative lifetime=%v", err)
	}
}

func TestSnapshotScenarios(t *testing.T) {
	ran := false
	suite := godog.TestSuite{Name: "snapshot", Options: &godog.Options{Format: "progress", Paths: []string{"specs/snapshot.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^two canonical generation manifests$`, func() { ran = false })
		for _, tc := range []struct {
			pattern, name string
			test          func(*testing.T)
		}{
			{`^native and staged readers open the first generation$`, "opening", TestSnapshotOpening},
			{`^an expired reader observes a changed head$`, "refresh", TestSnapshotRefresh},
			{`^cancellation replacement or reentrant callbacks interrupt opening$`, "interruption", TestSnapshotInterruption},
		} {
			s.Step(tc.pattern, func() error {
				ran = t.Run(tc.name, tc.test)
				if !ran {
					return fmt.Errorf("%s assertions failed", tc.name)
				}
				return nil
			})
		}
		check := func() error {
			if !ran {
				return errors.New("snapshot assertion not run")
			}
			return nil
		}
		for _, p := range []string{`^only the head and manifest are requested with bounded limits$`, `^repeated needs and invalid supplies preserve cursor ownership$`, `^failed metadata leaves its old generation and timestamp intact$`, `^successful refresh pins the new generation using the pre-fetch time$`, `^no interrupted cursor replaces newer snapshot metadata$`} {
			s.Step(p, check)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("snapshot scenarios failed")
	}
}
