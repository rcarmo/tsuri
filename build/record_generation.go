package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

type RecordGeneration struct {
	Delta                 state.RecordDelta
	ParentRoot, ParentTag string
	Head                  []byte
	Manifest              format.FileRef
	Files                 map[string][]byte
	Unchanged             bool
}
type recordGenerationState struct {
	Manifest format.Manifest
	Head     []byte
}

// PrepareRecordGeneration assembles the persisted roots without legacy State.
// Compact root enumeration and full publication verification are not delta-bounded.
func PrepareRecordGeneration(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, lineage string, source index.NumericObjectSource) (RecordGeneration, error) {
	p := RecordGeneration{ParentRoot: parent.Root()}
	prior := recordGenerationState{}
	b, _, e := store.Get(ctx, parent.Root(), "generation/current")
	if e == nil {
		if e = json.Unmarshal(b, &prior); e != nil {
			return p, e
		}
		if prior.Manifest.Lineage != lineage {
			return p, fmt.Errorf("lineage change requires migration")
		}
		p.ParentTag = state.HeadTag(prior.Head)
	} else if !errors.Is(e, state.ErrRecordMissing) {
		return p, e
	} else if parent.Root() != "" {
		return p, fmt.Errorf("missing generation record; migration required")
	}
	filters, err := PrepareRecordFilters(ctx, store, parent, changes, metadata, opt, source)
	if err != nil {
		return p, err
	}
	p.Files = filters.Files
	if filters.Delta.Root() == parent.Root() {
		p.Unchanged = true
		p.Delta = filters.Delta
		p.Head = prior.Head
		h, e := format.DecodeHead(prior.Head)
		if e != nil {
			return p, e
		}
		p.Manifest = h.Manifest
		return p, nil
	}
	m := format.Manifest{Schema: format.FieldManifestSchema, Format: format.Version{Major: format.Major, Minor: format.Minor}, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: lineage, Revision: prior.Manifest.Revision + 1}
	records, _, err := store.PrefixRecords(ctx, filters.Delta.Root(), "field-stats/")
	if err != nil {
		return p, err
	}
	profiles := map[string][]format.FieldRoot{}
	for _, r := range records {
		parts := strings.Split(r.Key, "/")
		if len(parts) != 3 {
			continue
		}
		profileBytes, e := hex.DecodeString(parts[1])
		if e != nil {
			return p, e
		}
		fieldBytes, e := hex.DecodeString(parts[2])
		if e != nil {
			return p, e
		}
		profile, field := string(profileBytes), string(fieldBytes)
		var stats RecordFieldStats
		if e = json.Unmarshal(r.Value, &stats); e != nil {
			return p, e
		}
		root := format.FieldRoot{Name: field, Documents: stats.Documents, TotalWords: stats.TotalWords, QueryStats: stats.Directory}
		b, _, e := store.Get(ctx, filters.Delta.Root(), lexicalRecordKey(profile, field))
		if e == nil {
			if e = json.Unmarshal(b, &root.Postings); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		profiles[profile] = append(profiles[profile], root)
	}
	sortCounts, _, err := store.PrefixRecords(ctx, filters.Delta.Root(), "sort-counts/")
	if err != nil {
		return p, err
	}
	if len(sortCounts) > 0 {
		m.Sorts = map[string]string{}
	}
	for _, r := range sortCounts {
		name, e := hex.DecodeString(strings.TrimPrefix(r.Key, "sort-counts/"))
		if e != nil {
			return p, e
		}
		var counts RecordSortCounts
		if e = json.Unmarshal(r.Value, &counts); e != nil {
			return p, e
		}
		kind := format.SortString
		if counts.Number > 0 {
			kind = format.SortNumber
		}
		m.Sorts[string(name)] = kind
	}
	names := make([]string, 0, len(profiles))
	for profile := range profiles {
		names = append(names, profile)
	}
	sort.Strings(names)
	for _, profile := range names {
		fields := profiles[profile]
		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
		lang := format.LanguageRoot{Profile: profile, Fields: fields}
		for _, f := range fields {
			if f.Name == "body" {
				lang.Documents = f.Documents
				lang.TotalWords = f.TotalWords
				stats := f.QueryStats
				lang.QueryStats = &stats
			}
		}
		var columns RecordResultColumns
		b, _, e := store.Get(ctx, filters.Delta.Root(), resultColumnsKey(profile))
		if e != nil {
			return p, e
		}
		if e = json.Unmarshal(b, &columns); e != nil {
			return p, e
		}
		lang.QueryValues = &columns.Values
		lang.FragmentRefs = &columns.References
		b, _, e = store.Get(ctx, filters.Delta.Root(), filterRootKey(profile))
		if e == nil {
			var root format.Descriptor
			if e = json.Unmarshal(b, &root); e != nil {
				return p, e
			}
			lang.Filters = &root
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		for name := range m.Sorts {
			b, _, e = store.Get(ctx, filters.Delta.Root(), sortRootKey(profile, name))
			if errors.Is(e, state.ErrRecordMissing) {
				continue
			}
			if e != nil {
				return p, e
			}
			var root RecordSortRoot
			if e = json.Unmarshal(b, &root); e != nil {
				return p, e
			}
			if lang.SortValues == nil {
				lang.SortValues = map[string]format.Descriptor{}
			}
			lang.SortValues[name] = root.Directory
		}
		m.Languages = append(m.Languages, lang)
	}
	if len(m.Languages) == 0 {
		return p, fmt.Errorf("empty record generation not yet supported")
	}
	if err = m.Validate(); err != nil {
		return p, err
	}
	bytes, err := format.EncodeJSON(m)
	if err != nil {
		return p, err
	}
	sum := sha256.Sum256(bytes)
	digest := hex.EncodeToString(sum[:])
	p.Manifest = format.FileRef{Path: format.ManifestPath(digest), Digest: digest, Size: uint32(len(bytes))}
	p.Files[p.Manifest.Path] = bytes
	p.Head, err = format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: p.Manifest})
	if err != nil {
		return p, err
	}
	record, err := json.Marshal(recordGenerationState{Manifest: m, Head: p.Head})
	if err != nil {
		return p, err
	}
	p.Delta, _, err = store.ExtendDelta(ctx, filters.Delta, []state.RecordChange{{Key: "generation/current", Value: record}})
	return p, err
}
