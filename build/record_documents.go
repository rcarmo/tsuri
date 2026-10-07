package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"

	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

// recordDocumentPayload is opt-in; legacy private snapshots are not migrated.
type recordDocumentPayload struct {
	Analyser    string              `json:"analyser"`
	Metadata    []string            `json:"metadata"`
	Fingerprint string              `json:"fingerprint"`
	Upsert      Upsert              `json:"upsert"`
	Fields      index.FieldDocument `json:"fields"`
}
type RecordDocumentReport struct {
	DocumentsAnalysed uint64
	Routing           state.DocumentReport
	LookupCost        state.RecordCost
}
type RecordRouteCost struct {
	DocumentsRead uint64
	Cost          state.RecordCost
}

func recordSelection(names []string) ([]string, error) {
	selected := append([]string(nil), names...)
	sort.Strings(selected)
	// Reuse existing selection admission, including empty corpus handling.
	_, err := index.AnalyseDocumentFields(index.Document{}, selected)
	return selected, err
}
func decodeRecordPayload(d state.StoredDocument, selected []string) (recordDocumentPayload, error) {
	var p recordDocumentPayload
	if err := json.Unmarshal(d.Value, &p); err != nil {
		return p, err
	}
	if p.Analyser != analysis.AnalyserVersion || !reflect.DeepEqual(p.Metadata, selected) || p.Upsert.SourceKey != d.SourceKey || p.Fingerprint != Fingerprint(p.Upsert) || p.Fields.ID != 0 {
		return p, fmt.Errorf("incompatible or corrupt analysed document payload")
	}
	routes, err := recordFieldRoutes(p.Fields)
	if err != nil || !reflect.DeepEqual(routes, d.Routes) {
		return p, fmt.Errorf("analysed document routes mismatch")
	}
	return p, nil
}
func recordFieldRoutes(doc index.FieldDocument) ([]state.RecordRoute, error) {
	// Existing posting validation checks profiles/fields/term identities.
	if _, err := index.PostingsByField([]index.FieldDocument{doc}); err != nil {
		return nil, err
	}
	seen := map[state.RecordRoute]bool{}
	for _, f := range doc.Fields {
		seen[state.RecordRoute{Profile: f.Analysis.Profile, Field: f.Name}] = true
		for _, term := range f.Analysis.Terms {
			seen[state.RecordRoute{Profile: f.Analysis.Profile, Field: f.Name, Term: term.Key}] = true
		}
	}
	out := make([]state.RecordRoute, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	// Match the private store's hex-component lexical order (UTF-8 byte order).
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Profile != b.Profile {
			return a.Profile < b.Profile
		}
		if a.Field != b.Field {
			return a.Field < b.Field
		}
		return a.Term < b.Term
	})
	return out, nil
}

