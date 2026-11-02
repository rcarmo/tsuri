package tree

import (
	"context"
	"errors"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func TestObservedPhysicalWork(t *testing.T) {
	c := keyCollection()
	rows := keyItems(t, 5000)
	chunks := 0
	reads := 0
	var readDescriptors []format.Descriptor
	ctx := Observe(context.Background(), Observer{Chunk: func(role format.Role, d format.Descriptor) {
		if role != c.Role || d.Kind != c.Role.LeafKind() {
			t.Fatal("incorrect chunk role")
		}
		chunks++
	}, Read: func(role format.Role, d format.Descriptor) {
		if role != c.Role {
			t.Fatal("incorrect read role")
		}
		reads++
		readDescriptors = append(readDescriptors, d)
	}})
	built, err := Build(ctx, c, rows)
	if err != nil {
		t.Fatal(err)
	}
	leaves := 0
	for _, o := range built.Objects {
		if o.Descriptor.Kind == c.Role.LeafKind() {
			leaves++
		}
	}
	if chunks != leaves || chunks == 0 || reads != 0 {
		t.Fatal("build observer missed or misclassified chunks", chunks, leaves, reads)
	}
	physical := 0
	source := objectSource(built.Objects)
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) { physical++; return source(ctx, d) }
	for range 2 {
		if _, found, err := Lookup(ctx, fetch, c, built.Root, rows[2500].Key()); err != nil || !found {
			t.Fatal(found, err)
		}
	}
	if reads != physical || reads < 4 {
		t.Fatal("observer deduplicated physical fetches", reads, physical)
	}
	if !slices.Equal(readDescriptors[:reads/2], readDescriptors[reads/2:]) {
		t.Fatal("fixture did not repeat the same fetches")
	}
	chunks = 0
	reads = 0
	if _, err := Edit(ctx, fetch, c, built.Root, nil); err != nil || chunks != 0 || reads != 0 {
		t.Fatal("identity edit performed observed work", err)
	}
	before := chunks
	if _, err := Build(Observe(ctx, Observer{}), c, rows[:2]); err != nil || chunks != before {
		t.Fatal("child observer changed parent observer", err)
	}
	if _, err := Build(context.Background(), c, rows[:2]); err != nil || chunks != before {
		t.Fatal("observer leaked to unrelated context", err)
	}
	sentinel := errors.New("unreadable")
	if _, _, err := Lookup(ctx, func(context.Context, format.Descriptor) ([]byte, error) { return nil, sentinel }, c, built.Root, rows[0].Key()); !errors.Is(err, sentinel) || reads != 0 {
		t.Fatal("failed fetch reported as successful", err)
	}
	// A sparse recut includes encodings that resynchronise to an existing digest,
	// not only the leaf objects retained in Result.Objects.
	chunks = 0
	replacement, err := c.Item(format.KeyRow{SourceKey: rows[2500].Key().Text, DocID: 999999})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := Edit(ctx, fetch, c, built.Root, []Mutation{{Key: replacement.Key(), Item: &replacement}})
	if err != nil {
		t.Fatal(err)
	}
	emitted := 0
	for _, o := range changed.Objects {
		if o.Descriptor.Kind == c.Role.LeafKind() {
			emitted++
		}
	}
	if chunks <= emitted {
		t.Fatal("counter lost hash-identical boundary recuts", chunks, emitted)
	}
	t.Logf("successful leaf encodings=%d newly emitted leaves=%d", chunks, emitted)
}

func TestHasReferenceRoutesMetadataOnly(t *testing.T) {
	c := keyCollection()
	built, err := Build(testContext, c, keyItems(t, 5000))
	if err != nil {
		t.Fatal(err)
	}
	source := objectSource(built.Objects)
	objects := map[format.Digest]Object{}
	for _, o := range built.Objects {
		objects[o.Descriptor.Digest] = o
	}
	top := built.Root.Entries[0]
	raw := objects[top.Child.Digest].Stored
	record, err := format.DecodeRecord(raw, top.Child, format.Context{Private: true})
	if err != nil {
		t.Fatal(err)
	}
	node := record.(*format.Node)
	target := node.Entries[len(node.Entries)/2]
	reads := 0
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if d.Kind != format.KindNode {
			t.Fatal("reference probe fetched a leaf")
		}
		reads++
		return source(ctx, d)
	}
	found, err := HasReference(testContext, fetch, c, built.Root, 0, target)
	if err != nil || !found || reads != int(built.Root.Level)-1 {
		t.Fatal("reference probe did not follow one route", found, err, reads)
	}
	reads = 0
	found, err = HasReference(testContext, fetch, c, built.Root, built.Root.Level-1, top)
	if err != nil || !found || reads != 0 {
		t.Fatal("embedded reference read an object", found, err, reads)
	}
	absent := target
	digest := []byte(absent.Child.Digest)
	if digest[0] == 'a' {
		digest[0] = 'b'
	} else {
		digest[0] = 'a'
	}
	absent.Child.Digest = format.Digest(digest)
	found, err = HasReference(testContext, fetch, c, built.Root, 0, absent)
	if err != nil || found {
		t.Fatal("absent digest found", found, err)
	}
	mismatched := target
	mismatched.Count++
	found, err = HasReference(testContext, fetch, c, built.Root, 0, mismatched)
	if err == nil || found {
		t.Fatal("conflicting parent metadata accepted")
	}
	empty := format.Root{Role: c.Role}
	reads = 0
	found, err = HasReference(testContext, fetch, c, empty, 0, target)
	if err != nil || found || reads != 0 {
		t.Fatal("empty probe performed a read", found, err)
	}
	outside := target
	outside.Low = format.TextKey("z")
	outside.High = outside.Low
	found, err = HasReference(testContext, fetch, c, built.Root, 0, outside)
	if err != nil || found || reads != 0 {
		t.Fatal("outside probe performed a read", found, err)
	}
	found, err = HasReference(testContext, fetch, c, built.Root, built.Root.Level, top)
	if err != nil || found || reads != 0 {
		t.Fatal("too-high reference performed a read", found, err)
	}
}

