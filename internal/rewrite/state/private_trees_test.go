package state

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func TestStoreAllPrivateTrees(t *testing.T) {
	s := freshStore(t)
	p := pointerFixture(t, 1)
	fragment, fd, e := format.Encode(format.Fragment{DocID: 0, URL: "/a", Title: "Beta", Text: "Alpha beta"})
	if e != nil {
		t.Fatal(e)
	}
	doc := format.DocRecord{DocID: 0, SourceKey: "a", Fingerprint: hashText("source"), Profile: "en", URL: "/a", FieldKeys: []format.FieldKeys{{Field: "body", Keys: []string{"alpha"}}, {Field: "title", Keys: []string{"beta"}}}, Fragment: fd}
	docs := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	keys := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	intervals := tree.Collection{Role: format.RoleIntervals, Context: format.Context{Private: true}}
	var docItem, keyItem, urlItem tree.Item
	if e = s.WithLock(ctx, func(tx *Locked) error {
		if e := tx.PutObject(fragment, fd); e != nil {
			return e
		}
		var e error
		if docItem, e = docs.Item(doc); e != nil {
			return e
		}
		if keyItem, e = keys.Item(format.KeyRow{SourceKey: "a", DocID: 0}); e != nil {
			return e
		}
		dr, e := tree.Build(ctx, docs, []tree.Item{docItem})
		if e != nil {
			return e
		}
		kr, e := tree.Build(ctx, keys, []tree.Item{keyItem})
		if e != nil {
			return e
		}
		if urlItem, e = keys.Item(format.KeyRow{SourceKey: doc.URL, DocID: doc.DocID}); e != nil {
			return e
		}
		ur, e := tree.Build(ctx, keys, []tree.Item{urlItem})
		if e != nil {
			return e
		}
		digests := []format.Digest{fd.Digest}
		for _, objects := range [][]tree.Object{dr.Objects, kr.Objects, ur.Objects} {
			for _, o := range objects {
				if e = tx.PutObject(o.Stored, o.Descriptor); e != nil {
					return e
				}
				digests = append(digests, o.Descriptor.Digest)
			}
		}
		var items []tree.Item
		for _, digest := range digests {
			item, e := intervals.Item(format.IntervalRow{Digest: digest, Intervals: []format.Interval{{Added: 1}}})
			if e != nil {
				return e
			}
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool { return format.Compare(items[i].Key(), items[j].Key()) < 0 })
		ir, e := tree.Build(ctx, intervals, items)
		if e != nil {
			return e
		}
		for _, o := range ir.Objects {
			if e = tx.PutObject(o.Stored, o.Descriptor); e != nil {
				return e
			}
		}
		p.Docs, p.Keys, p.URLs, p.Intervals = Root(dr.Root), Root(kr.Root), Root(ur.Root), Root(ir.Root)
		p.IDs.Next = 1
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	commitFixture(t, s, p)
	snapshot, e := s.Root(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for _, check := range []struct {
		collection tree.Collection
		root       Root
		key        format.Key
		want       tree.Item
	}{{docs, snapshot.Pointer.Docs, docItem.Key(), docItem}, {keys, snapshot.Pointer.Keys, keyItem.Key(), keyItem}, {keys, snapshot.Pointer.URLs, urlItem.Key(), urlItem}} {
		got, found, e := tree.Lookup(ctx, s.Fetch, check.collection, check.root.Native(), check.key)
		if e != nil || !found || !bytes.Equal(got.CBOR(), check.want.CBOR()) {
			t.Fatal("private lookup differs", e)
		}
		if check.collection.Role == format.RoleDocs {
			v, e := docs.Value(got)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(v.(format.DocRecord).FieldKeys, doc.FieldKeys) {
				t.Fatal("contribution keys changed")
			}
			payload, e := format.PayloadCBOR(format.DocLeaf{Docs: []format.DocRecord{v.(format.DocRecord)}})
			if e != nil || bytes.Contains(payload, []byte("Alpha beta")) {
				t.Fatal("private doc stored extraction text", e)
			}
		}
	}
	if !sameRoot(snapshot.Pointer.Retained[0].URLs, snapshot.Pointer.URLs) {
		t.Fatal("promoted retention lost URL ownership root")
	}
	if _, found, e := tree.Lookup(ctx, s.Fetch, intervals, snapshot.Pointer.Intervals.Native(), format.DigestKey(fd.Digest)); e != nil || !found {
		t.Fatal("digest-key interval root round trip", e)
	}
	if e = tree.Verify(ctx, s.Fetch, intervals, snapshot.Pointer.Intervals.Native()); e != nil {
		t.Fatal(e)
	}
}
func TestStateRootSizeLimit(t *testing.T) {
	p := pointerFixture(t, 1)
	d := format.Descriptor{Kind: format.KindDocLeaf, Digest: hashText("docs"), StoredSize: 1, DecodedSize: 1}
	p.Docs = Root{Role: format.RoleDocs, Level: 1, Entries: []format.Entry{{Low: format.IDKey(0), High: format.IDKey(0), Child: d, Count: 1}}}
	d.Kind, d.Digest = format.KindKeyLeaf, hashText("keys")
	key := format.TextKey(strings.Repeat("a", tree.RootLimit))
	p.Keys = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: key, High: key, Child: d, Count: 1}}}
	p.URLs = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: format.TextKey("/a"), High: format.TextKey("/a"), Child: d, Count: 1}}}
	p.IDs.Next = 1
	if _, e := EncodePointer(p); CodeOf(e) != CodeCorruptState {
		t.Fatal("oversized embedded root accepted", e)
	}
}
func TestStoreRejectsInvalidObjectPayload(t *testing.T) {
	s := freshStore(t)
	bad := []byte("not gzip")
	d := format.Descriptor{Kind: format.KindKeyLeaf, Digest: sum(bad), StoredSize: uint32(len(bad)), DecodedSize: 1}
	if e := s.WithLock(ctx, func(tx *Locked) error { return tx.PutObject(bad, d) }); CodeOf(e) != CodeCorruptState {
		t.Fatal("bad object accepted", e)
	}
	if e := os.MkdirAll(filepath.Join(s.Dir(), "objects"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(s.Dir(), "objects", string(d.Digest)+".cbor.gz"), bad, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Fetch(ctx, d); CodeOf(e) != CodeCorruptState {
		t.Fatalf("private payload error not corrupt_state: %v", e)
	}
}
