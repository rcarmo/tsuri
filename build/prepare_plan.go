package build

import (
	"context"
	"errors"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/internal/documentrecord"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

func makePlan(ctx context.Context, s *state.Store, parent *state.Snapshot, input ChangeSet, o Options) (*Plan, error) {
	return makePlanFromInput(ctx, s, parent, input, o, nil, nil)
}

func makePlanFromInput(ctx context.Context, s *state.Store, parent *state.Snapshot, input ChangeSet, o Options, spool *ChangeSpool, tx *state.Locked) (plan *Plan, resultErr error) {
	var recordSpool *documentrecord.Spool
	if spool != nil {
		var err error
		recordSpool, err = documentrecord.New(o.ScratchDir)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := recordSpool.Close(); err != nil {
				plan = nil
				resultErr = errors.Join(resultErr, err)
			}
		}()
	}
	p := &Plan{Parent: parent, Changes: input, DryRun: o.DryRun, source: s, spool: spool, Counters: Counters{ObjectsRead: map[string]uint64{}, ObjectsWritten: map[string]uint64{}}}
	ctx = tree.Observe(ctx, tree.Observer{Read: func(r format.Role, d format.Descriptor) { p.Counters.ObjectsRead[roleName(r)]++ }, Chunk: func(r format.Role, d format.Descriptor) { p.Counters.ChunksRecut++ }})
	old, client, err := parentGeneration(ctx, s, parent, p)
	if err != nil {
		return nil, err
	}
	p.ParentManifest = old
	base := state.Pointer{Schema: state.PointerSchema, Lineage: o.Lineage, Analyser: format.Analyser, Config: o.Config, Docs: state.Root(format.Root{Role: format.RoleDocs}), Keys: state.Root(format.Root{Role: format.RoleKeys}), URLs: state.Root(format.Root{Role: format.RoleKeys}), Intervals: state.Root(format.Root{Role: format.RoleIntervals})}
	if parent != nil {
		base = parent.Pointer
		if o.Lineage != "" && o.Lineage != base.Lineage {
			return nil, invalid("lineage differs from published parent")
		}
	}
	configChanged := parent != nil && (base.Config.FormatMinor != o.Config.FormatMinor || !slices.Equal(base.Config.Metadata, o.Config.Metadata))
	if configChanged && !input.Complete {
		return nil, &state.Error{Code: state.CodeConfigChangeRequiresComplete, Message: "configuration change requires complete input"}
	}
	assets := []format.Asset{}
	if old != nil {
		assets = slices.Clone(old.Assets)
	}
	if o.Client != nil {
		assets, client = bundleAssets(o.Client)
		declared := map[string]format.Asset{}
		if old != nil {
			for _, a := range old.Assets {
				declared[a.Path] = a
			}
		}
		for _, a := range assets {
			if prior, ok := declared[a.Path]; ok && prior != a {
				return nil, invalid("published asset path has different bytes")
			}
		}
		for _, file := range o.Client.Files {
			if _, exists := declared[file.Path]; !exists {
				p.ClientFiles = append(p.ClientFiles, file)
			}
		}
	}
	inputs := map[string]Change{}
	fingerprints := map[string]format.Digest{}
	if spool != nil {
		if err := spool.Walk(ctx, func(c Change) error {
			key := c.Remove
			if c.Upsert != nil {
				key = c.Upsert.SourceKey
				fp, e := Fingerprint(o.Config, *c.Upsert)
				if e != nil {
					return e
				}
				fingerprints[key] = fp
				c.Upsert = &Document{SourceKey: key, URL: c.Upsert.URL, Title: c.Upsert.Title}
			}
			inputs[key] = c
			return nil
		}); err != nil {
			return nil, err
		}
	} else {
		for _, c := range input.Changes {
			key := c.Remove
			if c.Upsert != nil {
				key = c.Upsert.SourceKey
			}
			inputs[key] = c
		}
	}
	kc, dc := privateCollection(format.RoleKeys), privateCollection(format.RoleDocs)
	enumerated := map[string]uint32{}
	if input.Complete && parent != nil {
		err = tree.Walk(ctx, s.Fetch, kc, base.Keys.Native(), nil, func(item tree.Item) (bool, error) {
			v, e := kc.Value(item)
			if e != nil {
				return false, e
			}
			row := v.(format.KeyRow)
			enumerated[row.SourceKey] = row.DocID
			if _, exists := inputs[row.SourceKey]; !exists {
				inputs[row.SourceKey] = Change{Remove: row.SourceKey}
			}
			return true, nil
		})
		if err != nil {
			return nil, err
		}
	}
	p.Changes = ChangeSet{Complete: input.Complete}
	edits := []documentEdit{}
	incoming := []string{}
	live := map[string]uint32{}
	removed := map[string]uint32{}
	for _, key := range ordered(inputs) {
		c := inputs[key]
		p.Changes.Changes = append(p.Changes.Changes, c)
		id, found := enumerated[key]
		if !found {
			v, ok, e := lookupPrivate(ctx, s.Fetch, kc, base.Keys.Native(), format.TextKey(key))
			if e != nil {
				return nil, e
			}
			found = ok
			if ok {
				id = v.(format.KeyRow).DocID
			}
		}
		var before *format.DocRecord
		if found {
			v, ok, e := lookupPrivate(ctx, s.Fetch, dc, base.Docs.Native(), format.IDKey(id))
			if e != nil {
				return nil, e
			}
			if !ok {
				return nil, corruptPlan("source key has no document")
			}
			row := v.(format.DocRecord)
			if row.DocID != id || row.SourceKey != key || uint64(id) >= base.IDs.Next {
				return nil, corruptPlan("source holder identity differs")
			}
			before = &row
			p.Counters.DocumentsRead++
		}
		edit := documentEdit{ID: id, Before: before, After: c.Upsert, spool: spool}
		if c.Upsert == nil {
			if before == nil {
				continue
			}
			removed[key] = id
		} else {
			fp := fingerprints[key]
			if spool == nil {
				var e error
				fp, e = Fingerprint(o.Config, *c.Upsert)
				if e != nil {
					return nil, e
				}
			}
			edit.Fingerprint = fp
			if found {
				live[key] = id
			}
			if before != nil && before.Fingerprint == fp && !configChanged {
				continue
			}
			incoming = append(incoming, key)
		}
		edits = append(edits, edit)
	}
	metadataChanged := false
	if old != nil {
		candidateHead, e := headBytes(base.Manifest, client)
		if e != nil {
			return nil, e
		}
		metadataChanged = !slices.Equal(old.Assets, assets) || !slices.Equal(candidateHead, p.ParentHead)
	}
	if parent != nil && len(edits) == 0 && !configChanged && !metadataChanged {
		if _, err = composeProfiles(ctx, s.Fetch, base.Config, old.Profiles, nil); err != nil {
			return nil, err
		}
		p.Unchanged = true
		p.Pointer = base
		p.Manifest = *old
		p.Head = slices.Clone(p.ParentHead)
		p.ClientFiles = nil
		return p, nil
	}
	revision, err := state.NextRevision(base.Revision)
	if err != nil {
		return nil, err
	}
	if base.Lineage == "" {
		base.Lineage, err = lineage()
		if err != nil {
			return nil, err
		}
	}
	registry, err := base.IDs.Release(revision, removed)
	if err != nil {
		return nil, err
	}
	retained := []uint64{}
	for _, g := range base.Retained {
		retained = append(retained, g.Revision)
	}
	registry, assigned, err := registry.Allocate(incoming, live, retained)
	if err != nil {
		return nil, err
	}
	for i := range edits {
		edit := &edits[i]
		if edit.After != nil {
			edit.ID = assigned[edit.After.SourceKey]
			if edit.Before == nil {
				_, occupied, e := lookupPrivate(ctx, s.Fetch, dc, base.Docs.Native(), format.IDKey(edit.ID))
				if e != nil {
					return nil, e
				}
				if occupied {
					return nil, corruptPlan("allocated ID is already live")
				}
			}
		}
	}
	urlChanges, err := urlMutations(ctx, s.Fetch, base, edits)
	if err != nil {
		return nil, err
	}
	profiles := []format.Profile{}
	public := []tree.Object{}
	released := []format.Descriptor{}
	records := []format.DocRecord{}
	if configChanged {
		docs := []index.Document{}
		byID := map[uint32]documentEdit{}
		for _, edit := range edits {
			if edit.After != nil {
				docs = append(docs, index.Document{ID: edit.ID, URL: edit.After.URL, Title: edit.After.Title, Extraction: edit.After.Extraction})
				byID[edit.ID] = edit
			}
		}
		g, e := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: base.Lineage, Revision: revision, Metadata: o.Config.Metadata, Assets: assets}, docs)
		if e != nil {
			return nil, e
		}
		profiles = g.Manifest.Profiles
		p.Counters.DocumentsAnalysed = uint64(len(docs))
		refs, e := index.PublicReferences(old)
		if e != nil {
			return nil, e
		}
		previous, e := collectPublic(ctx, s.Fetch, refs, true, &p.Counters)
		if e != nil {
			return nil, e
		}
		oldSet := map[format.Digest]format.Descriptor{}
		nextSet := map[format.Digest]bool{}
		for _, x := range previous {
			oldSet[x.Descriptor.Digest] = x.Descriptor
		}
		for _, x := range g.Objects {
			if x.Descriptor.Kind == format.KindManifest {
				continue
			}
			nextSet[x.Descriptor.Digest] = true
			if d, exists := oldSet[x.Descriptor.Digest]; exists {
				if d != x.Descriptor {
					return nil, corruptPlan("public descriptor differs")
				}
			} else {
				public = append(public, x)
			}
		}
		for d, descriptor := range oldSet {
			if !nextSet[d] {
				released = append(released, descriptor)
			}
		}
		for _, c := range g.Contributions {
			edit := byID[c.DocID]
			doc := edit.After
			records = append(records, format.DocRecord{DocID: c.DocID, SourceKey: doc.SourceKey, Fingerprint: edit.Fingerprint, Profile: analysis.ProfileFor(doc.Extraction.Language).Name, URL: doc.URL, FieldKeys: c.FieldKeys, Filters: c.Filters, Sorts: c.Sorts, Fragment: c.Fragment})
		}
	} else {
		prior := []format.Profile{}
		if old != nil {
			prior = old.Profiles
		}
		var install func(tree.Object) error
		if tx != nil && spool != nil && parent == nil {
			p.installed = make(map[format.Digest]format.Descriptor)
			install = func(object tree.Object) error {
				if prior, ok := p.installed[object.Descriptor.Digest]; ok && prior != object.Descriptor {
					return corruptPlan("installed object descriptor conflicts")
				}
				if err := tx.PutObject(object.Stored, object.Descriptor); err != nil {
					return err
				}
				p.installed[object.Descriptor.Digest] = object.Descriptor
				return nil
			}
		}
		delta, e := composeProfilesWithScratch(ctx, s.Fetch, o.Config, prior, edits, o.ScratchDir, parent == nil, recordSpool, install)
		if e != nil {
			return nil, e
		}
		profiles, public, released, records = delta.Profiles, delta.Objects, delta.Released, delta.Records
		p.Counters.DocumentsAnalysed = delta.Analysed
	}
	p.Manifest = format.Manifest{Lineage: base.Lineage, Revision: revision, Analyser: format.Analyser, Ranking: format.Ranking, Assets: assets, Profiles: profiles}
	stored, descriptor, err := format.Encode(p.Manifest)
	if err != nil {
		return nil, err
	}
	if descriptor.StoredSize > format.MaxManifestStoredSize {
		return nil, invalid("stored manifest exceeds 1 MiB")
	}
	p.ManifestObject = tree.Object{Descriptor: descriptor, Stored: stored}
	public = append(public, p.ManifestObject)
	if parent != nil {
		released = append(released, base.Manifest)
	}
	p.Head, err = headBytes(descriptor, client)
	if err != nil {
		return nil, err
	}
	p.Pointer = base
	p.Pointer.Revision = revision
	p.Pointer.Config = o.Config
	p.Pointer.IDs = registry
	p.Pointer.Manifest = descriptor
	p.Pointer.HeadTag = hashBytes(p.Head)
	if err = editPrivate(ctx, s.Fetch, p, base, edits, records, recordSpool, urlChanges, public, released); err != nil {
		return nil, err
	}
	if err = p.Pointer.Validate(false); err != nil {
		return nil, err
	}
	return p, nil
}

