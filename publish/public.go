package publish

import (
	"bytes"
	"context"
	"math"
	"os"
	"slices"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

type publicProof struct {
	Objects  []tree.Object
	Replaced []format.Descriptor
}

// checkPublic derives contextual collection roots from verified changes.
func checkPublic(ctx context.Context, fetch tree.Fetch, p *build.Plan, e envelope, private privateProof) (publicProof, error) {
	proof := publicProof{}
	if err := ctx.Err(); err != nil {
		return proof, err
	}
	if p.Parent != nil && !sameConfig(p.Parent.Pointer.Config, p.Pointer.Config) {
		return checkRebuiltPublic(ctx, fetch, p, e, private)
	}
	names := []string{"body", "title"}
	for _, name := range p.Pointer.Config.Metadata {
		names = append(names, "meta:"+name)
	}
	parents := map[string]format.Profile{}
	work := map[string][]verifiedChange{}
	if e.parentManifest != nil {
		for _, profile := range e.parentManifest.Profiles {
			parents[profile.Name] = profile
			work[profile.Name] = nil
		}
	}
	for _, change := range private.Changes {
		if change.Before != nil {
			if _, exists := parents[change.Before.Profile]; !exists {
				return proof, invalid("published contribution profile is absent")
			}
			old := change
			if change.After != nil && change.After.Profile != change.Before.Profile {
				old.After = nil
				old.Analysis = nil
			}
			work[change.Before.Profile] = append(work[change.Before.Profile], old)
		}
		if change.After != nil && (change.Before == nil || change.Before.Profile != change.After.Profile) {
			next := change
			next.Before = nil
			work[change.After.Profile] = append(work[change.After.Profile], next)
		}
		if change.Before != nil {
			proof.Replaced = append(proof.Replaced, change.Before.Fragment)
		}
		if change.Analysis != nil {
			proof.Objects = append(proof.Objects, change.Analysis.Fragment)
		}
	}
	profiles := make([]format.Profile, 0, len(work))
	profileNames := make([]string, 0, len(work))
	for name := range work {
		profileNames = append(profileNames, name)
	}
	slices.Sort(profileNames)
	for _, name := range profileNames {
		parent, exists := parents[name]
		if !exists {
			parent = format.Profile{Name: name, Terms: format.Root{Role: format.RoleTerms}, Stats: format.Root{Role: format.RoleStats}, Values: format.Root{Role: format.RoleValues}, Filters: format.Root{Role: format.RoleFilters}, Sorts: []format.SortRoot{}}
			for _, field := range names {
				parent.Fields = append(parent.Fields, format.Field{Name: field})
			}
		}
		if len(parent.Fields) != len(names) {
			return proof, invalid("published field configuration differs")
		}
		for i, field := range parent.Fields {
			if field.Name != names[i] {
				return proof, invalid("published field index differs")
			}
		}
		expected, delta, err := deriveProfile(ctx, fetch, parent, work[name], names, p.Parent == nil, p)
		if err != nil {
			return proof, err
		}
		proof.Objects = append(proof.Objects, delta.Objects...)
		proof.Replaced = append(proof.Replaced, delta.Replaced...)
		if expected.Documents != 0 {
			profiles = append(profiles, expected)
		}
	}
	if err := checkExpectedProfiles(p, profiles); err != nil {
		return proof, err
	}
	return proof, nil
}

func deriveProfile(ctx context.Context, fetch tree.Fetch, parent format.Profile, changes []verifiedChange, names []string, initial bool, plan *build.Plan) (format.Profile, publicProof, error) {
	proof := publicProof{}
	out := parent
	name := parent.Name
	changes = slices.Clone(changes)
	slices.SortFunc(changes, func(a, b verifiedChange) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	stats := tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: name}, FieldCount: uint32(len(names))}
	values := tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: name}}
	statEdits, valueEdits := []tree.Mutation{}, []tree.Mutation{}
	pages := []index.PageChange{}
	filters := []index.FilterChange{}
	sorts := []index.SortChange{}
	terms := make([][]index.FieldChange, len(names))
	for _, change := range changes {
		key := format.IDKey(change.ID)
		_, hasStat, err := tree.Lookup(ctx, fetch, stats, parent.Stats, key)
		if err != nil {
			return out, proof, err
		}
		item, hasValue, err := tree.Lookup(ctx, fetch, values, parent.Values, key)
		if err != nil {
			return out, proof, err
		}
		if hasStat != (change.Before != nil) || hasValue != hasStat {
			return out, proof, invalid("published profile membership differs from holder")
		}
		if change.Before != nil {
			v, err := values.Value(item)
			if err != nil {
				return out, proof, err
			}
			row := v.(format.ValueRow)
			if row.URL != change.Before.URL || row.Fragment != change.Before.Fragment {
				return out, proof, invalid("published values differ from holder")
			}
		}
		if page, ok := parent.PageOf(change.ID); ok != hasValue || ok && change.Before != nil && page != change.Before.Fragment {
			return out, proof, invalid("published page table differs from holder")
		}
		sm, vm := tree.Mutation{Key: key}, tree.Mutation{Key: key}
		fc, sc := index.FilterChange{ID: change.ID}, index.SortChange{ID: change.ID}
		before := map[string][]string{}
		after := map[string]*analysis.Analysis{}
		if change.Before != nil {
			for _, field := range change.Before.FieldKeys {
				before[field.Field] = field.Keys
			}
			fc.Before = contributionFilters(change.Before.Filters)
			sc.Before = change.Before.Sorts
		}
		if change.After != nil {
			if change.Analysis == nil {
				return out, proof, invalid("verified upsert has no analysis")
			}
			row := format.StatRow{DocDelta: change.ID, Fields: []format.FieldWords{}}
			for i := range change.Analysis.Fields {
				field := &change.Analysis.Fields[i]
				index := slices.Index(names, field.Name)
				if index < 0 {
					return out, proof, invalid("analysis field is outside configuration")
				}
				after[field.Name] = &field.Analysis
				row.Fields = append(row.Fields, format.FieldWords{Field: uint8(index), Words: field.Analysis.WordCount})
			}
			stat, err := stats.Item(row)
			if err != nil {
				return out, proof, err
			}
			value, err := values.Item(format.ValueRow{DocDelta: change.ID, URL: change.After.URL, Fragment: change.After.Fragment})
			if err != nil {
				return out, proof, err
			}
			sm.Item = &stat
			vm.Item = &value
			fragment := change.After.Fragment
			pages = append(pages, index.PageChange{ID: change.ID, Fragment: &fragment})
			fc.After = contributionFilters(change.After.Filters)
			sc.After = change.After.Sorts
		} else {
			pages = append(pages, index.PageChange{ID: change.ID})
		}
		statEdits = append(statEdits, sm)
		valueEdits = append(valueEdits, vm)
		filters = append(filters, fc)
		sorts = append(sorts, sc)
		for i, field := range names {
			old, exists := before[field]
			next, present := after[field]
			if exists || present {
				terms[i] = append(terms[i], index.FieldChange{ID: change.ID, Before: old, After: next})
			}
		}
	}
	add := func(result tree.Result) {
		proof.Objects = append(proof.Objects, result.Objects...)
		proof.Replaced = append(proof.Replaced, result.Replaced...)
	}
	sr, err := tree.Edit(ctx, fetch, stats, parent.Stats, statEdits)
	if err != nil {
		return out, proof, err
	}
	add(sr)
	out.Stats = sr.Root
	vr, err := tree.Edit(ctx, fetch, values, parent.Values, valueEdits)
	if err != nil {
		return out, proof, err
	}
	add(vr)
	out.Values = vr.Root
	if out.Pages, err = index.EditPages(parent.Pages, pages); err != nil {
		return out, proof, err
	}
	fr, err := index.EditFilters(ctx, fetch, name, parent.Filters, filters)
	if err != nil {
		return out, proof, err
	}
	add(fr)
	out.Filters = fr.Root
	sortsResult, err := index.EditSorts(ctx, fetch, name, parent.Sorts, sorts)
	if err != nil {
		return out, proof, err
	}
	out.Sorts = sortsResult.Roots
	add(tree.Result{Objects: sortsResult.Objects, Replaced: sortsResult.Replaced})
	count, aggregate, err := tree.Totals(out.Stats)
	if err != nil {
		return out, proof, err
	}
	vc, _, err := tree.Totals(out.Values)
	if err != nil {
		return out, proof, err
	}
	if count != vc || count > 0 && len(aggregate) != 2*len(names) {
		return out, proof, invalid("derived profile counts differ")
	}
	out.Documents = count
	out.Fields = make([]format.Field, len(names))
	if initial {
		out.Terms, err = verifyInitialTerms(ctx, name, names, changes, &proof, plan)
	} else {
		edits := make([]index.FieldChanges, len(names))
		for i, field := range names {
			edits[i] = index.FieldChanges{Field: field, Changes: terms[i]}
		}
		var tr tree.Result
		tr, err = index.EditProfileTerms(ctx, fetch, name, parent.Terms, edits)
		out.Terms = tr.Root
		add(tr)
	}
	if err != nil {
		return out, proof, err
	}
	if count == 0 && len(out.Terms.Entries) > 0 {
		return out, proof, invalid("empty profile retains terms")
	}
	for i, field := range names {
		out.Fields[i] = format.Field{Name: field}
		if count > 0 {
			if aggregate[2*i] > math.MaxUint32 {
				return out, proof, invalid("derived field count overflows")
			}
			out.Fields[i].Documents = uint32(aggregate[2*i])
			out.Fields[i].TotalWords = aggregate[2*i+1]
		}
	}
	if count == 0 && (len(out.Filters.Entries) != 0 || len(out.Values.Entries) != 0 || len(out.Sorts) != 0) {
		return out, proof, invalid("empty profile retains public rows")
	}
	return out, proof, nil
}

