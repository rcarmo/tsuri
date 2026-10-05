package search

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func TestSnapshotCursorSupplyErrors(t *testing.T) {
	for _, mode := range []string{"fetch", "cancel", "head", "manifest"} {
		t.Run(mode, func(t *testing.T) {
			h, b := snapshotFixture(t, 1, nil)
			e := &Engine{}
			c := newSnapshotCursor(e, snapshotOpen, format.FileRef{})
			n := cursorNeed(t, c, "head.json", format.MaxHeadSize)
			payload := snapshotJSON(t, h)
			if mode == "manifest" {
				if err := c.supply(context.Background(), n, payload, nil); err != nil {
					t.Fatal(err)
				}
				n = cursorNeed(t, c, h.Manifest.Path, format.MaxManifestSize)
				payload = append([]byte(nil), b...)
				payload[len(payload)-1] ^= 1
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var cause, fetchErr error
			code := CodeFetch
			switch mode {
			case "fetch":
				fetchErr = errors.New("metadata transport")
				cause = fetchErr
			case "cancel":
				cancel()
				cause = context.Canceled
			case "head":
				payload = []byte("{")
				code = format.CodeMalformed
			case "manifest":
				code = format.CodeDigest
			}
			err := c.supply(ctx, n, payload, fetchErr)
			boundaryError(t, err, code, n.Path)
			if cause != nil && !errors.Is(err, cause) {
				t.Fatal("lost cause")
			}
			cursorSticky(t, c, err, n)
			if c.head != (format.Head{}) || c.manifest != nil || c.waiting || c.need != (metadataNeed{}) || e.activeSnapshot != nil || e.manifest != nil {
				t.Fatal("failure retained candidate or committed metadata")
			}
		})
	}
}

func TestSnapshotCursorManifestOnlyWithClient(t *testing.T) {
	refs, err := format.ClientRefs([]format.ClientFile{
		{Name: "core.wasm", Data: []byte("core")}, {Name: "tsuri.js", Data: []byte("entry")},
		{Name: "wasm_exec.js", Data: []byte("exec")}, {Name: "worker.js", Data: []byte("worker")},
	})
	if err != nil {
		t.Fatal(err)
	}
	h, b := snapshotFixture(t, 1, func(m *format.Manifest) { m.Client = refs })
	e := &Engine{}
	c := newSnapshotCursor(e, snapshotManifest, h.Manifest)
	n := cursorNeed(t, c, h.Manifest.Path, format.MaxManifestSize)
	if err := c.supply(context.Background(), n, b, nil); err != nil {
		t.Fatal(err)
	}
	step, err := c.next(context.Background())
	if err != nil || !step.Done || len(e.manifest.Client) != len(refs) || e.head.Client != nil {
		t.Fatal("manifest-only rejected absent head client", err)
	}
	// An ordinary open of the same bytes must check the real head client.
	other := newSnapshotCursor(&Engine{}, snapshotOpen, format.FileRef{})
	n = cursorNeed(t, other, "head.json", format.MaxHeadSize)
	if err := other.supply(context.Background(), n, snapshotJSON(t, h), nil); err != nil {
		t.Fatal(err)
	}
	n = cursorNeed(t, other, h.Manifest.Path, format.MaxManifestSize)
	if err := other.supply(context.Background(), n, b, nil); err != nil {
		t.Fatal(err)
	}
	_, err = other.next(context.Background())
	boundaryError(t, err, format.CodeDescriptor, "head.json")
}

func TestSnapshotCursorSameManifestClientCheck(t *testing.T) {
	h, b := snapshotFixture(t, 1, nil)
	f := snapshotFetcher(t, h, b)
	now := time.Unix(100, 0)
	e, err := OpenWith(context.Background(), f, Options{SnapshotLifetime: time.Second, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	snapshotSeed(e)
	unchanged := snapshotUnchanged(t, e)
	refs, err := format.ClientRefs([]format.ClientFile{
		{Name: "core.wasm", Data: []byte("core")}, {Name: "tsuri.js", Data: []byte("entry")},
		{Name: "wasm_exec.js", Data: []byte("exec")}, {Name: "worker.js", Data: []byte("worker")},
	})
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := format.ClientEntryRef(refs)
	h.Client = &entry
	now = now.Add(time.Second)
	c := newSnapshotCursor(e, snapshotRefresh, format.FileRef{})
	n := cursorNeed(t, c, "head.json", format.MaxHeadSize)
	if err := c.supply(context.Background(), n, snapshotJSON(t, h), nil); err != nil {
		t.Fatal(err)
	}
	step, err := c.next(context.Background())
	boundaryError(t, err, format.CodeDescriptor, "head.json")
	if step.Need != nil {
		t.Fatal("same manifest requested bytes")
	}
	unchanged()
}
