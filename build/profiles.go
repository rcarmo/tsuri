package build

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/internal/documentrecord"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// documentEdit holds only effective, assigned changes after fingerprint checks.
type documentEdit struct {
	ID          uint32
	Before      *format.DocRecord
	After       *Document
	Fingerprint format.Digest
	spool       *ChangeSpool
}

type profileDelta struct {
	Profiles []format.Profile
	Objects  []tree.Object
	Released []format.Descriptor
	Records  []format.DocRecord
	Analysed uint64
}

type profileChange struct {
	id     uint32
	before *format.DocRecord
	after  *index.DocumentAnalysis
	url    string
}
type profileWork struct {
	parent  *format.Profile
	changes []profileChange
}

type publicDelta struct {
	objects  map[format.Digest]tree.Object
	released map[format.Digest]format.Descriptor
	install  func(tree.Object) error
}

func (d *publicDelta) emit(object tree.Object) error {
	if d.install != nil {
		if err := d.install(object); err != nil {
			return err
		}
		// Other collection builders may emit the same digest in memory. Keep
		// those objects in the ordinary delta until their bodies are reconciled.
		if object.Descriptor.Kind == format.KindFragment {
			object.Stored = nil
		}
	}
	if old, exists := d.objects[object.Descriptor.Digest]; exists && (old.Descriptor != object.Descriptor || !bytes.Equal(old.Stored, object.Stored)) {
		return corruptPlan("conflicting composed public object")
	}
	d.objects[object.Descriptor.Digest] = object
	return nil
}

func (d *publicDelta) add(result tree.Result) {
	for _, o := range result.Objects {
		d.objects[o.Descriptor.Digest] = o
	}
	for _, r := range result.Replaced {
		d.released[r.Digest] = r
	}
}
func (d *publicDelta) finish(out *profileDelta) error {
	for digest, old := range d.released {
		if object, live := d.objects[digest]; live {
			if old != object.Descriptor {
				return invalid("reintroduced public descriptor differs")
			}
			delete(d.objects, digest)
			delete(d.released, digest)
		}
	}
	out.Objects = make([]tree.Object, 0, len(d.objects))
	for _, o := range d.objects {
		out.Objects = append(out.Objects, o)
	}
	sort.Slice(out.Objects, func(i, j int) bool { return out.Objects[i].Descriptor.Digest < out.Objects[j].Descriptor.Digest })
	out.Released = make([]format.Descriptor, 0, len(d.released))
	for _, r := range d.released {
		out.Released = append(out.Released, r)
	}
	sort.Slice(out.Released, func(i, j int) bool { return out.Released[i].Digest < out.Released[j].Digest })
	return nil
}

func configuredFields(config state.Config) ([]string, error) {
	if err := config.Validate(); err != nil {
		return nil, invalid("invalid profile configuration")
	}
	if len(config.Metadata) > 254 {
		return nil, invalid("metadata field indices exceed uint8")
	}
	names := []string{"body", "title"}
	for _, name := range config.Metadata {
		names = append(names, "meta:"+name)
	}
	return names, nil
}
func validateProfileSet(profiles []format.Profile) error {
	return (format.Manifest{Lineage: "profiles", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking, Profiles: profiles}).Validate()
}

// composeProfiles derives the public delta. URL ownership and ID allocation
// belong to the private controller.
func composeProfiles(ctx context.Context, fetch tree.Fetch, config state.Config, parents []format.Profile, edits []documentEdit) (profileDelta, error) {
	return composeProfilesWithScratch(ctx, fetch, config, parents, edits, "", false, nil, nil)
}

