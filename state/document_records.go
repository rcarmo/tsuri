package state

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
)

// RecordRoute identifies a private reverse membership, not a public object.
// Empty Term identifies field membership, including fields without occurrences.
type RecordRoute struct {
	Profile string `json:"profile"`
	Field   string `json:"field"`
	Term    string `json:"term"`
}
type StoredDocument struct {
	ID        uint32        `json:"id"`
	SourceKey string        `json:"source_key"`
	Value     []byte        `json:"value"`
	Routes    []RecordRoute `json:"routes"`
}
type DocumentChange struct {
	SourceKey string
	Value     []byte
	Routes    []RecordRoute
	Delete    bool
}
type RecordRouteChange struct {
	Route RecordRoute
	IDs   []uint32
}
type DocumentReport struct {
	RouteChanges                    []RecordRouteChange
	DocumentsRead, DocumentsChanged uint64
	Routes                          []RecordRoute
	Cost                            RecordCost
}

func keyPart(s string) string { return hex.EncodeToString([]byte(s)) }
func routePrefix(r RecordRoute) string {
	return "member/" + keyPart(r.Profile) + "/" + keyPart(r.Field) + "/" + keyPart(r.Term) + "/"
}
func memberKey(r RecordRoute, id uint32) string { return fmt.Sprintf("%s%08x", routePrefix(r), id) }
func canonicalRoutes(routes []RecordRoute) ([]RecordRoute, error) {
	out := append([]RecordRoute(nil), routes...)
	for _, r := range out {
		if r.Profile == "" || !format.SearchFieldName(r.Field) || !utf8.ValidString(r.Profile) || !utf8.ValidString(r.Term) || strings.ContainsRune(r.Profile, 0) || strings.ContainsRune(r.Term, 0) || len(memberKey(r, 0)) > 4096 {
			return nil, fmt.Errorf("invalid private document route")
		}
	}
	sort.Slice(out, func(i, j int) bool { return routePrefix(out[i]) < routePrefix(out[j]) })
	unique := out[:0]
	for _, r := range out {
		if len(unique) == 0 || unique[len(unique)-1] != r {
			unique = append(unique, r)
		}
	}
	if len(unique) == 0 {
		return nil, nil
	}
	return unique, nil
}
func (t *recordTxn) get(root, key string) ([]byte, error) {
	for depth := 0; root != ""; depth++ {
		if depth > 128 {
			return nil, fmt.Errorf("private record tree too deep")
		}
		n, err := t.load(root)
		if err != nil {
			return nil, err
		}
		if n.Key == key {
			return append([]byte(nil), n.Value...), nil
		}
		if key < n.Key {
			root = n.Left
		} else {
			root = n.Right
		}
	}
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	return nil, ErrRecordMissing
}
func decodeDocument(data []byte, source string) (StoredDocument, error) {
	var d StoredDocument
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return d, fmt.Errorf("trailing document data")
	}
	routes, err := canonicalRoutes(d.Routes)
	if err != nil || d.SourceKey != source || !reflect.DeepEqual(routes, d.Routes) {
		return d, fmt.Errorf("corrupt private document")
	}
	return d, nil
}

// Document reads only a single document lookup path, returning owned payloads.
func (s RecordStore) Document(ctx context.Context, root, source string) (StoredDocument, RecordCost, error) {
	t := s.transaction(ctx)
	if !validRecordRoot(root) {
		return StoredDocument{}, t.cost, fmt.Errorf("invalid root")
	}
	b, err := t.get(root, "doc/"+keyPart(source))
	if err != nil {
		return StoredDocument{}, t.cost, err
	}
	d, err := decodeDocument(b, source)
	return d, t.cost, err
}

