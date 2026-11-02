package state

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func urlPointerFixture(t testing.TB) Pointer {
	t.Helper()
	p := pointerFixture(t, 1)
	doc := format.Descriptor{Kind: format.KindDocLeaf, Digest: hashText("doc"), StoredSize: 1, DecodedSize: 1}
	key := format.Descriptor{Kind: format.KindKeyLeaf, Digest: hashText("source"), StoredSize: 1, DecodedSize: 1}
	url := format.Descriptor{Kind: format.KindKeyLeaf, Digest: hashText("url"), StoredSize: 1, DecodedSize: 1}
	p.Docs = Root{Role: format.RoleDocs, Level: 1, Entries: []format.Entry{{Low: format.IDKey(0), High: format.IDKey(0), Child: doc, Count: 1}}}
	p.Keys = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: format.TextKey("source"), High: format.TextKey("source"), Child: key, Count: 1}}}
	p.URLs = Root{Role: format.RoleKeys, Level: 1, Entries: []format.Entry{{Low: format.TextKey("/kept"), High: format.TextKey("/kept"), Child: url, Count: 1}}}
	p.IDs.Next = 1
	return p
}

func TestURLRootPointerContract(t *testing.T) {
	for _, kind := range []string{"missing", "role", "count"} {
		t.Run(kind, func(t *testing.T) {
			p := urlPointerFixture(t)
			switch kind {
			case "missing":
				p.URLs = Root{}
			case "role":
				p.URLs = Root{Role: format.RoleDocs}
			case "count":
				p.URLs = Root{Role: format.RoleKeys, Entries: []format.Entry{}}
			}
			if err := p.Validate(false); CodeOf(err) != CodeCorruptState {
				t.Fatal("invalid URL-owner root accepted", kind, err)
			}
		})
	}
	t.Run("wire-and-digest", func(t *testing.T) {
		p := urlPointerFixture(t)
		encoded, err := EncodePointer(p)
		if err != nil {
			t.Fatal(err)
		}
		var object map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &object); err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(object["urls"], []byte(`[65,1,`)) {
			t.Fatal("URL-owner root is absent or not compact", string(encoded))
		}
		round, err := DecodePointer(encoded, false)
		if err != nil || !sameRoot(round.URLs, p.URLs) {
			t.Fatal("URL-owner root did not round trip", err)
		}
		delete(object, "urls")
		without, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodePointer(without, false); CodeOf(err) != CodeCorruptState {
			t.Fatal("missing URL-owner property accepted", err)
		}
		before, err := ContentDigest(p)
		if err != nil {
			t.Fatal(err)
		}
		p.URLs.Entries[0].Child.Digest = hashText("changed-url-tree")
		after, err := ContentDigest(p)
		if err != nil || before == after {
			t.Fatal("candidate content identity omitted URL-owner root", err)
		}
	})
}

func TestURLRootRetentionBinding(t *testing.T) {
	p := urlPointerFixture(t)
	final, err := finalisePointer(nil, p, Receipt{VerifiedAt: "2026-11-02T05:01:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if len(final.Retained) != 1 {
		t.Fatal("verified retention missing")
	}
	t.Run("verified-root", func(t *testing.T) {
		if !sameRoot(final.Retained[0].URLs, p.URLs) {
			t.Fatal("verified retention omitted URL-owner root")
		}
	})
	final.Retained[0].URLs = p.URLs
	t.Run("wire", func(t *testing.T) {
		encoded, err := json.Marshal(final.Retained[0])
		if err != nil {
			t.Fatal(err)
		}
		var tuple []json.RawMessage
		if err := json.Unmarshal(encoded, &tuple); err != nil || len(tuple) != 7 {
			t.Fatal("retained generation is not a seven-field tuple", string(encoded), err)
		}
		var retained Generation
		if err := json.Unmarshal(encoded, &retained); err != nil || !sameRoot(retained.URLs, p.URLs) {
			t.Fatal("retained URL root did not round trip", err)
		}
		missing := append([]json.RawMessage{}, tuple[:4]...)
		missing = append(missing, tuple[5:]...)
		null := append([]json.RawMessage{}, tuple...)
		null[4] = json.RawMessage("null")
		for _, parts := range [][]json.RawMessage{missing, null} {
			bad, err := json.Marshal(parts)
			if err != nil {
				t.Fatal(err)
			}
			var rejected Generation
			if err := json.Unmarshal(bad, &rejected); err == nil {
				t.Fatal("missing or null retained URL root accepted")
			}
		}
	})
	for _, kind := range []string{"role", "count", "identity"} {
		t.Run(kind, func(t *testing.T) {
			bad := final
			bad.Retained = append([]Generation{}, final.Retained...)
			switch kind {
			case "role":
				bad.Retained[0].URLs = Root{Role: format.RoleDocs}
			case "count":
				bad.Retained[0].URLs = Root{Role: format.RoleKeys, Entries: []format.Entry{}}
			case "identity":
				bad.Retained[0].URLs = p.Keys
			}
			if err := bad.Validate(true); CodeOf(err) != CodeCorruptState {
				t.Fatal("invalid retained URL-owner root accepted", kind, err)
			}
		})
	}
}

func TestURLLookupRoutesOnlyOwnerTree(t *testing.T) {
	ctx := context.Background()
	collection := tree.Collection{Role: format.RoleKeys, Context: format.Context{Private: true}}
	items := make([]tree.Item, 10000)
	for i := range items {
		var err error
		items[i], err = collection.Item(format.KeyRow{SourceKey: fmt.Sprintf("/page/%05d", i), DocID: uint32(i)})
		if err != nil {
			t.Fatal(err)
		}
	}
	result, err := tree.Build(ctx, collection, items)
	if err != nil {
		t.Fatal(err)
	}
	objects := map[format.Digest]tree.Object{}
	for _, object := range result.Objects {
		objects[object.Descriptor.Digest] = object
	}
	for _, owner := range []uint32{0, 4321, 9999} {
		reads := 0
		fetch := func(ctx context.Context, descriptor format.Descriptor) ([]byte, error) {
			reads++
			object, exists := objects[descriptor.Digest]
			if !exists || object.Descriptor != descriptor {
				t.Fatal("URL lookup attempted a foreign collection read", descriptor)
			}
			return object.Stored, nil
		}
		key := fmt.Sprintf("/page/%05d", owner)
		item, found, err := tree.Lookup(ctx, fetch, collection, result.Root, format.TextKey(key))
		if err != nil || !found {
			t.Fatal("URL owner missing", err)
		}
		value, err := collection.Value(item)
		if err != nil || !reflect.DeepEqual(value, format.KeyRow{SourceKey: key, DocID: owner}) {
			t.Fatal("wrong URL owner", value, err)
		}
		if reads < 1 || reads > int(result.Root.Level) {
			t.Fatalf("URL lookup read %d objects for root level %d", reads, result.Root.Level)
		}
	}
}