// PrepareRecordDocuments analyses only supplied changed extracted documents.
// The caller must hold metadata selection fixed for this corpus until migration.
func PrepareRecordDocuments(ctx context.Context, store state.RecordStore, parent state.VerifiedRecords, changes []Change, metadata []string) (state.RecordDelta, RecordDocumentReport, error) {
	report := RecordDocumentReport{}
	selected, err := recordSelection(metadata)
	if err != nil {
		return state.RecordDelta{}, report, err
	}
	config, err := json.Marshal(struct {
		Analyser string   `json:"analyser"`
		Metadata []string `json:"metadata"`
	}{analysis.AnalyserVersion, selected})
	if err != nil {
		return state.RecordDelta{}, report, err
	}
	persisted, configCost, configErr := store.Get(ctx, parent.Root(), "config/analysed-documents")
	report.LookupCost.NodesRead += configCost.NodesRead
	if configErr == nil && !bytes.Equal(persisted, config) {
		return state.RecordDelta{}, report, fmt.Errorf("analysed document selection requires migration")
	}
	if configErr != nil && (!errors.Is(configErr, state.ErrRecordMissing) || parent.Root() != "") {
		return state.RecordDelta{}, report, fmt.Errorf("analysed document configuration missing or corrupt")
	}
	inputs := make([]state.DocumentChange, 0, len(changes))
	seen := map[string]bool{}
	for _, c := range changes {
		if err = ctx.Err(); err != nil {
			return state.RecordDelta{}, report, err
		}
		key := c.Remove
		if c.Upsert != nil {
			if key != "" {
				return state.RecordDelta{}, report, fmt.Errorf("upsert and remove are exclusive")
			}
			key = c.Upsert.SourceKey
		}
		if key == "" || seen[key] {
			return state.RecordDelta{}, report, fmt.Errorf("invalid or duplicate document change")
		}
		seen[key] = true
		if c.Upsert == nil {
			inputs = append(inputs, state.DocumentChange{SourceKey: key, Delete: true})
			continue
		}
		old, cost, e := store.Document(ctx, parent.Root(), key)
		report.LookupCost.NodesRead += cost.NodesRead
		if e != nil && !errors.Is(e, state.ErrRecordMissing) {
			return state.RecordDelta{}, report, e
		}
		var p recordDocumentPayload
		if e == nil {
			p, e = decodeRecordPayload(old, selected)
			if e != nil {
				return state.RecordDelta{}, report, e
			}
			if p.Fingerprint == Fingerprint(*c.Upsert) {
				inputs = append(inputs, state.DocumentChange{SourceKey: key, Value: old.Value, Routes: old.Routes})
				continue
			}
		}
		fields, e := index.AnalyseDocumentFields(index.Document{Title: c.Upsert.Title, Extraction: c.Upsert.Extraction}, selected)
		if e != nil {
			return state.RecordDelta{}, report, e
		}
		routes, e := recordFieldRoutes(fields)
		if e != nil {
			return state.RecordDelta{}, report, e
		}
		p = recordDocumentPayload{Analyser: analysis.AnalyserVersion, Metadata: selected, Fingerprint: Fingerprint(*c.Upsert), Upsert: *c.Upsert, Fields: fields}
		data, e := json.Marshal(p)
		if e != nil {
			return state.RecordDelta{}, report, e
		}
		inputs = append(inputs, state.DocumentChange{SourceKey: key, Value: data, Routes: routes})
		report.DocumentsAnalysed++
	}
	delta, routing, err := store.PrepareDocuments(ctx, parent, inputs)
	report.Routing = routing
	if err != nil {
		return delta, report, err
	}
	// Even unchanged configuration is rechecked at final admission.
	delta, extra, err := store.ExtendDelta(ctx, delta, []state.RecordChange{{Key: "config/analysed-documents", Value: config}})
	report.Routing.Cost.NodesRead += extra.NodesRead
	report.Routing.Cost.NodesWritten += extra.NodesWritten
	return delta, report, err
}

// LoadRecordRoute loads only documents in the affected route. Returned fields
// are owned and can feed the existing posting builder with stable document IDs.
func LoadRecordRoute(ctx context.Context, store state.RecordStore, root string, route state.RecordRoute, metadata []string) ([]index.FieldDocument, RecordRouteCost, error) {
	return loadRecordRouteRange(ctx, store, root, route, metadata, 0, math.MaxUint32)
}

func loadRecordRouteRange(ctx context.Context, store state.RecordStore, root string, route state.RecordRoute, metadata []string, low, high uint32) ([]index.FieldDocument, RecordRouteCost, error) {
	report := RecordRouteCost{}
	selected, err := recordSelection(metadata)
	if err != nil {
		return nil, report, err
	}
	ids, cost, err := store.MembersRange(ctx, root, route, low, high)
	report.Cost = cost
	if err != nil {
		return nil, report, err
	}
	out := make([]index.FieldDocument, 0, len(ids))
	for _, id := range ids {
		d, c, e := store.DocumentByID(ctx, root, id)
		report.Cost.NodesRead += c.NodesRead
		if e != nil {
			return nil, report, e
		}
		p, e := decodeRecordPayload(d, selected)
		if e != nil {
			return nil, report, e
		}
		p.Fields.ID = id
		out = append(out, p.Fields)
		report.DocumentsRead++
	}
	return out, report, nil
}