// PrepareDocuments persists stable IDs, document routes and individual reverse
// memberships in the same atomic root. It reads no unrelated document payloads.
func (s RecordStore) PrepareDocuments(ctx context.Context, parent VerifiedRecords, changes []DocumentChange) (RecordDelta, DocumentReport, error) {
	report := DocumentReport{}
	if err := ctx.Err(); err != nil {
		return RecordDelta{}, report, err
	}
	if err := s.accepts(parent); err != nil {
		return RecordDelta{}, report, err
	}
	ordered := append([]DocumentChange(nil), changes...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].SourceKey < ordered[j].SourceKey })
	for i, c := range ordered {
		if c.SourceKey == "" || !utf8.ValidString(c.SourceKey) || len("doc/"+keyPart(c.SourceKey)) > 4096 || (i > 0 && ordered[i-1].SourceKey == c.SourceKey) || (c.Delete && (len(c.Value) != 0 || len(c.Routes) != 0)) {
			return RecordDelta{}, report, fmt.Errorf("invalid document changes")
		}
		if _, err := canonicalRoutes(c.Routes); err != nil {
			return RecordDelta{}, report, err
		}
	}
	t := s.transaction(ctx)
	root := parent.Root()
	updates := []RecordChange{}
	affected := map[RecordRoute]bool{}
	changedIDs := map[RecordRoute]map[uint32]bool{}
	var next uint64
	counterLoaded, counterChanged := false, false
	for _, c := range ordered {
		oldBytes, err := t.get(root, "doc/"+keyPart(c.SourceKey))
		live := err == nil
		if err != nil && !errors.Is(err, ErrRecordMissing) {
			return RecordDelta{}, report, err
		}
		var old StoredDocument
		if live {
			old, err = decodeDocument(oldBytes, c.SourceKey)
			if err != nil {
				return RecordDelta{}, report, err
			}
			report.DocumentsRead++
		}
		if c.Delete && !live {
			continue
		}
		routes, err := canonicalRoutes(c.Routes)
		if err != nil {
			return RecordDelta{}, report, err
		}
		idBytes, err := t.get(root, "id/"+keyPart(c.SourceKey))
		var id uint32
		if err == nil {
			if err = json.Unmarshal(idBytes, &id); err != nil {
				return RecordDelta{}, report, err
			}
			if live && id != old.ID {
				return RecordDelta{}, report, fmt.Errorf("private document ID mismatch")
			}
		} else if errors.Is(err, ErrRecordMissing) && !live {
			if !counterLoaded {
				b, e := t.get(root, "meta/next-id")
				if e == nil {
					if e = json.Unmarshal(b, &next); e != nil {
						return RecordDelta{}, report, e
					}
				} else if !errors.Is(e, ErrRecordMissing) {
					return RecordDelta{}, report, e
				} else if root != "" {
					return RecordDelta{}, report, fmt.Errorf("private document allocation counter missing")
				}
				counterLoaded = true
			}
			if next > math.MaxUint32 {
				return RecordDelta{}, report, fmt.Errorf("private document IDs exhausted")
			}
			id = uint32(next)
			next++
			counterChanged = true
			b, _ := json.Marshal(id)
			updates = append(updates, RecordChange{Key: "id/" + keyPart(c.SourceKey), Value: b})
		} else {
			return RecordDelta{}, report, fmt.Errorf("private document ID missing or corrupt: %w", err)
		}
		if live {
			b, e := t.get(root, fmt.Sprintf("doc-id/%08x", id))
			if e != nil || string(b) != c.SourceKey {
				return RecordDelta{}, report, fmt.Errorf("private document ID lookup missing or corrupt")
			}
		}
		for _, r := range old.Routes {
			b, e := t.get(root, memberKey(r, id))
			if e != nil || !bytes.Equal(b, []byte{1}) {
				return RecordDelta{}, report, fmt.Errorf("private reverse membership missing or corrupt")
			}
		}
		if live && !c.Delete && bytes.Equal(old.Value, c.Value) && reflect.DeepEqual(old.Routes, routes) {
			continue
		}
		oldSet, newSet := map[RecordRoute]bool{}, map[RecordRoute]bool{}
		for _, r := range old.Routes {
			oldSet[r] = true
			affected[r] = true
		}
		if !c.Delete {
			for _, r := range routes {
				newSet[r] = true
				affected[r] = true
			}
		}
		for r := range oldSet {
			if !newSet[r] {
				updates = append(updates, RecordChange{Key: memberKey(r, id), Delete: true})
			}
		}
		for r := range newSet {
			if !oldSet[r] {
				if _, e := t.get(root, memberKey(r, id)); !errors.Is(e, ErrRecordMissing) {
					return RecordDelta{}, report, fmt.Errorf("unexpected private reverse membership")
				}
				updates = append(updates, RecordChange{Key: memberKey(r, id), Value: []byte{1}})
			}
		}
		if c.Delete {
			updates = append(updates, RecordChange{Key: "doc/" + keyPart(c.SourceKey), Delete: true}, RecordChange{Key: fmt.Sprintf("doc-id/%08x", id), Delete: true})
		} else {
			if !live {
				updates = append(updates, RecordChange{Key: fmt.Sprintf("doc-id/%08x", id), Value: []byte(c.SourceKey)})
			}
			value := c.Value
			if len(value) == 0 {
				value = nil
			}
			b, e := json.Marshal(StoredDocument{ID: id, SourceKey: c.SourceKey, Value: value, Routes: routes})
			if e != nil {
				return RecordDelta{}, report, e
			}
			updates = append(updates, RecordChange{Key: "doc/" + keyPart(c.SourceKey), Value: b})
		}
		for r := range oldSet {
			if changedIDs[r] == nil {
				changedIDs[r] = map[uint32]bool{}
			}
			changedIDs[r][id] = true
		}
		for r := range newSet {
			if changedIDs[r] == nil {
				changedIDs[r] = map[uint32]bool{}
			}
			changedIDs[r][id] = true
		}
		report.DocumentsChanged++
	}
	if counterChanged {
		b, _ := json.Marshal(next)
		updates = append(updates, RecordChange{Key: "meta/next-id", Value: b})
	}
	delta, cost, err := s.PrepareDelta(ctx, parent, updates)
	report.Cost = cost
	report.Cost.NodesRead += t.cost.NodesRead
	if err != nil {
		return RecordDelta{}, report, err
	}
	// Reads which influenced semantic routing are part of admission, even when
	// the record value is unchanged and therefore absent from update keys.
	for r, b := range t.checked {
		delta.proof.checked[r] = b
	}
	for r := range affected {
		report.Routes = append(report.Routes, r)
	}
	report.Routes, _ = canonicalRoutes(report.Routes)
	for _, r := range report.Routes {
		ids := make([]uint32, 0, len(changedIDs[r]))
		for id := range changedIDs[r] {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		report.RouteChanges = append(report.RouteChanges, RecordRouteChange{Route: r, IDs: ids})
	}
	return delta, report, nil
}

