package search

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestSnapshotClockAndFailedSameManifestClient(t *testing.T) {
	ctx := context.Background()
	f, h, _ := fixture(t)
	now := time.Date(2026, 11, 2, 19, 0, 0, 0, time.UTC)
	f.callback = func(string) { now = now.Add(time.Second) }
	e, err := OpenWith(ctx, f, Options{SnapshotLifetime: time.Minute, Now: func() time.Time { return now }})
	if err != nil || !e.opened.Equal(now) {
		t.Fatalf("initial timestamp=%v current=%v err=%v", e.opened, now, err)
	}
	f.callback = nil
	opened, manifest := e.opened, e.manifest
	h.Client = &format.FileRef{Path: "client/0000000000000000/tsuri.js", Digest: h.Manifest.Digest, Size: 1}
	setHead(t, f, h)
	now = now.Add(time.Minute)
	f.requests = nil
	err = e.Refresh(ctx)
	if CodeOf(err) != format.CodeInvalid || e.manifest != manifest || !e.opened.Equal(opened) || e.head.Client != nil || len(f.requests) != 1 {
		t.Fatalf("incompatible unchanged head committed: err=%v requests=%v", err, f.requests)
	}
	h.Client = nil
	setHead(t, f, h)
	c := e.BeginRefresh()
	n := mustNext(t, c)
	supply(t, c, f, n)
	next, err := c.Next(ctx)
	if err != nil || !next.Done {
		t.Fatalf("same generation retry %v %v", next, err)
	}
	oldToken := n.Token
	now = now.Add(time.Minute)
	replacement := e.BeginRefresh()
	newNeed := mustNext(t, replacement)
	if newNeed.Token <= oldToken {
		t.Fatal("supply sequence reset after refresh")
	}
	if err = c.Supply(ctx, n, f.files[n.Path], nil); CodeOf(err) != CodeInconsistent {
		t.Fatalf("completed supply=%v", err)
	}
	if err = replacement.run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotSupplyOwnershipAndErrors(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"path", "limit", "foreign", "fetch-error"} {
		t.Run(mode, func(t *testing.T) {
			f, _, _ := fixture(t)
			e, c, _ := BeginOpen(f, Options{})
			n := mustNext(t, c)
			bad := n
			var fetchErr error
			switch mode {
			case "path":
				bad.Path = "other.json"
			case "limit":
				bad.Limit--
			case "foreign":
				_, other, _ := BeginOpen(f, Options{})
				bad = mustNext(t, other)
			case "fetch-error":
				fetchErr = errors.New("host unavailable")
			}
			err := c.Supply(ctx, bad, f.files[n.Path], fetchErr)
			want := CodeInconsistent
			if mode == "fetch-error" {
				want = CodeFetch
			}
			if CodeOf(err) != want || e.Generation() != "" {
				t.Fatalf("supply=%v generation=%s", err, e.Generation())
			}
			if _, again := c.Next(ctx); again != err {
				t.Fatalf("terminal error changed: %v / %v", err, again)
			}
		})
	}
	// The host can reuse or mutate its response buffer after Supply returns.
	f, h, _ := fixture(t)
	e, c, _ := BeginOpen(f, Options{})
	n := mustNext(t, c)
	raw := append([]byte(nil), f.files[n.Path]...)
	if err := c.Supply(ctx, n, raw, nil); err != nil {
		t.Fatal(err)
	}
	clear(raw)
	m := mustNext(t, c)
	raw = append([]byte(nil), f.files[m.Path]...)
	if err := c.Supply(ctx, m, raw, nil); err != nil {
		t.Fatal(err)
	}
	clear(raw)
	step, err := c.Next(ctx)
	if err != nil || !step.Done || e.Generation() != h.Manifest.Digest || e.manifest.Lineage != "snapshots" {
		t.Fatalf("supply aliases caller bytes: %v", err)
	}
}

func FuzzSnapshotSupply(f *testing.F) {
	f.Add([]byte(`{}`), false)
	f.Add([]byte(`{"schema":"tsuri-head-v1"}`), true)
	f.Fuzz(func(t *testing.T, raw []byte, asManifest bool) {
		if len(raw) > format.MaxManifestStoredSize+1 {
			return
		}
		fixture, h, _ := fixture(t)
		e, c, err := BeginOpen(fixture, Options{})
		if err != nil {
			t.Fatal(err)
		}
		n := mustNext(t, c)
		if asManifest {
			supply(t, c, fixture, n)
			n = mustNext(t, c)
		}
		err = c.Supply(context.Background(), n, raw, nil)
		if err != nil {
			if e.Generation() != "" {
				t.Fatal("failed supply committed metadata")
			}
			return
		}
		step, err := c.Next(context.Background())
		if err != nil {
			if e.Generation() != "" {
				t.Fatal("failed advance committed metadata")
			}
			return
		}
		if step.Done && e.Generation() != h.Manifest.Digest && asManifest {
			t.Fatal("supplied bytes changed head binding")
		}
	})
}
