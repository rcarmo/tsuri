package index

import (
	"bytes"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
	"github.com/fxamacker/cbor/v2"
	"slices"
	"testing"
)

// requireCollectionDelta compares entire closures, not only the changed root.
func requireCollectionDelta(t *testing.T, before, full, got tree.Result) tree.Result {
	t.Helper()
	if err := got.Root.Validate(); err != nil {
		t.Fatal(err)
	}
	mode, err := cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		t.Fatal(err)
	}
	a, err := mode.Marshal(got.Root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := mode.Marshal(full.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("edited collection root differs from complete rebuild")
	}
	oldObjects, nextObjects := map[format.Digest]tree.Object{}, map[format.Digest]tree.Object{}
	for _, o := range before.Objects {
		oldObjects[o.Descriptor.Digest] = o
	}
	for _, o := range full.Objects {
		nextObjects[o.Descriptor.Digest] = o
	}
	added := map[format.Digest]bool{}
	for _, o := range got.Objects {
		if added[o.Descriptor.Digest] {
			t.Fatal("duplicate emitted object")
		}
		added[o.Descriptor.Digest] = true
		want, exists := nextObjects[o.Descriptor.Digest]
		if !exists || want.Descriptor != o.Descriptor || !bytes.Equal(want.Stored, o.Stored) {
			t.Fatal("unreachable or incorrect emitted object")
		}
		if _, reused := oldObjects[o.Descriptor.Digest]; reused {
			t.Fatal("unchanged object emitted")
		}
	}
	for digest := range nextObjects {
		if _, reused := oldObjects[digest]; !reused && !added[digest] {
			t.Fatal("new closure object missing")
		}
	}
	released := map[format.Digest]bool{}
	for _, d := range got.Replaced {
		if released[d.Digest] {
			t.Fatal("duplicate release")
		}
		released[d.Digest] = true
		want, exists := oldObjects[d.Digest]
		if !exists || want.Descriptor != d {
			t.Fatal("released descriptor absent from parent")
		}
		if _, live := nextObjects[d.Digest]; live {
			t.Fatal("live descriptor released")
		}
	}
	for digest := range oldObjects {
		if _, live := nextObjects[digest]; !live && !released[digest] {
			t.Fatal("released closure descriptor missing")
		}
	}
	combined := tree.Result{Root: got.Root, Objects: append(slices.Clone(before.Objects), got.Objects...)}
	return combined
}