// Members traverses only a route prefix plus its ancestor paths. Sparse IDs do
// not allocate an array indexed by the highest document ID.
func (s RecordStore) Members(ctx context.Context, root string, route RecordRoute) ([]uint32, RecordCost, error) {
	return s.MembersRange(ctx, root, route, 0, math.MaxUint32)
}

// MembersRange restricts traversal to an inclusive stable-ID interval.
func (s RecordStore) MembersRange(ctx context.Context, root string, route RecordRoute, low, high uint32) ([]uint32, RecordCost, error) {
	t := s.transaction(ctx)
	if !validRecordRoot(root) || low > high {
		return nil, t.cost, fmt.Errorf("invalid root or ID interval")
	}
	if _, err := canonicalRoutes([]RecordRoute{route}); err != nil {
		return nil, t.cost, err
	}
	prefix := routePrefix(route)
	lower := memberKey(route, low)
	upper := memberKey(route, high)
	ids := []uint32{}
	var walk func(string, int) error
	walk = func(r string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r == "" {
			return nil
		}
		if depth > 128 {
			return fmt.Errorf("private record tree too deep")
		}
		n, err := t.load(r)
		if err != nil {
			return err
		}
		if n.Key > lower {
			if err = walk(n.Left, depth+1); err != nil {
				return err
			}
		}
		if n.Key >= lower && n.Key <= upper && strings.HasPrefix(n.Key, prefix) {
			suffix := strings.TrimPrefix(n.Key, prefix)
			b, e := hex.DecodeString(suffix)
			if e != nil || len(b) != 4 || suffix != strings.ToLower(suffix) || !bytes.Equal(n.Value, []byte{1}) {
				return fmt.Errorf("corrupt reverse membership")
			}
			id := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
			ids = append(ids, id)
		}
		if n.Key < upper {
			return walk(n.Right, depth+1)
		}
		return nil
	}
	err := walk(root, 0)
	return ids, t.cost, err
}

// DocumentByID resolves an affected membership without scanning source keys.
func (s RecordStore) DocumentByID(ctx context.Context, root string, id uint32) (StoredDocument, RecordCost, error) {
	t := s.transaction(ctx)
	if !validRecordRoot(root) {
		return StoredDocument{}, t.cost, fmt.Errorf("invalid root")
	}
	key, err := t.get(root, fmt.Sprintf("doc-id/%08x", id))
	if err != nil {
		return StoredDocument{}, t.cost, err
	}
	b, err := t.get(root, "doc/"+keyPart(string(key)))
	if err != nil {
		return StoredDocument{}, t.cost, err
	}
	d, err := decodeDocument(b, string(key))
	if err == nil && d.ID != id {
		err = fmt.Errorf("private document ID lookup mismatch")
	}
	return d, t.cost, err
}
