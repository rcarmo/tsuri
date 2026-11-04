package querydriver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func InitialiseFieldPrepareReuse(ctx *godog.ScenarioContext) {
	ctx.Step(`^durable field preparation preserves distant canonical posting chunks and exact full-build bytes$`, fieldPreparePostingReuse)
	ctx.Step(`^durable lexical preparation preserves at least two unchanged leaves among three canonical leaves$`, fieldPrepareLexicalReuse)
}
func fieldPreparePostingReuse() error { return fieldPrepareReuse("posting") }
func fieldPrepareLexicalReuse() error { return fieldPrepareReuse("lexical") }

// fieldPrepareLeaves follows actual descriptors, independent of tree editing.
func fieldPrepareLeaves(ctx context.Context, fetch tree.Fetch, root format.Root) (map[format.Digest]tree.Object, error) {
	queue := []format.Descriptor{}
	for _, entry := range root.Entries {
		queue = append(queue, entry.Child)
	}
	leaves := map[format.Digest]tree.Object{}
	seen := map[format.Digest]bool{}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if seen[d.Digest] {
			return nil, fmt.Errorf("duplicate tree descriptor")
		}
		seen[d.Digest] = true
		stored, err := fetch(ctx, d)
		if err != nil {
			return nil, err
		}
		record, err := format.DecodeRecord(stored, d, format.Context{})
		if err != nil {
			return nil, err
		}
		if node, ok := record.(*format.Node); ok {
			for _, entry := range node.Entries {
				queue = append(queue, entry.Child)
			}
		} else {
			leaves[d.Digest] = tree.Object{Descriptor: d, Stored: stored}
		}
	}
	return leaves, nil
}

func fieldPrepareRetained(before, after map[format.Digest]tree.Object) int {
	count := 0
	for digest, obj := range before {
		if current, ok := after[digest]; ok && current.Descriptor == obj.Descriptor && slices.Equal(current.Stored, obj.Stored) {
			count++
		}
	}
	return count
}

func fieldPreparePostings(ctx context.Context, fetch tree.Fetch, root format.Root) (map[string][]format.Posting, map[string]format.Root, error) {
	terms := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	if err := tree.Verify(ctx, fetch, terms, root); err != nil {
		return nil, nil, err
	}
	rows := map[string][]format.Posting{}
	chunks := map[string]format.Root{}
	err := tree.Walk(ctx, fetch, terms, root, nil, func(item tree.Item) (bool, error) {
		value, err := terms.Value(item)
		if err != nil {
			return false, err
		}
		term := value.(format.Term)
		if term.Body.Chunked {
			collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: term.Key}}
			if err = tree.Verify(ctx, fetch, collection, term.Body.Root); err != nil {
				return false, err
			}
			chunks[term.Key] = term.Body.Root
			err = tree.Walk(ctx, fetch, collection, term.Body.Root, nil, func(item tree.Item) (bool, error) {
				v, e := collection.Value(item)
				if e != nil {
					return false, e
				}
				rows[term.Key] = append(rows[term.Key], v.(format.Posting))
				return true, nil
			})
		} else {
			var id uint32
			for _, posting := range term.Body.Postings {
				id += posting.DocDelta
				posting.DocDelta = id
				rows[term.Key] = append(rows[term.Key], posting)
			}
		}
		if err == nil && len(rows[term.Key]) != int(term.DF) {
			err = fmt.Errorf("DF differs from posting count")
		}
		return err == nil, err
	})
	return rows, chunks, err
}

