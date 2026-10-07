package index

import (
	"context"
	"gitea.local/rcarmo/tsuri/format"
	"testing"
)

func TestNumericDirectoryDelta(t *testing.T) {
	ctx := context.Background()
	files := map[string][]byte{}
	reads := 0
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { reads++; return files[d.Path()], nil }
	entry := func(id uint32) format.DirEntry {
		leaf := &format.PostingsLeaf{Analyser: "v", Profile: "en", Terms: []format.TermPostings{{Key: "x", Surfaces: []string{"x"}, Docs: []format.DocPosting{{DocDelta: id, WordCount: 1, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}}}}
		b, d, e := format.Encode(leaf)
		if e != nil {
			t.Fatal(e)
		}
		files[d.Path()] = b
		return format.DirEntry{Low: DocKey(id), High: DocKey(id), Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
	}
	changes := map[uint32]*format.DirEntry{}
	for _, id := range []uint32{0, 1, 100, 10000} {
		e := entry(id)
		changes[id] = &e
	}
	first, err := UpdateNumericDirectory(ctx, format.Descriptor{}, changes, 16, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range first.Files {
		files[p] = b
	}
	reads = 0
	e := entry(2)
	second, err := UpdateNumericDirectory(ctx, first.Root, map[uint32]*format.DirEntry{2: &e, 1: nil}, 16, source)
	if err != nil {
		t.Fatal(err)
	}
	if reads > 8 {
		t.Fatalf("broad read %d", reads)
	}
	for p, b := range second.Files {
		files[p] = b
	}
	delete(changes, 1)
	changes[2] = &e
	full, err := UpdateNumericDirectory(ctx, format.Descriptor{}, changes, 16, source)
	if err != nil || full.Root != second.Root {
		t.Fatal("delta differs from full radix build")
	}
	no, err := UpdateNumericDirectory(ctx, second.Root, map[uint32]*format.DirEntry{2: &e}, 16, source)
	if err != nil || no.Root != second.Root || len(no.Files) != 0 {
		t.Fatal("no-op changed directory")
	}
	if _, err = UpdateNumericDirectory(ctx, second.Root, map[uint32]*format.DirEntry{3: &e}, 16, source); err == nil {
		t.Fatal("mismatched lower bound accepted")
	}
	bad := func(context.Context, format.Descriptor) ([]byte, error) { return []byte("bad"), nil }
	if _, err = UpdateNumericDirectory(ctx, second.Root, map[uint32]*format.DirEntry{2: nil}, 16, bad); err == nil {
		t.Fatal("corrupt parent accepted")
	}
}