// verifyInitialTerms analyses each document once and rebuilds the shared
// terms tree from every configured field.
func verifyInitialTerms(ctx context.Context, profile string, names []string, changes []verifiedChange, proof *publicProof, plan *build.Plan) (format.Root, error) {
	document, field, term := 0, 0, 0
	var id uint32
	var analysed []index.FieldAnalysis
	metadata := make([]string, 0, len(names)-2)
	for _, name := range names[2:] {
		metadata = append(metadata, name[len("meta:"):])
	}
	return index.BuildTermsSorted(ctx, profile, os.TempDir(), 32768, func() (index.TermOccurrence, bool, error) {
		for {
			for field < len(analysed) {
				a := &analysed[field].Analysis
				if term < len(a.Terms) {
					row := index.TermOccurrence{ID: id, WordCount: a.WordCount, Field: analysed[field].Name, Term: a.Terms[term]}
					term++
					return row, true, nil
				}
				field, term = field+1, 0
			}
			analysed, field, term = nil, 0, 0
			if document == len(changes) {
				return index.TermOccurrence{}, false, nil
			}
			change := changes[document]
			document++
			if change.Before != nil || change.After == nil {
				return index.TermOccurrence{}, false, invalid("initial verification requires new input")
			}
			doc := change.Input
			if change.InputKey != "" {
				input, err := plan.SpooledChange(ctx, change.InputKey)
				if err != nil {
					return index.TermOccurrence{}, false, err
				}
				doc = input.Upsert
			}
			if doc == nil || doc.SourceKey != change.After.SourceKey || doc.URL != change.After.URL {
				return index.TermOccurrence{}, false, invalid("initial verification input identity differs")
			}
			fingerprint, err := build.Fingerprint(plan.Pointer.Config, *doc)
			if err != nil || fingerprint != change.After.Fingerprint {
				return index.TermOccurrence{}, false, invalid("initial verification input changed")
			}
			result, err := index.AnalyseDocument(ctx, profile, metadata, index.Document{ID: change.ID, URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction})
			if err != nil {
				return index.TermOccurrence{}, false, err
			}
			id = change.ID
			for _, f := range result.Fields {
				if slices.Contains(names, f.Name) {
					analysed = append(analysed, f)
				}
			}
		}
	}, func(object tree.Object) error {
		proof.Objects = append(proof.Objects, object)
		return nil
	})
}