func urlMutations(ctx context.Context, fetch tree.Fetch, base state.Pointer, edits []documentEdit) ([]tree.Mutation, error) {
	kc := privateCollection(format.RoleKeys)
	owners := map[string]uint32{}
	looked := map[string]bool{}
	releases := map[string]uint32{}
	claims := map[string]uint32{}
	lookup := func(url string) (uint32, bool, error) {
		if looked[url] {
			id, ok := owners[url]
			return id, ok, nil
		}
		looked[url] = true
		v, ok, e := lookupPrivate(ctx, fetch, kc, base.URLs.Native(), format.TextKey(url))
		if e != nil {
			return 0, false, e
		}
		if ok {
			owners[url] = v.(format.KeyRow).DocID
		}
		id, ok := owners[url]
		return id, ok, nil
	}
	for _, edit := range edits {
		if edit.Before != nil {
			url := edit.Before.URL
			id, ok, e := lookup(url)
			if e != nil {
				return nil, e
			}
			if !ok || id != edit.ID {
				return nil, corruptPlan("old URL owner differs")
			}
			if edit.After == nil || edit.After.URL != url {
				releases[url] = edit.ID
			}
		}
		if edit.After != nil {
			if _, dup := claims[edit.After.URL]; dup {
				return nil, invalid("duplicate final URL")
			}
			claims[edit.After.URL] = edit.ID
		}
	}
	final := map[string]*tree.Item{}
	for url := range releases {
		final[url] = nil
	}
	for url, id := range claims {
		owner, exists, e := lookup(url)
		if e != nil {
			return nil, e
		}
		released, wasReleased := releases[url]
		if exists && owner != id && (!wasReleased || released != owner) {
			return nil, invalid("URL belongs to an unchanged holder")
		}
		if exists && owner == id {
			delete(final, url)
			continue
		}
		item, e := kc.Item(format.KeyRow{SourceKey: url, DocID: id})
		if e != nil {
			return nil, e
		}
		final[url] = &item
	}
	changes := []tree.Mutation{}
	for _, url := range ordered(final) {
		changes = append(changes, tree.Mutation{Key: format.TextKey(url), Item: final[url]})
	}
	return changes, nil
}

func sortObjects(objects []tree.Object) {
	slices.SortFunc(objects, func(a, b tree.Object) int {
		return strings.Compare(string(a.Descriptor.Digest), string(b.Descriptor.Digest))
	})
}
