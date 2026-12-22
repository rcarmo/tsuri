package publish

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// TestSC073SparsePublishedGeneration verifies one candidate against an actual
// published parent and independently rebuilt public generations with fixed IDs.
func TestSC073SparsePublishedGeneration(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	ctx := context.Background()
	base := t.TempDir()
	store, err := state.Open(filepath.Join(base, "private"), filepath.Join(base, "public"))
	if err != nil {
		t.Fatal(err)
	}
	host := openHost(t, store.OutputDir(), LocalHostOptions{})
	text, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	const count, changed = 10000, 5013
	docs := make([]build.Document, count)
	input := make([]build.Change, count)
	fullDocs := make([]index.Document, count)
	for i := range docs {
		docs[i] = build.Document{SourceKey: fmt.Sprintf("key-%05d", i), URL: fmt.Sprintf("/doc-%05d", i), Title: "Title", Extraction: text}
		input[i] = build.Change{Upsert: &docs[i]}
		fullDocs[i] = index.Document{ID: uint32(i), URL: docs[i].URL, Title: docs[i].Title, Extraction: docs[i].Extraction}
	}
	opts := build.Options{Lineage: "sc073-sparse"}
	parent, err := build.Prepare(ctx, store, build.ChangeSet{Changes: input}, opts)
	if err != nil {
		t.Fatal(err)
	}
	nativeCommit(t, store, parent, host, time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC))
	parentFull, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: parent.Pointer.Lineage, Revision: parent.Pointer.Revision, Assets: parent.Manifest.Assets}, fullDocs)
	if err != nil {
		t.Fatal(err)
	}
	if parentFull.ManifestObject.Descriptor != parent.ManifestObject.Descriptor || !bytes.Equal(parentFull.ManifestObject.Stored, parent.ManifestObject.Stored) {
		t.Fatal("published parent differs from full build with fixed IDs")
	}
	// Make every unchanged parent fragment unavailable during both Prepare and
	// CheckPlan. A successful operation therefore cannot hide an unmetered
	// direct fragment fetch behind the tree observer's narrower counters.
	type hiddenFragment struct{ from, to string }
	hidden := []hiddenFragment{}
	restore := func() {
		for i := len(hidden) - 1; i >= 0; i-- {
			if err := os.Rename(hidden[i].to, hidden[i].from); err != nil {
				t.Errorf("restore fragment: %v", err)
			}
		}
		hidden = nil
	}
	t.Cleanup(restore)
	for _, obj := range parentFull.Objects {
		if obj.Descriptor.Kind != format.KindFragment {
			continue
		}
		record, err := format.DecodeRecord(obj.Stored, obj.Descriptor, format.Context{})
		if err != nil {
			t.Fatal(err)
		}
		if record.(*format.Fragment).DocID == changed {
			continue
		}
		from := filepath.Join(store.Dir(), obj.Descriptor.Path())
		to := from + ".unavailable"
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		hidden = append(hidden, hiddenFragment{from, to})
	}
	if len(hidden) != count-1 {
		t.Fatalf("expected %d unavailable unchanged fragments, got %d", count-1, len(hidden))
	}
	docs[changed].Title = "Changed title"
	fullDocs[changed].Title = docs[changed].Title
	candidate, err := build.Prepare(ctx, store, build.ChangeSet{Changes: []build.Change{{Upsert: &docs[changed]}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Unchanged || candidate.Counters.DocumentsAnalysed != 1 || candidate.Counters.DocumentsRead != 1 || candidate.Counters.ObjectsRead["fragment"] != 0 {
		t.Fatalf("sparse preparation read or analysis counts: %+v", candidate.Counters)
	}

	// Meter the complete CheckPlan path, then inspect its private proof's counts.
	reads := 0
	observed := tree.Observe(ctx, tree.Observer{Read: func(_ format.Role, _ format.Descriptor) { reads++ }})
	if err := CheckPlan(observed, store, candidate); err != nil {
		t.Fatalf("CheckPlan: %v", err)
	}
	e, err := checkEnvelope(ctx, store, candidate)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := checkPrivate(ctx, store.Fetch, candidate, e)
	if err != nil {
		t.Fatal(err)
	}
	if proof.HoldersRead != 1 || proof.Analysed != 1 || reads == 0 {
		t.Fatalf("delta verification counts: holders=%d analysed=%d tree reads=%d", proof.HoldersRead, proof.Analysed, reads)
	}
	restore()
	height := max(2, candidate.Parent.Pointer.Docs.Level, candidate.Parent.Pointer.Keys.Level, candidate.Parent.Pointer.URLs.Level, candidate.Parent.Pointer.Intervals.Level)
	bound := 8 * (len(candidate.Public) + len(candidate.Private) + len(candidate.Released) + 6) * int(height+1)
	if reads > bound {
		t.Fatalf("verification tree reads %d exceed delta route bound %d", reads, bound)
	}

	full, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: candidate.Pointer.Lineage, Revision: candidate.Pointer.Revision, Assets: candidate.Manifest.Assets}, fullDocs)
	if err != nil {
		t.Fatal(err)
	}
	if full.ManifestObject.Descriptor != candidate.ManifestObject.Descriptor || !bytes.Equal(full.ManifestObject.Stored, candidate.ManifestObject.Stored) {
		t.Fatal("candidate manifest differs from full build with fixed IDs")
	}
	old, next := map[format.Digest]tree.Object{}, map[format.Digest]tree.Object{}
	for _, obj := range parentFull.Objects {
		old[obj.Descriptor.Digest] = obj
	}
	for _, obj := range full.Objects {
		next[obj.Descriptor.Digest] = obj
		got, err := candidate.Reader()(ctx, obj.Descriptor)
		if err != nil || !bytes.Equal(got, obj.Stored) {
			t.Fatalf("candidate object %s differs from full build: %v", obj.Descriptor.Digest, err)
		}
	}
	add := map[format.Digest]tree.Object{}
	for _, obj := range candidate.Public {
		add[obj.Descriptor.Digest] = obj
	}
	for digest, obj := range next {
		if _, present := old[digest]; !present {
			if actual, ok := add[digest]; !ok || actual.Descriptor != obj.Descriptor || !bytes.Equal(actual.Stored, obj.Stored) {
				t.Fatalf("missing public addition %s", digest)
			}
			delete(add, digest)
		}
	}
	if len(add) != 0 {
		t.Fatalf("extra public additions: %d", len(add))
	}
	// Independently traverse the private roots as well as the rebuilt public
	// generations: a release may be shared across public and private closure.
	oldPrivate := gcRootClosure(t, store, candidate.Parent.Pointer.Docs, candidate.Parent.Pointer.Keys, candidate.Parent.Pointer.URLs, candidate.Parent.Pointer.Intervals)
	newPrivate := gcRootClosure(t, store, candidate.Pointer.Docs, candidate.Pointer.Keys, candidate.Pointer.URLs, candidate.Pointer.Intervals)
	oldClosure, newClosure := map[format.Digest]format.Descriptor{}, map[format.Digest]format.Descriptor{}
	for digest, object := range old {
		oldClosure[digest] = object.Descriptor
	}
	for digest, object := range next {
		newClosure[digest] = object.Descriptor
	}
	for digest, descriptor := range oldPrivate {
		oldClosure[digest] = descriptor
	}
	for digest, descriptor := range newPrivate {
		newClosure[digest] = descriptor
	}
	additions := map[format.Digest]bool{}
	for _, objects := range [][]tree.Object{candidate.Public, candidate.Private} {
		for _, object := range objects {
			d := object.Descriptor
			if additions[d.Digest] || oldClosure[d.Digest].Digest != "" || newClosure[d.Digest] != d {
				t.Fatalf("duplicate, old or unreachable addition %s", d.Digest)
			}
			additions[d.Digest] = true
		}
	}
	released := map[format.Digest]bool{}
	for _, d := range candidate.Released {
		if released[d.Digest] || oldClosure[d.Digest] != d || newClosure[d.Digest].Digest != "" {
			t.Fatalf("duplicate, unknown or still-live release %s", d.Digest)
		}
		released[d.Digest] = true
	}
	for digest := range oldClosure {
		if _, present := newClosure[digest]; !present && !released[digest] {
			t.Fatalf("missing release %s", digest)
		}
	}
	for digest := range newClosure {
		if _, present := oldClosure[digest]; !present && !additions[digest] {
			t.Fatalf("missing addition %s", digest)
		}
	}
	t.Logf("10k published sparse edit: prepare holder=%d analysed=%d; verification tree reads=%d bound=%d; %d unchanged fragments unavailable; public additions=%d releases=%d", candidate.Counters.DocumentsRead, candidate.Counters.DocumentsAnalysed, reads, bound, count-1, len(candidate.Public), len(candidate.Released))
}