func composeProfilesWithScratch(ctx context.Context, fetch tree.Fetch, config state.Config, parents []format.Profile, edits []documentEdit, scratch string, initial bool, records *documentrecord.Spool, install func(tree.Object) error) (output profileDelta, resultErr error) {
	if err := ctx.Err(); err != nil {
		return profileDelta{}, err
	}
	var spool *fieldSpool
	if initial && len(edits) > 0 {
		var err error
		spool, err = newFieldSpool(scratch)
		if err != nil {
			return profileDelta{}, err
		}
		defer func() {
			if err := spool.close(); err != nil {
				output = profileDelta{}
				resultErr = errors.Join(resultErr, err)
			}
		}()
	}
	names, err := configuredFields(config)
	if err != nil {
		return profileDelta{}, err
	}
	if err := validateProfileSet(parents); err != nil {
		return profileDelta{}, err
	}
	work := make(map[string]*profileWork, len(parents))
	for i := range parents {
		p := &parents[i]
		if len(p.Fields) != len(names) {
			return profileDelta{}, &state.Error{Code: state.CodeConfigChangeRequiresComplete, Message: "profile field selection changed"}
		}
		count, aggregate, err := tree.Totals(p.Stats)
		if err != nil {
			return profileDelta{}, err
		}
		if count == 0 || count != p.Documents || len(aggregate) != 2*len(names) {
			return profileDelta{}, invalid("parent profile statistics differ")
		}
		for j, field := range p.Fields {
			if field.Name != names[j] {
				return profileDelta{}, &state.Error{Code: state.CodeConfigChangeRequiresComplete, Message: "profile field indices changed"}
			}
			if aggregate[2*j] != uint64(field.Documents) || aggregate[2*j+1] != field.TotalWords {
				return profileDelta{}, invalid("parent field totals differ from aggregates")
			}
		}
		work[p.Name] = &profileWork{parent: p}
	}
	get := func(name string) *profileWork {
		if work[name] == nil {
			work[name] = &profileWork{}
		}
		return work[name]
	}
	out := profileDelta{Profiles: make([]format.Profile, 0, len(work))}
	if records == nil {
		out.Records = make([]format.DocRecord, 0, len(edits))
	}
	delta := publicDelta{objects: make(map[format.Digest]tree.Object), released: make(map[format.Digest]format.Descriptor), install: install}
	ids := make(map[uint32]bool, len(edits))
	private := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	if records != nil {
		edits = slices.Clone(edits)
		sort.Slice(edits, func(i, j int) bool { return edits[i].ID < edits[j].ID })
	}
	for _, edit := range edits {
		if err := ctx.Err(); err != nil {
			return profileDelta{}, err
		}
		if ids[edit.ID] || edit.Before == nil && edit.After == nil {
			return profileDelta{}, invalid("duplicate or empty assigned document edit")
		}
		ids[edit.ID] = true
		if edit.Before != nil {
			if edit.Before.DocID != edit.ID {
				return profileDelta{}, invalid("previous record ID differs")
			}
			if _, err := private.Item(*edit.Before); err != nil {
				return profileDelta{}, err
			}
			if w := work[edit.Before.Profile]; w == nil || w.parent == nil {
				return profileDelta{}, invalid("previous record profile is absent")
			}
			delta.released[edit.Before.Fragment.Digest] = edit.Before.Fragment
		}
		var analysed *index.DocumentAnalysis
		var doc Document
		profile := ""
		if edit.After != nil {
			if !edit.Fingerprint.Valid() {
				return profileDelta{}, invalid("missing canonical changed-document fingerprint")
			}
			if edit.spool != nil {
				change, e := edit.spool.Get(ctx, edit.After.SourceKey)
				if e != nil {
					return profileDelta{}, e
				}
				if change.Upsert == nil || change.Upsert.URL != edit.After.URL || change.Upsert.Title != edit.After.Title {
					return profileDelta{}, invalid("spooled document identity changed")
				}
				doc = *change.Upsert
				fp, e := Fingerprint(config, doc)
				if e != nil {
					return profileDelta{}, e
				}
				if fp != edit.Fingerprint {
					return profileDelta{}, invalid("spooled document changed during preparation")
				}
			} else {
				doc, err = normaliseDocument(*edit.After)
				if err != nil {
					return profileDelta{}, err
				}
			}
			if edit.Before != nil && edit.Before.SourceKey != doc.SourceKey {
				return profileDelta{}, invalid("source key changed for a live assigned ID")
			}
			profile = analysis.ProfileFor(doc.Extraction.Language).Name
			result, err := index.AnalyseDocument(ctx, profile, config.Metadata, index.Document{ID: edit.ID, URL: doc.URL, Title: doc.Title, Extraction: doc.Extraction})
			if err != nil {
				return profileDelta{}, err
			}
			if spool != nil {
				if err := spool.append(ctx, profile, edit.ID, result.Fields); err != nil {
					return profileDelta{}, err
				}
			}
			analysed = &result
			out.Analysed++
			c := result.Contribution
			row := format.DocRecord{DocID: edit.ID, SourceKey: doc.SourceKey, Fingerprint: edit.Fingerprint, Profile: profile, URL: doc.URL, FieldKeys: c.FieldKeys, Filters: c.Filters, Sorts: c.Sorts, Fragment: c.Fragment}
			if _, err := private.Item(row); err != nil {
				return profileDelta{}, err
			}
			if records != nil {
				if err := records.Append(ctx, row); err != nil {
					return profileDelta{}, err
				}
				// Profile composition needs counts, filters, sorts and the fragment
				// descriptor; document field keys now belong to scratch.
				result.Contribution.FieldKeys = nil
			} else {
				out.Records = append(out.Records, row)
			}
			if err := delta.emit(result.Fragment); err != nil {
				return profileDelta{}, err
			}
			if install != nil {
				result.Fragment.Stored = nil
			}
		}
		if edit.Before != nil && (analysed == nil || edit.Before.Profile != profile) {
			w := get(edit.Before.Profile)
			w.changes = append(w.changes, profileChange{id: edit.ID, before: edit.Before})
		}
		if analysed != nil {
			change := profileChange{id: edit.ID, after: analysed, url: doc.URL}
			if edit.Before != nil && edit.Before.Profile == profile {
				change.before = edit.Before
			}
			w := get(profile)
			w.changes = append(w.changes, change)
		}
	}
	if spool != nil {
		if err := spool.seal(); err != nil {
			return profileDelta{}, err
		}
	}
	if records != nil {
		if err := records.Seal(); err != nil {
			return profileDelta{}, err
		}
	}
	for _, name := range ordered(work) {
		p, err := composeOneProfile(ctx, fetch, name, names, work[name], &delta, scratch, initial, spool)
		if err != nil {
			return profileDelta{}, err
		}
		if p != nil {
			out.Profiles = append(out.Profiles, *p)
		}
	}
	sortTypes := make(map[string]uint8)
	for _, p := range out.Profiles {
		for _, root := range p.Sorts {
			if kind, exists := sortTypes[root.Field]; exists && kind != root.Type {
				return profileDelta{}, index.ErrSortTypeConflict
			}
			sortTypes[root.Field] = root.Type
		}
	}
	if err := validateProfileSet(out.Profiles); err != nil {
		return profileDelta{}, err
	}
	if err := delta.finish(&out); err != nil {
		return profileDelta{}, err
	}
	sort.Slice(out.Records, func(i, j int) bool { return out.Records[i].DocID < out.Records[j].DocID })
	if err := ctx.Err(); err != nil {
		return profileDelta{}, err
	}
	return out, nil
}

