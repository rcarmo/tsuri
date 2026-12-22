package state

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

type ReleasedID struct {
	ID       uint32
	Key      string
	Revision uint64
}

func (r ReleasedID) MarshalJSON() ([]byte, error) {
	return json.Marshal([3]any{r.ID, r.Key, r.Revision})
}
func (r *ReleasedID) UnmarshalJSON(data []byte) error {
	var fields []json.RawMessage
	if e := decodeJSON(data, &fields); e != nil {
		return e
	}
	if len(fields) != 3 {
		return fail(CodeCorruptState, "quarantine tuple arity")
	}
	for _, f := range fields {
		if !nonNull(f) {
			return fail(CodeCorruptState, "null quarantine field")
		}
	}
	var value ReleasedID
	if e := json.Unmarshal(fields[0], &value.ID); e != nil {
		return e
	}
	if e := json.Unmarshal(fields[1], &value.Key); e != nil {
		return e
	}
	if e := json.Unmarshal(fields[2], &value.Revision); e != nil {
		return e
	}
	*r = value
	return nil
}

type Registry struct {
	Next       uint64       `json:"next"`
	Quarantine []ReleasedID `json:"quarantine"`
}

func keyValid(key string) bool {
	return key != "" && utf8.ValidString(key) && !strings.ContainsRune(key, 0)
}
func (r Registry) Validate() error {
	if r.Next > uint64(math.MaxUint32)+1 {
		return fail(CodeCorruptState, "next document ID outside registry range")
	}
	for i, row := range r.Quarantine {
		if uint64(row.ID) >= r.Next || (row.Key != "" && !keyValid(row.Key)) || row.Revision == 0 || i > 0 && r.Quarantine[i-1].ID >= row.ID {
			return fail(CodeCorruptState, "invalid or unordered quarantine")
		}
	}
	return nil
}
func (r Registry) MarshalJSON() ([]byte, error) {
	if e := r.Validate(); e != nil {
		return nil, e
	}
	rows := r.Quarantine
	if rows == nil {
		rows = []ReleasedID{}
	}
	return json.Marshal(struct {
		Next       uint64       `json:"next"`
		Quarantine []ReleasedID `json:"quarantine"`
	}{r.Next, rows})
}
func (r *Registry) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if e := decodeJSON(data, &fields); e != nil {
		return e
	}
	if len(fields) != 2 || !nonNull(fields["next"]) || !nonNull(fields["quarantine"]) {
		return fail(CodeCorruptState, "registry fields")
	}
	var value Registry
	if e := json.Unmarshal(fields["next"], &value.Next); e != nil {
		return e
	}
	if e := json.Unmarshal(fields["quarantine"], &value.Quarantine); e != nil {
		return e
	}
	if e := value.Validate(); e != nil {
		return e
	}
	*r = value
	return nil
}
func (r Registry) clone() Registry {
	return Registry{Next: r.Next, Quarantine: append([]ReleasedID(nil), r.Quarantine...)}
}
func (r Registry) Release(revision uint64, removed map[string]uint32) (Registry, error) {
	if e := r.Validate(); e != nil {
		return Registry{}, e
	}
	if revision == 0 {
		return Registry{}, fail(CodeInvalidPlan, "release revision is zero")
	}
	out := r.clone()
	ids := map[uint32]bool{}
	for _, row := range r.Quarantine {
		ids[row.ID] = true
	}
	for key, id := range removed {
		if !keyValid(key) || uint64(id) >= r.Next || ids[id] {
			return Registry{}, fail(CodeCorruptState, "invalid or duplicate released holder")
		}
		ids[id] = true
		out.Quarantine = append(out.Quarantine, ReleasedID{ID: id, Key: key, Revision: revision})
	}
	sort.Slice(out.Quarantine, func(i, j int) bool { return out.Quarantine[i].ID < out.Quarantine[j].ID })
	return out, nil
}