func fieldPrepareReuse(mode string) error {
	ctx := context.Background()
	world := &fieldCheckpointWorld{}
	store, err := world.store()
	if err != nil {
		return err
	}
	defer os.RemoveAll(world.tmp)
	count := 4096
	if mode == "lexical" {
		count = 2
	}
	documents := make([]build.Document, count)
	changes := build.ChangeSet{}
	for i := range documents {
		body := "heron marsh"
		if mode == "lexical" && i == 1 {
			var padding strings.Builder
			for n := 0; n < 4096; n++ {
				padding.WriteString(" kingzz")
				v := n
				for j := 0; j < 4; j++ {
					padding.WriteByte(byte('a' + v%26))
					v /= 26
				}
				padding.WriteByte('q')
			}
			body = padding.String()
		}
		key := fmt.Sprintf("%04d", i)
		if i == 0 {
			key = "a"
		} else {
			key = "b" + key
		}
		documents[i], err = fieldUpdateDocument(key, "en", body, "title")
		if err != nil {
			return err
		}
		changes.Changes = append(changes.Changes, build.Change{Upsert: &documents[i]})
	}
	parent, err := build.Prepare(ctx, store, changes, build.Options{Lineage: "field-prepare-reuse-" + mode})
	if err != nil {
		return err
	}
	if err = fieldCheckpointPublish(store, parent); err != nil {
		return err
	}
	// Reopen the store so the update cannot depend on an in-memory parent plan.
	store, err = state.Open(store.Dir(), store.OutputDir())
	if err != nil {
		return err
	}
	snapshot, err := store.Root(ctx)
	if err != nil || snapshot == nil {
		return fmt.Errorf("missing reopened committed root: %v", err)
	}
	o := fieldPrepareReuseObservation{mode: mode, parent: parent.Public, reused: map[string]int{}, beforeObjects: map[string][]byte{}, afterObjects: map[string][]byte{}}
	o.beforeRoot, err = state.EncodePointer(snapshot.Pointer)
	if err != nil {
		return err
	}
	o.beforeHost, err = filterFiles(store.OutputDir())
	if err != nil {
		return err
	}
	o.beforeHolders, err = fieldUpdateHolders(ctx, parent)
	if err != nil {
		return err
	}
	for _, obj := range parent.Public {
		o.beforeObjects[obj.Descriptor.Path()], err = store.Fetch(ctx, obj.Descriptor)
		if err != nil {
			return err
		}
	}
	oldProfile, err := fieldUpdateProfile(parent.Manifest, "en")
	if err != nil {
		return err
	}
	_, oldChunks, err := fieldPreparePostings(ctx, store.Fetch, oldProfile.Fields[0].Terms)
	if err != nil {
		return err
	}
	oldLeaves, err := fieldPrepareLeaves(ctx, store.Fetch, oldProfile.Fields[0].Terms)
	if err != nil {
		return err
	}
	updated, err := fieldUpdateDocument("a", "en", "marsh heron", "title")
	if err != nil {
		return err
	}
	input := build.ChangeSet{Changes: []build.Change{{Upsert: &updated}}}
	o.beforeInput, err = json.Marshal(input)
	if err != nil {
		return err
	}
	candidate, err := build.Prepare(ctx, store, input, build.Options{})
	if err != nil {
		return err
	}
	o.afterInput, err = json.Marshal(input)
	if err != nil {
		return err
	}
	o.analysed = candidate.Counters.DocumentsAnalysed
	o.afterHolders, err = fieldUpdateHolders(ctx, candidate)
	if err != nil {
		return err
	}
	snapshot, err = store.Root(ctx)
	if err != nil {
		return err
	}
	o.afterRoot, err = state.EncodePointer(snapshot.Pointer)
	if err != nil {
		return err
	}
	o.afterHost, err = filterFiles(store.OutputDir())
	if err != nil {
		return err
	}
	for _, obj := range parent.Public {
		o.afterObjects[obj.Descriptor.Path()], err = store.Fetch(ctx, obj.Descriptor)
		if err != nil {
			return err
		}
	}
	final := slices.Clone(documents)
	final[0] = updated
	full, err := fieldUpdateFull(ctx, candidate, final)
	if err != nil {
		return err
	}
	o.full, o.installed = full.Objects, candidate.Public
	o.fullManifest, o.candidateManifest = full.ManifestObject, candidate.ManifestObject
	overlay, err := fieldReuseObjects(parent.Public)
	if err != nil {
		return err
	}
	for _, d := range candidate.Released {
		if d.Kind < 64 {
			o.released = append(o.released, d)
			delete(overlay, d.Digest)
		}
	}
	for _, obj := range candidate.Public {
		overlay[obj.Descriptor.Digest] = obj
	}
	for _, obj := range overlay {
		o.overlay = append(o.overlay, obj)
	}
	fetch := fieldReuseFetch(o.overlay)
	profile, err := fieldUpdateProfile(candidate.Manifest, "en")
	if err != nil {
		return err
	}
	var chunks map[string]format.Root
	o.postings, chunks, err = fieldPreparePostings(ctx, fetch, profile.Fields[0].Terms)
	if err != nil {
		return err
	}
	leaves, err := fieldPrepareLeaves(ctx, fetch, profile.Fields[0].Terms)
	if err != nil {
		return err
	}
	if mode == "lexical" {
		o.leaves = len(oldLeaves)
		if len(leaves) < o.leaves {
			o.leaves = len(leaves)
		}
		o.reused["body"] = fieldPrepareRetained(oldLeaves, leaves)
	} else {
		o.leaves = 1 << 30
		if len(oldChunks) != 2 || len(chunks) != 2 {
			return fmt.Errorf("A-SC029-050 both terms must be chunked")
		}
		for _, key := range []string{"heron", "marsh"} {
			before, e := fieldPrepareLeaves(ctx, store.Fetch, oldChunks[key])
			if e != nil {
				return e
			}
			after, e := fieldPrepareLeaves(ctx, fetch, chunks[key])
			if e != nil {
				return e
			}
			if len(before) < o.leaves {
				o.leaves = len(before)
			}
			if len(after) < o.leaves {
				o.leaves = len(after)
			}
			o.reused[key] = fieldPrepareRetained(before, after)
		}
	}
	if err = publish.CheckPlan(ctx, store, candidate); err != nil {
		return err
	}
	files := map[string][]byte{"head.json": candidate.Head}
	for _, obj := range o.overlay {
		files[obj.Descriptor.Path()] = obj.Stored
	}
	paths, _, err := indexClosure(files, candidate.ManifestObject.Descriptor)
	if err != nil {
		return err
	}
	if len(paths) != len(files) {
		return fmt.Errorf("candidate overlay has surplus objects")
	}
	verified, err := search.Verify(ctx, &defectFetcher{files: files})
	if err != nil {
		return err
	}
	if len(verified) != len(files) {
		return fmt.Errorf("candidate verification closure differs")
	}
	return checkFieldPrepareReuse(o)
}