func emptyProfile(name string, names []string) format.Profile {
	p := format.Profile{Name: name, Terms: format.Root{Role: format.RoleTerms}, Stats: format.Root{Role: format.RoleStats}, Values: format.Root{Role: format.RoleValues}, Filters: format.Root{Role: format.RoleFilters}, Fields: make([]format.Field, len(names)), Sorts: []format.SortRoot{}}
	for i, name := range names {
		p.Fields[i] = format.Field{Name: name}
	}
	return p
}

func composeOneProfile(ctx context.Context, fetch tree.Fetch, name string, names []string, work *profileWork, delta *publicDelta, scratch string, initial bool, spool *fieldSpool) (*format.Profile, error) {
	parent := emptyProfile(name, names)
	if work.parent != nil {
		parent = *work.parent
	}
	changes := slices.Clone(work.changes)
	sort.Slice(changes, func(i, j int) bool { return changes[i].id < changes[j].id })
	indices := make(map[string]uint8, len(names))
	for i, field := range names {
		indices[field] = uint8(i)
	}
	statCollection := tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: name}, FieldCount: uint32(len(names))}
	valueCollection := tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: name}}
	stats, values := make([]tree.Mutation, 0, len(changes)), make([]tree.Mutation, 0, len(changes))
	pages := make([]index.PageChange, 0, len(changes))
	fields := make([][]index.FieldChange, len(names))
	filters := make([]index.FilterChange, 0, len(changes))
	sorts := make([]index.SortChange, 0, len(changes))
	for _, change := range changes {
		if err := checkPreviousRows(ctx, fetch, statCollection, valueCollection, parent, change, indices); err != nil {
			return nil, err
		}
		beforeFields := make(map[string][]string)
		filter := index.FilterChange{ID: change.id}
		sortChange := index.SortChange{ID: change.id}
		if change.before != nil {
			for _, field := range change.before.FieldKeys {
				if _, ok := indices[field.Field]; !ok {
					return nil, invalid("previous field outside configured selection")
				}
				beforeFields[field.Field] = field.Keys
			}
			filter.Before = filterMap(change.before.Filters)
			sortChange.Before = change.before.Sorts
		}
		afterFields := make(map[string]*analysis.Analysis)
		statMutation, valueMutation := tree.Mutation{Key: format.IDKey(change.id)}, tree.Mutation{Key: format.IDKey(change.id)}
		if change.after != nil {
			row := format.StatRow{DocDelta: change.id, Fields: make([]format.FieldWords, 0, len(change.after.Fields))}
			for i := range change.after.Fields {
				field := &change.after.Fields[i]
				index, ok := indices[field.Name]
				if !ok {
					return nil, invalid("changed analysis field outside selection")
				}
				afterFields[field.Name] = &field.Analysis
				row.Fields = append(row.Fields, format.FieldWords{Field: index, Words: field.Analysis.WordCount})
			}
			stat, err := statCollection.Item(row)
			if err != nil {
				return nil, err
			}
			statMutation.Item = &stat
			value, err := valueCollection.Item(format.ValueRow{DocDelta: change.id, URL: change.url, Fragment: change.after.Fragment.Descriptor})
			if err != nil {
				return nil, err
			}
			valueMutation.Item = &value
			fragment := change.after.Fragment.Descriptor
			pages = append(pages, index.PageChange{ID: change.id, Fragment: &fragment})
			filter.After = filterMap(change.after.Contribution.Filters)
			sortChange.After = change.after.Contribution.Sorts
		}
		for i, name := range names {
			before, old := beforeFields[name]
			after, new := afterFields[name]
			if old || new {
				fields[i] = append(fields[i], index.FieldChange{ID: change.id, Before: before, After: after})
			}
		}
		if change.after == nil {
			pages = append(pages, index.PageChange{ID: change.id})
		}
		stats = append(stats, statMutation)
		values = append(values, valueMutation)
		filters = append(filters, filter)
		sorts = append(sorts, sortChange)
	}
	statResult, err := tree.Edit(ctx, fetch, statCollection, parent.Stats, stats)
	if err != nil {
		return nil, err
	}
	delta.add(statResult)
	valueResult, err := tree.Edit(ctx, fetch, valueCollection, parent.Values, values)
	if err != nil {
		return nil, err
	}
	delta.add(valueResult)
	filterResult, err := index.EditFilters(ctx, fetch, name, parent.Filters, filters)
	if err != nil {
		return nil, err
	}
	delta.add(filterResult)
	sortResult, err := index.EditSorts(ctx, fetch, name, parent.Sorts, sorts)
	if err != nil {
		return nil, err
	}
	delta.add(tree.Result{Objects: sortResult.Objects, Replaced: sortResult.Replaced})
	count, aggregate, err := tree.Totals(statResult.Root)
	if err != nil {
		return nil, err
	}
	valueCount, _, err := tree.Totals(valueResult.Root)
	if err != nil {
		return nil, err
	}
	if count != valueCount {
		return nil, invalid("statistics and values document counts differ")
	}
	p := emptyProfile(name, names)
	p.Documents = count
	p.Stats = statResult.Root
	p.Values = valueResult.Root
	if p.Pages, err = index.EditPages(parent.Pages, pages); err != nil {
		return nil, err
	}
	p.Filters = filterResult.Root
	p.Sorts = sortResult.Roots
	if count != 0 && len(aggregate) != 2*len(names) {
		return nil, invalid("statistics field aggregate length differs")
	}
	if initial {
		p.Terms, err = initialTerms(ctx, name, names, scratch, spool, delta)
	} else {
		edits := make([]index.FieldChanges, len(names))
		for i, field := range names {
			edits[i] = index.FieldChanges{Field: field, Changes: fields[i]}
		}
		var result tree.Result
		result, err = index.EditProfileTerms(ctx, fetch, name, parent.Terms, edits)
		p.Terms = result.Root
		delta.add(result)
	}
	if err != nil {
		return nil, err
	}
	if count == 0 && len(p.Terms.Entries) != 0 {
		return nil, invalid("empty profile retains term rows")
	}
	for i := range names {
		if count > 0 {
			if aggregate[2*i] > math.MaxUint32 {
				return nil, invalid("field document count overflow")
			}
			p.Fields[i].Documents = uint32(aggregate[2*i])
			p.Fields[i].TotalWords = aggregate[2*i+1]
		}
	}
	if count == 0 {
		if len(p.Filters.Entries) != 0 || len(p.Values.Entries) != 0 || len(p.Sorts) != 0 {
			return nil, invalid("empty profile retains public rows")
		}
		return nil, nil
	}
	return &p, nil
}