func contributionFilters(rows []format.Filter) map[string][]string {
	out := map[string][]string{}
	for _, row := range rows {
		out[row.Field] = row.Values
	}
	return out
}
func checkExpectedProfiles(p *build.Plan, profiles []format.Profile) error {
	types := map[string]uint8{}
	var documents uint64
	for _, profile := range profiles {
		documents += uint64(profile.Documents)
		for _, sort := range profile.Sorts {
			if previous, exists := types[sort.Field]; exists && previous != sort.Type {
				return invalid("derived cross-profile sort type conflict")
			}
			types[sort.Field] = sort.Type
		}
	}
	live, _, err := tree.Totals(p.Pointer.Docs.Native())
	if err != nil {
		return err
	}
	if documents != uint64(live) {
		return invalid("derived profile and private live counts differ")
	}
	expected := format.Manifest{Lineage: p.Pointer.Lineage, Revision: p.Pointer.Revision, Analyser: format.Analyser, Ranking: format.Ranking, Assets: p.Manifest.Assets, Profiles: profiles}
	raw, d, err := format.Encode(expected)
	if err != nil {
		return err
	}
	if d != p.Pointer.Manifest || !bytes.Equal(raw, p.ManifestObject.Stored) {
		return invalid("candidate public roots or totals differ from contextual edits")
	}
	return nil
}
func checkRebuiltPublic(ctx context.Context, fetch tree.Fetch, p *build.Plan, e envelope, private privateProof) (publicProof, error) {
	proof := publicProof{}
	if !e.changes.Complete {
		return proof, invalid("configuration rebuild requires complete input")
	}
	documents := []index.Document{}
	assigned := map[string]uint32{}
	for _, change := range private.Changes {
		if change.After != nil {
			assigned[change.After.SourceKey] = change.ID
		}
	}
	for _, change := range e.changes.Changes {
		if change.Upsert == nil {
			continue
		}
		d := change.Upsert
		id, found := assigned[d.SourceKey]
		if !found {
			return proof, invalid("rebuilt document has no independently verified ID")
		}
		documents = append(documents, index.Document{ID: id, URL: d.URL, Title: d.Title, Extraction: d.Extraction})
	}
	result, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: p.Pointer.Lineage, Revision: p.Pointer.Revision, Metadata: p.Pointer.Config.Metadata, Assets: p.Manifest.Assets}, documents)
	if err != nil {
		return proof, err
	}
	if err = checkExpectedProfiles(p, result.Manifest.Profiles); err != nil {
		return proof, err
	}
	for _, o := range result.Objects {
		if o.Descriptor.Kind != format.KindManifest {
			proof.Objects = append(proof.Objects, o)
		}
	}
	refs, err := index.PublicReferences(e.parentManifest)
	if err != nil {
		return proof, err
	}
	seen := map[format.Digest]format.Descriptor{}
	for len(refs) > 0 {
		d := refs[len(refs)-1]
		refs = refs[:len(refs)-1]
		if prior, exists := seen[d.Digest]; exists {
			if prior != d {
				return proof, invalid("published descriptor conflict")
			}
			continue
		}
		seen[d.Digest] = d
		proof.Replaced = append(proof.Replaced, d)
		if d.Kind == format.KindFragment {
			continue
		}
		raw, err := fetch(ctx, d)
		if err != nil {
			return proof, err
		}
		record, err := format.DecodeRecord(raw, d, format.Context{})
		if err != nil {
			return proof, err
		}
		children, err := index.PublicReferences(record)
		if err != nil {
			return proof, err
		}
		refs = append(refs, children...)
	}
	return proof, nil
}
