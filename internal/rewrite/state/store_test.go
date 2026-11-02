package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

var ctx = context.Background()

func hashText(s string) format.Digest {
	h := sha256.Sum256([]byte(s))
	return format.Digest(hex.EncodeToString(h[:]))
}
func pointerFixture(t testing.TB, revision uint64) Pointer {
	t.Helper()
	_, manifest, e := format.Encode(format.Manifest{Lineage: "lineage", Revision: revision, Analyser: format.Analyser, Ranking: format.Ranking})
	if e != nil {
		t.Fatal(e)
	}
	return Pointer{Schema: PointerSchema, Lineage: "lineage", Revision: revision, Analyser: format.Analyser, Config: Config{FormatMinor: format.Minor}, Docs: Root{Role: format.RoleDocs}, Keys: Root{Role: format.RoleKeys}, URLs: Root{Role: format.RoleKeys}, Intervals: Root{Role: format.RoleIntervals}, Manifest: manifest, HeadTag: hashText(fmt.Sprintf("head-%d", revision))}
}
func freshStore(t *testing.T, options ...Option) *Store {
	t.Helper()
	base := t.TempDir()
	s, e := Open(filepath.Join(base, "private"), filepath.Join(base, "public"), options...)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func receiptFor(j Journal) Receipt {
	return Receipt{Lineage: j.Lineage, Revision: j.Revision, ParentManifest: j.ParentManifest, Manifest: j.Manifest.Digest, HeadTag: j.HeadTag, Verified: true, VerifiedAt: fmt.Sprintf("2026-11-02T01:00:%02dZ", j.Revision)}
}
func prepareFixture(t *testing.T, s *Store, p Pointer) Receipt {
	t.Helper()
	var receipt Receipt
	e := s.WithLock(ctx, func(tx *Locked) error {
		parent, e := tx.Root()
		if e != nil {
			return e
		}
		if e = tx.WriteCandidate(p); e != nil {
			return e
		}
		candidate, e := tx.Candidate()
		if e != nil {
			return e
		}
		j, e := NewJournal(parent, *candidate, "parent-host-etag")
		if e != nil {
			return e
		}
		j.Phase = PhaseVisible
		if e = tx.WriteJournal(j); e != nil {
			return e
		}
		receipt = receiptFor(j)
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return receipt
}
func commitFixture(t *testing.T, s *Store, p Pointer) {
	t.Helper()
	r := prepareFixture(t, s, p)
	if e := s.WithLock(ctx, func(tx *Locked) error {
		if e := tx.RecordVerified(r); e != nil {
			return e
		}
		return tx.Commit(r)
	}); e != nil {
		t.Fatal(e)
	}
}
func TestStateModels(t *testing.T) {
	p := pointerFixture(t, 1)
	encoded, e := EncodePointer(p)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(encoded, []byte("\n")) {
		t.Fatal("pointer is not compact")
	}
	round, e := DecodePointer(encoded, false)
	if e != nil {
		t.Fatal(e)
	}
	other, _ := EncodePointer(round)
	if !bytes.Equal(encoded, other) {
		t.Fatal("pointer JSON changed bytes")
	}
	for _, bad := range [][]byte{append(encoded, []byte(` {}`)...), bytes.Replace(encoded, []byte(`"lineage":"lineage"`), []byte(`"lineage":"lineage","lineage":"other"`), 1), bytes.Replace(encoded, []byte(`"schema":"tsuri-state-2"`), []byte(`"schema":"bad"`), 1), bytes.Replace(encoded, []byte(`"analyser":"`+format.Analyser+`"`), []byte(`"analyser":"bad"`), 1), []byte(`null`), bytes.Repeat([]byte(" "), PointerLimit+1)} {
		if _, e = DecodePointer(bad, false); CodeOf(e) != CodeCorruptState {
			t.Errorf("bad pointer accepted: %v", e)
		}
	}
	broken := p
	broken.Keys.Role = format.RoleDocs
	if _, e = EncodePointer(broken); CodeOf(e) != CodeCorruptState {
		t.Fatal("root role accepted", e)
	}
}
func TestStoreCommitAndIdentity(t *testing.T) {
	s := freshStore(t)
	if root, e := s.Root(ctx); e != nil || root != nil {
		t.Fatal("missing root", root, e)
	}
	if candidate, e := s.Candidate(ctx); e != nil || candidate != nil {
		t.Fatal("missing read-only candidate", candidate, e)
	}
	if journal, e := s.Journal(ctx); e != nil || journal != nil {
		t.Fatal("missing read-only journal", journal, e)
	}
	if _, e := os.Stat(s.Dir()); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("read-only open created persistent state", e)
	}
	first := pointerFixture(t, 1)
	commitFixture(t, s, first)
	root, e := s.Root(ctx)
	if e != nil || root == nil || root.Pointer.Revision != 1 || len(root.Pointer.Retained) != 1 {
		t.Fatal("first commit", root, e)
	}
	parentDigest := root.Digest
	second := pointerFixture(t, 2)
	r := prepareFixture(t, s, second)
	unchanged, _ := s.Root(ctx)
	if unchanged.Digest != parentDigest {
		t.Fatal("prepare changed root")
	}
	if e = s.WithLock(ctx, func(tx *Locked) error {
		bad := r
		bad.DryRun = true
		if e := tx.RecordVerified(bad); CodeOf(e) != CodeInvalidReceipt {
			t.Fatalf("dry-run promoted: %v", e)
		}
		if e := tx.Commit(r); CodeOf(e) != CodeInvalidReceipt {
			t.Fatalf("unverified journal promoted: %v", e)
		}
		if e := tx.RecordVerified(r); e != nil {
			return e
		}
		wrong := r
		wrong.Manifest = hashText("wrong")
		if e := tx.Commit(wrong); CodeOf(e) != CodeInvalidReceipt {
			t.Fatalf("wrong receipt promoted: %v", e)
		}
		return tx.Commit(r)
	}); e != nil {
		t.Fatal(e)
	}
	root, e = s.Root(ctx)
	if e != nil || root.Pointer.Revision != 2 || len(root.Pointer.Retained) != 2 || root.Pointer.Retained[0].SupersededAt != r.VerifiedAt || root.Pointer.Retained[1].PublishedAt != r.VerifiedAt {
		t.Fatal("retention promotion", root, e)
	}
	if e = s.WithLock(ctx, func(tx *Locked) error {
		j, e := tx.Journal()
		if e != nil {
			return e
		}
		candidate, e := tx.Candidate()
		if j != nil || candidate != nil {
			t.Fatal("commit left pending files")
		}
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
func TestStorePathAndObjectSafety(t *testing.T) {
	base := t.TempDir()
	public := filepath.Join(base, "public")
	if e := os.Mkdir(public, 0700); e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(base, "alias")
	if e := os.Symlink(public, alias); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{public, filepath.Join(public, "private"), filepath.Join(alias, "nested")} {
		if _, e := Open(path, public); CodeOf(e) != CodeInvalidPlan {
			t.Errorf("inside output accepted: %s %v", path, e)
		}
	}
	s := freshStore(t)
	stored, d, e := format.Encode(format.KeyLeaf{Rows: []format.KeyRow{{SourceKey: "a", DocID: 0}}})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(tx *Locked) error {
		if e := tx.PutObject(stored, d); e != nil {
			return e
		}
		return tx.PutObject(stored, d)
	}); e != nil {
		t.Fatal(e)
	}
	got, e := s.Fetch(ctx, d)
	if e != nil || !bytes.Equal(got, stored) {
		t.Fatal("object round trip", e)
	}
	object := filepath.Join(s.Dir(), "objects", string(d.Digest)+".cbor.gz")
	if e = os.WriteFile(object, []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.WithLock(ctx, func(tx *Locked) error { return tx.PutObject(stored, d) }); CodeOf(e) != CodeCorruptState {
		t.Fatal("corrupt object silently replaced", e)
	}
	if e = os.Remove(object); e != nil {
		t.Fatal(e)
	}
	outside := filepath.Join(base, "outside")
	if e = os.WriteFile(outside, []byte("preserve"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(outside, object); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Fetch(ctx, d); CodeOf(e) != CodeCorruptState {
		t.Fatal("object symlink followed", e)
	}
	b, _ := os.ReadFile(outside)
	if string(b) != "preserve" {
		t.Fatal("outside file changed")
	}
	if e = os.WriteFile(filepath.Join(s.Dir(), "root.json"), bytes.Repeat([]byte(" "), PointerLimit+1), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Root(ctx); CodeOf(e) != CodeCorruptState {
		t.Fatal("oversized root accepted", e)
	}
}
func TestStoreSharedLockCancellationAndToken(t *testing.T) {
	s := freshStore(t)
	other, e := Open(s.Dir(), filepath.Join(t.TempDir(), "public"))
	if e != nil {
		t.Fatal(e)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var stale *Locked
	done := make(chan error, 1)
	go func() {
		done <- s.WithLock(ctx, func(tx *Locked) error { stale = tx; close(entered); <-release; return nil })
	}()
	<-entered
	timeout, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	called := false
	if e = other.WithLock(timeout, func(*Locked) error { called = true; return nil }); !errors.Is(e, context.DeadlineExceeded) || called {
		t.Fatal("process-shared lock bypassed", e)
	}
	close(release)
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	if _, e = stale.Root(); CodeOf(e) != CodeInvalidPlan {
		t.Fatal("expired transaction accepted", e)
	}
	var wg sync.WaitGroup
	var guard sync.Mutex
	active := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := other.WithLock(ctx, func(*Locked) error {
				guard.Lock()
				active++
				if active != 1 {
					t.Error("overlapping locks")
				}
				guard.Unlock()
				time.Sleep(time.Millisecond)
				guard.Lock()
				active--
				guard.Unlock()
				return nil
			}); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
}
func TestStorePrivateTreeAccess(t *testing.T) {
	s := freshStore(t)
	if e := s.WithLock(ctx, func(tx *Locked) error {
		c := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
		item, e := c.Item(format.KeyRow{SourceKey: "a", DocID: 7})
		if e != nil {
			return e
		}
		built, e := tree.Build(ctx, c, []tree.Item{item})
		if e != nil {
			return e
		}
		for _, o := range built.Objects {
			if e = tx.PutObject(o.Stored, o.Descriptor); e != nil {
				return e
			}
		}
		row, found, e := tree.Lookup(ctx, s.Fetch, c, built.Root, format.TextKey("a"))
		if e != nil || !found {
			return fmt.Errorf("private key lookup: %v", e)
		}
		value, e := c.Value(row)
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(value, format.KeyRow{SourceKey: "a", DocID: 7}) {
			t.Fatal(value)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
func TestStoreJournalLimits(t *testing.T) {
	s := freshStore(t)
	prepareFixture(t, s, pointerFixture(t, 1))
	if e := s.WithLock(ctx, func(tx *Locked) error {
		j, e := tx.Journal()
		if e != nil {
			return e
		}
		j.ParentETag = strings.Repeat("x", JournalLimit)
		if e = tx.WriteJournal(*j); CodeOf(e) != CodeCorruptState {
			t.Fatal("oversized journal accepted", e)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(s.Dir(), "journal.json"), []byte(`{"schema":"bad"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := s.WithLock(ctx, func(*Locked) error { t.Fatal("corrupt journal passed Settle"); return nil }); CodeOf(e) != CodeCorruptState {
		t.Fatal(e)
	}
}
