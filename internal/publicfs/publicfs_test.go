package publicfs

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func sampleDigest(b byte) format.Digest {
	return format.Digest(strings.Repeat(string([]byte{b}), 64))
}

func canonicalTestHead(t *testing.T, fill byte) []byte {
	t.Helper()
	d := sampleDigest(fill)
	raw, err := format.EncodeHead(format.Head{
		Schema:      format.HeadSchema,
		FormatMajor: format.Major,
		Manifest:    format.FileRef{Path: "manifests/" + string(d) + ".cbor.gz", Digest: d, Size: 128},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".tsuri-output-") {
			t.Errorf("leftover temporary file %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPathAllowlist(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pub")
	w, err := Open(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	validObj := "objects/" + string(sampleDigest('a')) + ".cbor.gz"
	validManifest := "manifests/" + string(sampleDigest('b')) + ".cbor.gz"
	for _, p := range []string{validObj, validManifest, "client/0123456789abcdef/tsuri.js"} {
		if err := w.Put(p, []byte("payload")); err != nil {
			t.Fatalf("Put(%q) failed: %v", p, err)
		}
	}

	badPaths := []string{
		"",
		"head.json",
		"../outside",
		"objects/../head.json",
		"objects/short.cbor.gz",
		"objects/" + strings.Repeat("A", 64) + ".cbor.gz",
		"objects/" + string(sampleDigest('a')) + ".json",
		"objects/sub/" + string(sampleDigest('a')) + ".cbor.gz",
		"client",
		"other/" + string(sampleDigest('a')) + ".cbor.gz",
		"client/bad\\name.js",
		"client/bad\x00name.js",
	}
	for _, p := range badPaths {
		if err := w.Put(p, []byte("x")); format.CodeOf(err) != format.CodeInvalid {
			t.Errorf("Put(%q) error = %v, want CodeInvalid", p, err)
		}
		if err := w.Delete(p); format.CodeOf(err) != format.CodeInvalid {
			t.Errorf("Delete(%q) error = %v, want CodeInvalid", p, err)
		}
	}
	if err := w.Put(validObj, nil); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("Put empty payload = %v, want CodeInvalid", err)
	}
	if _, err := w.Read(validObj, 0); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("Read zero limit = %v, want CodeInvalid", err)
	}
	if _, err := w.Read("../outside", 16); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("Read unsafe path = %v, want CodeInvalid", err)
	}
}