// Allocate requires only live IDs found by routing the incoming keys. All
// free IDs remain explicit in the release ledger; no live-tree scan is needed.
// Restorations are reserved first, then unknown keys are allocated in byte order.
func (r Registry) Allocate(incoming []string, live map[string]uint32, retained []uint64) (Registry, map[string]uint32, error) {
	if e := r.Validate(); e != nil {
		return Registry{}, nil, e
	}
	oldest := uint64(math.MaxUint64)
	for _, revision := range retained {
		if revision == 0 {
			return Registry{}, nil, fail(CodeInvalidPlan, "retained revision is zero")
		}
		if revision < oldest {
			oldest = revision
		}
	}
	released, byKey := map[uint32]ReleasedID{}, map[string]ReleasedID{}
	for _, row := range r.Quarantine {
		released[row.ID] = row
		if row.Revision > oldest && row.Key != "" {
			if _, duplicate := byKey[row.Key]; duplicate {
				return Registry{}, nil, fail(CodeCorruptState, "multiple protected holders for one source key")
			}
			byKey[row.Key] = row
		}
	}
	occupied := map[uint32]bool{}
	for key, id := range live {
		_, quarantined := released[id]
		if !keyValid(key) || uint64(id) >= r.Next || quarantined || occupied[id] {
			return Registry{}, nil, fail(CodeCorruptState, "live ID overlaps or lies outside registry")
		}
		if _, releasedKey := byKey[key]; releasedKey {
			return Registry{}, nil, fail(CodeCorruptState, "live key is also released")
		}
		occupied[id] = true
	}
	set := map[string]bool{}
	for _, key := range incoming {
		if !keyValid(key) {
			return Registry{}, nil, fail(CodeInvalidPlan, "empty or invalid source key")
		}
		set[key] = true
	}
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := r.clone()
	assigned := map[string]uint32{}
	taken := map[uint32]bool{}
	for _, key := range keys {
		if id, ok := live[key]; ok {
			assigned[key] = id
			continue
		}
		if row, ok := byKey[key]; ok && row.Revision > oldest {
			assigned[key] = row.ID
			taken[row.ID] = true
		}
	}
	freeIndex := 0
	for _, key := range keys {
		if _, ok := assigned[key]; ok {
			continue
		}
		var id uint32
		found := false
		for freeIndex < len(r.Quarantine) {
			row := r.Quarantine[freeIndex]
			freeIndex++
			if row.Revision <= oldest && !taken[row.ID] {
				id, found = row.ID, true
				break
			}
		}
		if !found {
			if out.Next > math.MaxUint32 {
				return Registry{}, nil, fail(CodeIDExhausted, "no reusable document ID")
			}
			id = uint32(out.Next)
			out.Next++
		}
		assigned[key] = id
		taken[id] = true
	}
	out.Quarantine = nil
	for _, row := range r.Quarantine {
		if !taken[row.ID] {
			out.Quarantine = append(out.Quarantine, row)
		}
	}
	return out, assigned, nil
}
func NextRevision(revision uint64) (uint64, error) {
	if revision == math.MaxUint64 {
		return 0, fail(CodeRevisionExhausted, "lineage revision exhausted")
	}
	return revision + 1, nil
}

// PruneExpiredKeys clears released source keys once no retained generation can
// reference them while keeping their free IDs available for lowest-first reuse.
func (r Registry) PruneExpiredKeys(retained []uint64) Registry {
	oldest := uint64(math.MaxUint64)
	for _, rev := range retained {
		if rev < oldest {
			oldest = rev
		}
	}
	out := r.clone()
	for i := range out.Quarantine {
		if out.Quarantine[i].Revision <= oldest {
			out.Quarantine[i].Key = ""
		}
	}
	return out
}

const registryMagic = "TSID\x03\x00"

// EncodeRegistry writes r into a compact binary buffer outside root.json.
func EncodeRegistry(r Registry) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	buf := make([]byte, 0, 18+len(r.Quarantine)*24)
	buf = append(buf, registryMagic...)
	buf = binary.LittleEndian.AppendUint64(buf, r.Next)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(r.Quarantine)))
	for _, row := range r.Quarantine {
		if len(row.Key) > math.MaxUint16 {
			return nil, fail(CodeInvalidPlan, "quarantine source key exceeds uint16")
		}
		buf = binary.LittleEndian.AppendUint32(buf, row.ID)
		buf = binary.LittleEndian.AppendUint64(buf, row.Revision)
		buf = binary.LittleEndian.AppendUint16(buf, uint16(len(row.Key)))
		buf = append(buf, row.Key...)
	}
	return buf, nil
}

// DecodeRegistry parses a compact binary ID registry.
func DecodeRegistry(raw []byte) (Registry, error) {
	if len(raw) < 18 || string(raw[:6]) != registryMagic {
		return Registry{}, fail(CodeCorruptState, "invalid ID registry header")
	}
	next := binary.LittleEndian.Uint64(raw[6:14])
	count := binary.LittleEndian.Uint32(raw[14:18])
	at := 18
	if uint64(count)*14 > uint64(len(raw)-at) {
		return Registry{}, fail(CodeCorruptState, "truncated ID registry")
	}
	rows := make([]ReleasedID, count)
	for i := range rows {
		if at+14 > len(raw) {
			return Registry{}, fail(CodeCorruptState, "truncated ID registry row")
		}
		id := binary.LittleEndian.Uint32(raw[at : at+4])
		rev := binary.LittleEndian.Uint64(raw[at+4 : at+12])
		klen := int(binary.LittleEndian.Uint16(raw[at+12 : at+14]))
		at += 14
		if at+klen > len(raw) {
			return Registry{}, fail(CodeCorruptState, "truncated ID registry key")
		}
		key := ""
		if klen > 0 {
			key = string(raw[at : at+klen])
			if !keyValid(key) {
				return Registry{}, fail(CodeCorruptState, "invalid ID registry key")
			}
		}
		at += klen
		rows[i] = ReleasedID{ID: id, Revision: rev, Key: key}
	}
	if at != len(raw) {
		return Registry{}, fail(CodeCorruptState, "trailing ID registry bytes")
	}
	r := Registry{Next: next, Quarantine: rows}
	if err := r.Validate(); err != nil {
		return Registry{}, err
	}
	return r, nil
}