func TestHasReferenceFailures(t *testing.T) {
	c := keyCollection()
	built, err := Build(testContext, c, keyItems(t, 5000))
	if err != nil {
		t.Fatal(err)
	}
	target := built.Root.Entries[0]
	source := objectSource(built.Objects)
	ctx, cancel := context.WithCancel(testContext)
	cancel()
	found, err := HasReference(ctx, source, c, built.Root, built.Root.Level-1, target)
	if !errors.Is(err, context.Canceled) || found {
		t.Fatal("cancelled reference probe accepted", err)
	}
	for name, mutate := range map[string]func(*format.Entry, *uint8){"zero-count": func(e *format.Entry, _ *uint8) { e.Count = 0 }, "wrong-key": func(e *format.Entry, _ *uint8) { e.High = format.IDKey(1) }, "wrong-kind": func(e *format.Entry, _ *uint8) { e.Child.Kind = format.KindFragment }, "bad-height": func(_ *format.Entry, l *uint8) { *l = 255 }} {
		t.Run(name, func(t *testing.T) {
			e, l := target, built.Root.Level-1
			mutate(&e, &l)
			found, err := HasReference(testContext, source, c, built.Root, l, e)
			if err == nil || found {
				t.Fatal("invalid reference accepted", err)
			}
		})
	}
	raw, err := source(testContext, target.Child)
	if err != nil {
		t.Fatal(err)
	}
	record, err := format.DecodeRecord(raw, target.Child, format.Context{Private: true})
	if err != nil {
		t.Fatal(err)
	}
	leaf := record.(*format.Node).Entries[0]
	sentinel := errors.New("route unavailable")
	found, err = HasReference(testContext, func(context.Context, format.Descriptor) ([]byte, error) { return nil, sentinel }, c, built.Root, 0, leaf)
	if !errors.Is(err, sentinel) || found {
		t.Fatal("lost route fetch failure", err)
	}
}

func TestHasReferencePreservesSharedLookupObjects(t *testing.T) {
	c := keyCollection()
	rows := keyItems(t, 5000)
	before, err := Build(testContext, c, rows)
	if err != nil {
		t.Fatal(err)
	}
	source := objectSource(before.Objects)
	replacement, err := c.Item(format.KeyRow{SourceKey: rows[2500].Key().Text, DocID: 999999})
	if err != nil {
		t.Fatal(err)
	}
	next, err := Edit(testContext, source, c, before.Root, []Mutation{{Key: replacement.Key(), Item: &replacement}})
	if err != nil {
		t.Fatal(err)
	}
	combined := objectSource(append(slices.Clone(before.Objects), next.Objects...))
	references := map[format.Digest]format.Entry{}
	var collect func([]format.Entry, uint8)
	collect = func(entries []format.Entry, level uint8) {
		for _, e := range entries {
			references[e.Child.Digest] = e
			if level > 0 {
				raw, err := source(testContext, e.Child)
				if err != nil {
					t.Fatal(err)
				}
				record, err := format.DecodeRecord(raw, e.Child, format.Context{Private: true})
				if err != nil {
					t.Fatal(err)
				}
				collect(record.(*format.Node).Entries, level-1)
			}
		}
	}
	collect(before.Root.Entries, before.Root.Level-1)
	checked := 0
	for _, d := range next.Replaced {
		if d.Kind != c.Role.LeafKind() {
			continue
		}
		e := references[d.Digest]
		found, err := HasReference(testContext, combined, c, before.Root, 0, e)
		if err != nil || !found {
			t.Fatal("unchanged source-key root lost the shared object", err)
		}
		found, err = HasReference(testContext, combined, c, next.Root, 0, e)
		if err != nil || found {
			t.Fatal("changed URL-owner root retained the replaced object", err)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("fixture did not replace a shared leaf")
	}
}
