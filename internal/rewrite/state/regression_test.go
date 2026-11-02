package state

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestStoreRejectsOutputInsideStore(t *testing.T) {
	base := t.TempDir()
	private := filepath.Join(base, "private")
	for _, output := range []string{private, filepath.Join(private, "objects"), filepath.Join(private, "nested", "public")} {
		if _, e := Open(private, output); CodeOf(e) != CodeInvalidPlan {
			t.Fatalf("overlap accepted: output=%s error=%v", output, e)
		}
	}
}
func TestStateRejectsUnaccountedIDs(t *testing.T) {
	p := pointerFixture(t, 1)
	p.IDs.Next = 1
	if _, e := EncodePointer(p); CodeOf(e) != CodeCorruptState {
		t.Fatal("issued ID neither live nor quarantined was accepted", e)
	}
}
func TestStateRejectsUnissuedDocRange(t *testing.T) {
	p := pointerFixture(t, 1)
	d := format.Descriptor{Kind: format.KindDocLeaf, Digest: hashText("docs"), StoredSize: 1, DecodedSize: 1}
	p.Docs = Root{Role: format.RoleDocs, Level: 1, Entries: []format.Entry{{Low: format.IDKey(1), High: format.IDKey(1), Child: d, Count: 1}}}
	d.Kind, d.Digest = format.KindKeyLeaf, hashText("keys")
	p.Keys = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: format.TextKey("a"), High: format.TextKey("a"), Child: d, Count: 1}}}
	p.URLs = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: format.TextKey("/a"), High: format.TextKey("/a"), Child: d, Count: 1}}}
	p.IDs.Next = 1
	if _, e := EncodePointer(p); CodeOf(e) != CodeCorruptState {
		t.Fatal("root range beyond issued IDs was accepted", e)
	}
}
func TestStateRetentionChronology(t *testing.T) {
	p := pointerFixture(t, 2)
	prior := pointerFixture(t, 1)
	p.Retained = []Generation{{Revision: 1, Manifest: prior.Manifest, Docs: prior.Docs, Keys: prior.Keys, URLs: prior.URLs, PublishedAt: "2026-11-02T01:00:00Z", SupersededAt: "2026-11-02T00:59:59Z"}, {Revision: 2, Manifest: p.Manifest, Docs: p.Docs, Keys: p.Keys, URLs: p.URLs, PublishedAt: "2026-11-02T01:00:01Z"}}
	if e := p.Validate(true); CodeOf(e) != CodeCorruptState {
		t.Fatal("negative generation lifetime accepted", e)
	}
	p.Retained[0].SupersededAt = "2026-11-02T01:00:02Z"
	if e := p.Validate(true); CodeOf(e) != CodeCorruptState {
		t.Fatal("overlapping retained lifetimes accepted", e)
	}
}
func TestStoreCancellationDuringSettle(t *testing.T) {
	var cancel context.CancelFunc
	cancelOnSync := false
	s := freshStore(t, WithFaultHook(func(event Event) error {
		if cancelOnSync && event.Operation == "directory-synced" && event.Path == "root.json" {
			cancel()
		}
		return nil
	}))
	commitFixture(t, s, pointerFixture(t, 1))
	cancelled, c := context.WithCancel(ctx)
	cancel = c
	defer cancel()
	cancelOnSync = true
	called := false
	e := s.WithLock(cancelled, func(*Locked) error { called = true; return nil })
	if !errors.Is(e, context.Canceled) || called {
		t.Fatalf("cancelled Settle invoked callback=%v: %v", called, e)
	}
}
