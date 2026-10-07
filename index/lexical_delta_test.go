package index

import (
	"context"
	"gitea.local/rcarmo/tsuri/format"
	"strings"
	"testing"
)

func TestLexicalDirectoryDelta(t *testing.T) {
	ctx := context.Background()
	files := map[string][]byte{}
	reads := 0
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { reads++; return files[d.Path()], nil }
	descriptor := format.Descriptor{Kind: format.KindPostingsRoot, Digest: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", StoredSize: 10, DecodedSize: 10}
	changes := map[string]*format.Descriptor{"fish": &descriptor, "fishing": &descriptor, "river": &descriptor, "garça": &descriptor}
	first, err := UpdateLexicalDirectory(ctx, format.Descriptor{}, changes, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range first.Files {
		files[p] = b
	}
	reads = 0
	second, err := UpdateLexicalDirectory(ctx, first.Root, map[string]*format.Descriptor{"fish": nil, "fisher": &descriptor}, source)
	if err != nil || reads > 8 {
		t.Fatalf("paths %d %v", reads, err)
	}
	for p, b := range second.Files {
		files[p] = b
	}
	delete(changes, "fish")
	changes["fisher"] = &descriptor
	full, err := UpdateLexicalDirectory(ctx, format.Descriptor{}, changes, source)
	if err != nil || full.Root != second.Root {
		t.Fatal("full trie root mismatch")
	}
	no, err := UpdateLexicalDirectory(ctx, second.Root, map[string]*format.Descriptor{"fisher": &descriptor}, source)
	if err != nil || no.Root != second.Root || len(no.Files) != 0 {
		t.Fatal("noop changed trie")
	}
	// Traverse the existing public directory format exactly/prefix-wise.
	var keys []string
	var visit func(format.Descriptor, string) error
	visit = func(d format.Descriptor, prefix string) error {
		r, e := format.DecodeRecord(d, files[d.Path()])
		if e != nil {
			return e
		}
		for _, entry := range r.(*format.Directory).Entries {
			if entry.High < prefix || entry.Low >= prefix+"\xff" {
				continue
			}
			if entry.Kind == format.KindDirectory {
				if e = visit(entry.Descriptor(), prefix); e != nil {
					return e
				}
			} else {
				keys = append(keys, entry.Low)
			}
		}
		return nil
	}
	if err = visit(second.Root, "fish"); err != nil || len(keys) != 2 || keys[0] != "fisher" || keys[1] != "fishing" {
		t.Fatalf("prefix %v %v", keys, err)
	}
	long, e := UpdateLexicalDirectory(ctx, second.Root, map[string]*format.Descriptor{strings.Repeat("x", 200): &descriptor}, source)
	if e != nil || long.Root.Digest == "" {
		t.Fatalf("long key rejected: %v", e)
	}
	bad := func(context.Context, format.Descriptor) ([]byte, error) { return []byte("bad"), nil }
	if _, err = UpdateLexicalDirectory(ctx, second.Root, map[string]*format.Descriptor{"fisher": nil}, bad); err == nil {
		t.Fatal("corrupt parent accepted")
	}
}
