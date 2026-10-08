package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"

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
// Manifest refresh is registry-sized; full publication verification is not delta-bounded.
func PrepareRecordGeneration(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string, opt index.Options, lineage string, source index.NumericObjectSource, options ...Option) (RecordGeneration, error) {
	p := RecordGeneration{ParentRoot: parent.Root()}
	prior := recordGenerationState{}
	b, _, e := store.Get(ctx, parent.Root(), "generation/current")
	if e == nil {
		if e = json.Unmarshal(b, &prior); e != nil {
			return p, e
		}
		if err := prior.Manifest.Validate(); err != nil {
			return p, err
		}
		head, e := format.DecodeHead(prior.Head)
		if e != nil {
			return p, e
		}
		encoded, e := format.EncodeJSON(prior.Manifest)
		if e != nil {
			return p, e
		}
		digest := sha256.Sum256(encoded)
		if head.Manifest.Digest != hex.EncodeToString(digest[:]) || uint64(head.Manifest.Size) != uint64(len(encoded)) {
			return p, fmt.Errorf("inconsistent private generation")
		}
		if prior.Manifest.Schema != format.FieldManifestSchema {
			return p, fmt.Errorf("record generation schema requires migration")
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
	cfg := config{}
	for _, option := range options {
		option(&cfg)
	}
	clientRefs := prior.Manifest.Client
	clientFiles := map[string][]byte{}
	clientChanged := false
	if cfg.client != nil {
		refs, e := format.ClientRefs(cfg.client)
		if e != nil {
			return p, e
		}
		a, _ := json.Marshal(refs)
		b, _ := json.Marshal(clientRefs)
		clientChanged = string(a) != string(b)
		clientRefs = refs
		for _, ref := range refs {
			for _, asset := range cfg.client {
				if filepath.Base(ref.Path) == asset.Name {
					clientFiles[ref.Path] = append([]byte(nil), asset.Data...)
				}
			}
		}
	}
	filters, err := PrepareRecordFilters(ctx, store, parent, changes, metadata, opt, source)
	if err != nil {
		return p, err
	}
	p.Files = filters.Files
	for path, b := range clientFiles {
		p.Files[path] = b
	}
	if filters.Delta.Root() == parent.Root() && !clientChanged {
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
	if prior.Manifest.Revision == math.MaxUint64 {
		return p, fmt.Errorf("record generation revision exhausted")
	}
	m := format.Manifest{Schema: format.FieldManifestSchema, Format: format.Version{Major: format.Major, Minor: format.Minor}, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: lineage, Revision: prior.Manifest.Revision + 1, Client: clientRefs}
	profiles := map[string][]format.FieldRoot{}
	for _, lang := range prior.Manifest.Languages {
		profiles[lang.Profile] = append([]format.FieldRoot(nil), lang.Fields...)
	}
	affected := map[fieldIdentity]bool{}
	for _, route := range filters.Sorts.Columns.Lexical.Stats.Wrappers.Buckets.Documents.Routing.Routes {
		affected[fieldIdentity{route.Profile, route.Field}] = true
	}
	for identity := range affected {
		fields := profiles[identity.profile]
		kept := make([]format.FieldRoot, 0, len(fields)+1)
		for _, field := range fields {
			if field.Name != identity.field {
				kept = append(kept, field)
			}
		}
		b, _, e := store.Get(ctx, filters.Delta.Root(), fieldStatsKey(identity.profile, identity.field))
		if errors.Is(e, state.ErrRecordMissing) {
			profiles[identity.profile] = kept
			continue
		}
		if e != nil {
			return p, e
		}
		var stats RecordFieldStats
		if e = json.Unmarshal(b, &stats); e != nil {
			return p, e
		}
		root := format.FieldRoot{Name: identity.field, Documents: stats.Documents, TotalWords: stats.TotalWords, QueryStats: stats.Directory}
		b, _, e = store.Get(ctx, filters.Delta.Root(), lexicalRecordKey(identity.profile, identity.field))
		if e == nil {
			if e = json.Unmarshal(b, &root.Postings); e != nil {
				return p, e
			}
		} else if !errors.Is(e, state.ErrRecordMissing) {
			return p, e
		}
		profiles[identity.profile] = append(kept, root)
	}
	for profile, fields := range profiles {
		if len(fields) == 0 {
			delete(profiles, profile)
		}
	}
	if len(prior.Manifest.Sorts) > 0 {
		m.Sorts = map[string]string{}
		for name, kind := range prior.Manifest.Sorts {
			m.Sorts[name] = kind
		}
	}
	sortNames := map[string]bool{}
	selected, e := recordSelection(metadata)
	if e != nil {
		return p, e
	}
	for _, change := range changes {
		key := change.Remove
		if change.Upsert != nil {
			key = change.Upsert.SourceKey
		}
		for _, root := range []string{parent.Root(), filters.Delta.Root()} {
			d, _, e := store.Document(ctx, root, key)
			if errors.Is(e, state.ErrRecordMissing) {
				continue
			}
			if e != nil {
				return p, e
			}
			payload, e := decodeRecordPayload(d, selected)
			if e != nil {
				return p, e
			}
			for _, field := range sortFields(payload.Upsert.Extraction) {
				sortNames[field.Field] = true
			}
		}
	}
	for name := range sortNames {
		b, _, e := store.Get(ctx, filters.Delta.Root(), sortCountsKey(name))
		if errors.Is(e, state.ErrRecordMissing) {
			delete(m.Sorts, name)
			continue
		}
		if e != nil {
			return p, e
		}
		var counts RecordSortCounts
		if e = json.Unmarshal(b, &counts); e != nil {
			return p, e
		}
		kind := format.SortString
		if counts.Number > 0 {
			kind = format.SortNumber
		}
		if m.Sorts == nil {
			m.Sorts = map[string]string{}
		}
		m.Sorts[name] = kind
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
	head := format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: p.Manifest}
	if entry, ok := format.ClientEntryRef(clientRefs); ok {
		head.Client = &entry
	}
	p.Head, err = format.EncodeJSON(head)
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