// initialTerms spools an empty parent's occurrences without building the
// corpus-wide key-to-postings map used by the incremental editor.
func initialTerms(ctx context.Context, profile string, fields []string, scratch string, spool *fieldSpool, delta *publicDelta) (root format.Root, resultErr error) {
	if scratch == "" {
		scratch = os.TempDir()
	}
	if spool == nil {
		return format.Root{}, invalid("missing initial field spool")
	}
	// Fields are read one after another; the sort orders them by key.
	at := 0
	var next func() (index.TermOccurrence, bool, error)
	closeSource := func() error { return nil }
	source := func() (index.TermOccurrence, bool, error) {
		for at < len(fields) {
			if next == nil {
				var err error
				next, closeSource, err = spool.source(profile, fields[at])
				if err != nil {
					return index.TermOccurrence{}, false, err
				}
			}
			row, ok, err := next()
			if err != nil || ok {
				row.Field = fields[at]
				return row, ok, err
			}
			err = closeSource()
			next, closeSource = nil, func() error { return nil }
			if err != nil {
				return index.TermOccurrence{}, false, err
			}
			at++
		}
		return index.TermOccurrence{}, false, nil
	}
	root, resultErr = index.BuildTermsSorted(ctx, profile, scratch, 32768, source, delta.emit)
	resultErr = errors.Join(resultErr, closeSource())
	for _, field := range fields {
		if resultErr == nil {
			resultErr = spool.discard(profile, field)
		}
	}
	if resultErr != nil {
		return format.Root{}, resultErr
	}
	return root, nil
}

