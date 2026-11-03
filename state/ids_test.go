package state

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

func TestSC075RetentionAndRestoration(t *testing.T) {
	initial := Registry{Next: 3, Quarantine: []ReleasedID{{ID: 0, Key: "removed", Revision: 2}}}
	protected, assigned, e := initial.Allocate([]string{"new"}, nil, []uint64{1, 2})
	if e != nil || assigned["new"] != 3 || protected.Next != 4 || len(protected.Quarantine) != 1 {
		t.Fatal("retained reader lost its ID protection", protected, assigned, e)
	}
	free, assigned, e := initial.Allocate([]string{"new"}, nil, []uint64{2})
	if e != nil || assigned["new"] != 0 || free.Next != 3 || len(free.Quarantine) != 0 {
		t.Fatal("released ID not reused", free, assigned, e)
	}
	restored, assigned, e := initial.Allocate([]string{"removed", "new"}, nil, []uint64{1, 2})
	if e != nil || assigned["removed"] != 0 || assigned["new"] != 3 || len(restored.Quarantine) != 0 {
		t.Fatal("restoration failed", restored, assigned, e)
	}
	if initial.Next != 3 || len(initial.Quarantine) != 1 {
		t.Fatal("allocation changed input registry")
	}
}
func TestSC075LowestFreeAndByteOrder(t *testing.T) {
	initial := Registry{Next: 10, Quarantine: []ReleasedID{{ID: 1, Key: "free-one", Revision: 2}, {ID: 2, Key: "returning", Revision: 4}, {ID: 7, Key: "free-seven", Revision: 3}}}
	r, ids, e := initial.Allocate([]string{"z", "a", "returning", "live", "a"}, map[string]uint32{"live": 5}, []uint64{3, 4})
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]uint32{"a": 1, "returning": 2, "z": 7, "live": 5}
	if !reflect.DeepEqual(ids, want) || r.Next != 10 || len(r.Quarantine) != 0 {
		t.Fatal("unexpected byte-order allocation", r, ids)
	}
	reversed, other, e := initial.Allocate([]string{"live", "returning", "a", "z"}, map[string]uint32{"live": 5}, []uint64{4, 3})
	if e != nil || !reflect.DeepEqual(r, reversed) || !reflect.DeepEqual(ids, other) {
		t.Fatal("input order changed allocation", e)
	}
	free := Registry{Next: 10, Quarantine: []ReleasedID{{ID: 0, Key: "other", Revision: 2}, {ID: 9, Key: "returning", Revision: 2}}}
	_, ids, e = free.Allocate([]string{"returning"}, nil, nil)
	if e != nil || ids["returning"] != 0 {
		t.Fatal("expired key did not follow lowest-free rule", ids, e)
	}
}
func TestSC075ExhaustionAtomicity(t *testing.T) {
	r := Registry{Next: math.MaxUint32}
	last, ids, e := r.Allocate([]string{"last"}, nil, nil)
	if e != nil || ids["last"] != math.MaxUint32 || last.Next != uint64(math.MaxUint32)+1 {
		t.Fatal("last valid ID", last, ids, e)
	}
	failed, ids, e := r.Allocate([]string{"a", "z"}, nil, nil)
	if CodeOf(e) != CodeIDExhausted || ids != nil || !reflect.DeepEqual(failed, Registry{}) || r.Next != math.MaxUint32 {
		t.Fatal("non-atomic exhaustion", failed, ids, e)
	}
	last.Quarantine = []ReleasedID{{ID: 4, Key: "free", Revision: 1}}
	freed, ids, e := last.Allocate([]string{"new"}, nil, []uint64{1})
	if e != nil || ids["new"] != 4 || freed.Next != uint64(math.MaxUint32)+1 {
		t.Fatal("free ID ignored at exhaustion", freed, ids, e)
	}
}
func TestSC075ReleaseValidationAndOwnership(t *testing.T) {
	initial := Registry{Next: 4, Quarantine: []ReleasedID{{ID: 2, Key: "old", Revision: 2}}}
	released, e := initial.Release(3, map[string]uint32{"z": 3, "a": 0})
	if e != nil {
		t.Fatal(e)
	}
	want := []ReleasedID{{ID: 0, Key: "a", Revision: 3}, {ID: 2, Key: "old", Revision: 2}, {ID: 3, Key: "z", Revision: 3}}
	if !reflect.DeepEqual(released.Quarantine, want) {
		t.Fatal(released)
	}
	released.Quarantine[1].Key = "changed"
	if initial.Quarantine[0].Key != "old" {
		t.Fatal("registry aliases its input")
	}
	for _, r := range []Registry{{Next: 1<<32 + 1}, {Next: 1, Quarantine: []ReleasedID{{ID: 1, Key: "bad", Revision: 1}}}, {Next: 2, Quarantine: []ReleasedID{{ID: 1, Key: "x", Revision: 0}}}, {Next: 2, Quarantine: []ReleasedID{{ID: 1, Key: "x", Revision: 1}, {ID: 0, Key: "y", Revision: 1}}}, {Next: 2, Quarantine: []ReleasedID{{ID: 0, Key: "x", Revision: 1}, {ID: 0, Key: "y", Revision: 1}}}} {
		if CodeOf(r.Validate()) != CodeCorruptState {
			t.Errorf("invalid registry accepted: %+v", r)
		}
	}
	if _, _, e := initial.Allocate([]string{"x"}, map[string]uint32{"x": 2}, nil); CodeOf(e) != CodeCorruptState {
		t.Fatal("live key overlaps quarantine", e)
	}
	if _, e := initial.Release(3, map[string]uint32{"x": 2}); CodeOf(e) != CodeCorruptState {
		t.Fatal("duplicate release accepted", e)
	}
}
func TestSC075QuarantineJSON(t *testing.T) {
	original := ReleasedID{ID: 0, Key: "key", Revision: 7}
	b, e := json.Marshal(original)
	if e != nil || string(b) != `[0,"key",7]` {
		t.Fatal(string(b), e)
	}
	var round ReleasedID
	if e = json.Unmarshal(b, &round); e != nil || round != original {
		t.Fatal(round, e)
	}
	for _, bad := range []string{`null`, `[]`, `[0,"key"]`, `[0,"key",7,8]`, `[null,"key",7]`, `[-1,"key",7]`, `[4294967296,"key",7]`} {
		if e = json.Unmarshal([]byte(bad), &round); e == nil {
			t.Errorf("invalid quarantine tuple accepted: %s", bad)
		}
	}
}
