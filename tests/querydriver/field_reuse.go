package querydriver

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/cucumber/godog"
)

func InitialiseFieldReuse(ctx *godog.ScenarioContext) {
	ctx.Step(`^canonical field term edits preserve distant posting chunks and exact full-build bytes$`, fieldReuse)
}

func fieldReuseFetch(objects []tree.Object) tree.Fetch {
	byDigest := map[format.Digest]tree.Object{}
	for _, obj := range objects {
		byDigest[obj.Descriptor.Digest] = obj
	}
	return func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		obj, ok := byDigest[d.Digest]
		if !ok || obj.Descriptor != d {
			return nil, fmt.Errorf("missing or conflicting fixture object %s", d.Path())
		}
		return slices.Clone(obj.Stored), nil
	}
}

func fieldReusePostingRows(ctx context.Context, fetch tree.Fetch, root format.Root) ([]format.Posting, error) {
	terms := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	item, ok, err := tree.Lookup(ctx, fetch, terms, root, format.TextKey("heron"))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("A-SC029-049 heron term missing")
	}
	value, err := terms.Value(item)
	if err != nil {
		return nil, err
	}
	term := value.(format.Term)
	if term.DF != 4096 || !term.Body.Chunked {
		return nil, fmt.Errorf("A-SC029-049 fixture not4096-holder chunked term")
	}
	postings := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: "heron"}}
	rows := []format.Posting{}
	err = tree.Walk(ctx, fetch, postings, term.Body.Root, nil, func(item tree.Item) (bool, error) {
		v, e := postings.Value(item)
		if e != nil {
			return false, e
		}
		rows = append(rows, v.(format.Posting))
		return true, nil
	})
	if err == nil {
		err = tree.Verify(ctx, fetch, postings, term.Body.Root)
	}
	return rows, err
}

func fieldReuse() error {
	ctx := context.Background()
	docs := make([]index.FieldDocument, 4096)
	for i := range docs {
		docs[i] = index.FieldDocument{ID: uint32(i), Analysis: analysis.Analysis{Version: format.Analyser, Profile: "en", WordCount: 3, Terms: []analysis.Term{{Key: "heron", Surface: "heron", Position: 0, Weight: 24, Origin: "body", Kind: analysis.KindWord}}}}
	}
	parent, err := index.BuildTerms(ctx, "en", "body", docs)
	if err != nil {
		return err
	}
	changed := docs[0].Analysis
	changed.Terms = slices.Clone(changed.Terms)
	changed.Terms[0].Position = 1
	input := struct {
		Documents []index.FieldDocument
		Changed   analysis.Analysis
	}{docs, changed}
	o := fieldReuseObservation{parent: parent}
	o.beforeInput, err = json.Marshal(input)
	if err != nil {
		return err
	}
	o.beforeObjects = map[string][]byte{}
	for _, obj := range parent.Objects {
		o.beforeObjects[obj.Descriptor.Path()] = slices.Clone(obj.Stored)
	}
	o.delta, err = index.EditTerms(ctx, fieldReuseFetch(parent.Objects), "en", "body", parent.Root, []index.FieldChange{{ID: 0, Before: []string{"heron"}, After: &changed}})
	if err != nil {
		return err
	}
	o.afterInput, err = json.Marshal(input)
	if err != nil {
		return err
	}
	o.afterObjects = map[string][]byte{}
	for _, obj := range parent.Objects {
		o.afterObjects[obj.Descriptor.Path()] = slices.Clone(obj.Stored)
	}
	final := slices.Clone(docs)
	final[0].Analysis = changed
	o.full, err = index.BuildTerms(ctx, "en", "body", final)
	if err != nil {
		return err
	}
	byDigest := map[format.Digest]tree.Object{}
	for _, obj := range parent.Objects {
		byDigest[obj.Descriptor.Digest] = obj
	}
	for _, obj := range o.full.Objects {
		if old, ok := byDigest[obj.Descriptor.Digest]; ok && old.Descriptor == obj.Descriptor && obj.Descriptor.Kind == format.KindPostingChunk {
			o.reused++
		}
	}
	// Traverse the actual overlay, excluding every descriptor released by the edit.
	for _, d := range o.delta.Replaced {
		delete(byDigest, d.Digest)
	}
	for _, obj := range o.delta.Objects {
		byDigest[obj.Descriptor.Digest] = obj
	}
	overlay := make([]tree.Object, 0, len(byDigest))
	for _, obj := range byDigest {
		overlay = append(overlay, obj)
	}
	fetch := fieldReuseFetch(overlay)
	o.postings, err = fieldReusePostingRows(ctx, fetch, o.delta.Root)
	if err != nil {
		return err
	}
	terms := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	if err = tree.Verify(ctx, fetch, terms, o.delta.Root); err != nil {
		return err
	}
	return checkFieldReuse(o)
}