func filterMap(rows []format.Filter) map[string][]string {
	result := make(map[string][]string, len(rows))
	for _, row := range rows {
		result[row.Field] = row.Values
	}
	return result
}

func checkPreviousRows(ctx context.Context, fetch tree.Fetch, stats, values tree.Collection, parent format.Profile, change profileChange, indices map[string]uint8) error {
	expected := change.before != nil
	stat, present, err := tree.Lookup(ctx, fetch, stats, parent.Stats, format.IDKey(change.id))
	if err != nil {
		return err
	}
	if present != expected {
		return invalid("previous statistics membership differs")
	}
	value, valuePresent, err := tree.Lookup(ctx, fetch, values, parent.Values, format.IDKey(change.id))
	if err != nil {
		return err
	}
	if valuePresent != expected {
		return invalid("previous values membership differs")
	}
	if !expected {
		return nil
	}
	v, err := values.Value(value)
	if err != nil {
		return err
	}
	row := v.(format.ValueRow)
	if row.URL != change.before.URL || row.Fragment != change.before.Fragment {
		return invalid("previous values differ from document record")
	}
	s, err := stats.Value(stat)
	if err != nil {
		return err
	}
	oldFields := s.(format.StatRow).Fields
	if len(oldFields) != len(change.before.FieldKeys) {
		return invalid("previous statistics field presence differs")
	}
	for i, field := range change.before.FieldKeys {
		index, ok := indices[field.Field]
		if !ok || oldFields[i].Field != index {
			return invalid("previous statistics field index differs")
		}
	}
	return nil
}