func TestPutIdempotentConflictAndFaultCleanup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pub")
	w, err := Open(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	obj := "objects/" + string(sampleDigest('c')) + ".cbor.gz"
	body := []byte("immutable-content")
	if err := w.Put(obj, body); err != nil {
		t.Fatal(err)
	}
	if err := w.Put(obj, body); err != nil {
		t.Fatalf("idempotent Put failed: %v", err)
	}
	if err := w.Put(obj, []byte("tampered")); format.CodeOf(err) != format.CodeDigest {
		t.Fatalf("conflicting Put = %v, want CodeDigest", err)
	}
	got, err := w.Read(obj, uint32(len(body)))
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("Read = %q, %v; want %q", got, err, body)
	}
	if _, err := w.Read(obj, uint32(len(body)-1)); format.CodeOf(err) != format.CodeSize {
		t.Fatalf("Read below size = %v, want CodeSize", err)
	}
	assertNoTemps(t, dir)

	boom := errors.New("injected fault")
	for _, stage := range []string{"immutable-created", "immutable-written", "immutable-synced"} {
		targetDir := filepath.Join(t.TempDir(), stage)
		fw, err := Open(context.Background(), targetDir, func(ev string) error {
			if ev == stage {
				return boom
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		err = fw.Put(obj, body)
		_ = fw.Close()
		if !errors.Is(err, boom) {
			t.Fatalf("stage %s: got %v, want %v", stage, err, boom)
		}
		if _, statErr := os.Stat(filepath.Join(targetDir, filepath.FromSlash(obj))); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("stage %s left partial target file: %v", stage, statErr)
		}
		assertNoTemps(t, targetDir)
	}
}

func TestSymlinkRejection(t *testing.T) {
	base := t.TempDir()
	secret := filepath.Join(base, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "pub")
	w, err := Open(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if err := os.Symlink(secret, filepath.Join(dir, "head.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Read("head.json", 64); format.CodeOf(err) != format.CodeSize {
		t.Fatalf("Read symlink head = %v, want CodeSize", err)
	}
	if _, err := w.ReplaceHead(nil); format.CodeOf(err) != format.CodeInvalid {
		t.Fatalf("ReplaceHead(nil) on symlink = %v, want CodeInvalid", err)
	}
}

func TestReplaceHeadDeleteAndLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pub")
	w, err := Open(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	headA := canonicalTestHead(t, '1')
	headB := canonicalTestHead(t, '2')
	if !CanonicalHead(headA) || CanonicalHead(append(slices.Clone(headA), '\n')) || CanonicalHead([]byte("{}")) {
		t.Fatal("CanonicalHead classification mismatch")
	}

	applied, err := w.ReplaceHead(headA)
	if err != nil || !applied {
		t.Fatalf("initial ReplaceHead = (%v, %v), want (true, nil)", applied, err)
	}
	applied, err = w.ReplaceHead(headA)
	if err != nil || applied {
		t.Fatalf("identical ReplaceHead = (%v, %v), want (false, nil)", applied, err)
	}
	applied, err = w.ReplaceHead(headB)
	if err != nil || !applied {
		t.Fatalf("updated ReplaceHead = (%v, %v), want (true, nil)", applied, err)
	}
	got, err := w.Read("head.json", format.MaxHeadSize)
	if err != nil || !bytes.Equal(got, headB) {
		t.Fatalf("Read head.json = %q, %v", got, err)
	}
	applied, err = w.ReplaceHead(nil)
	if err != nil || !applied {
		t.Fatalf("remove ReplaceHead = (%v, %v), want (true, nil)", applied, err)
	}
	applied, err = w.ReplaceHead(nil)
	if err != nil || applied {
		t.Fatalf("second remove ReplaceHead = (%v, %v), want (false, nil)", applied, err)
	}

	// A fault after rename still reports applied == true because the new head is visible.
	boom := errors.New("post-rename fault")
	fw, err := Open(context.Background(), filepath.Join(t.TempDir(), "fault-head"), func(ev string) error {
		if ev == "head-renamed" {
			return boom
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fw.Close()
	applied, err = fw.ReplaceHead(headA)
	if !applied || !errors.Is(err, boom) {
		t.Fatalf("post-rename fault = (%v, %v), want (true, %v)", applied, err, boom)
	}

	obj := "objects/" + string(sampleDigest('d')) + ".cbor.gz"
	if err := w.Put(obj, []byte("delete-me")); err != nil {
		t.Fatal(err)
	}
	if err := w.Delete(obj); err != nil {
		t.Fatal(err)
	}
	if err := w.Delete(obj); err != nil {
		t.Fatalf("idempotent Delete missing = %v", err)
	}
	assertNoTemps(t, dir)

	unlock, err := w.Lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := w.Lock(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("concurrent Lock = %v, want DeadlineExceeded", err)
	}
	unlock()
}

func TestPutBatchPreservesExistingAndSyncsPerDirectory(t *testing.T) {
	var syncs int
	dir := filepath.Join(t.TempDir(), "batch")
	w, err := Open(context.Background(), dir, func(ev string) error {
		if ev == "immutable-directory-synced" {
			syncs++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	p1 := "objects/" + string(sampleDigest('1')) + ".cbor.gz"
	p2 := "objects/" + string(sampleDigest('2')) + ".cbor.gz"
	m1 := "manifests/" + string(sampleDigest('3')) + ".cbor.gz"
	written, totalBytes, err := w.PutBatch([]BatchFile{
		{Path: p1, Bytes: []byte("one")},
		{Path: p2, Bytes: []byte("two-bytes")},
		{Path: m1, Bytes: []byte("manifest")},
	})
	if err != nil || written != 3 || totalBytes != int64(len("one")+len("two-bytes")+len("manifest")) {
		t.Fatalf("PutBatch initial = (%d, %d, %v)", written, totalBytes, err)
	}
	if syncs != 1 {
		t.Fatalf("batch directory sync events = %d, want 1", syncs)
	}
	if !w.HasObject(p1, 3) || w.HasObject(p1, 4) {
		t.Fatal("HasObject size check mismatch")
	}

	oldTime := time.Date(2021, 1, 2, 3, 4, 5, 0, time.UTC)
	fullP1 := filepath.Join(dir, filepath.FromSlash(p1))
	if err := os.Chtimes(fullP1, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	written, totalBytes, err = w.PutBatch([]BatchFile{{Path: p1, Bytes: []byte("one")}})
	if err != nil || written != 0 || totalBytes != 0 {
		t.Fatalf("PutBatch existing = (%d, %d, %v), want (0, 0, nil)", written, totalBytes, err)
	}
	st, err := os.Stat(fullP1)
	if err != nil || !st.ModTime().Equal(oldTime) {
		t.Fatalf("PutBatch touched existing mtime: got %v, want %v", st.ModTime(), oldTime)
	}
}
