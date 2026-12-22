package state

import (
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"sort"
	"testing"
)

// The oracle retains holders in ordinary maps; it does not use Registry's
// validation, allocation or free-list traversal to derive expected results.
func TestSC075RegistrySequences(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	rng := rand.New(rand.NewPCG(29, 73))
	registry := Registry{}
	live := map[string]uint32{}
	retired := map[uint32]ReleasedID{}
	var next uint64
	for revision := uint64(1); revision <= 2000; revision++ {
		requested := map[string]bool{}
		for i := 0; i < 4; i++ {
			requested[fmt.Sprintf("key-%03d", rng.IntN(120))] = true
		}
		var incoming []string
		for key := range requested {
			incoming = append(incoming, key)
		}
		sort.Strings(incoming)
		removals := map[string]uint32{}
		for i := 0; i < 3; i++ {
			key := fmt.Sprintf("key-%03d", rng.IntN(120))
			if id, ok := live[key]; ok && !requested[key] {
				removals[key] = id
			}
		}
		var e error
		registry, e = registry.Release(revision, removals)
		if e != nil {
			t.Fatal(e)
		}
		for key, id := range removals {
			retired[id] = ReleasedID{ID: id, Key: key, Revision: revision}
			delete(live, key)
		}
		oldest := uint64(1)
		if revision > 6 {
			oldest = revision - 5
		}
		var retained []uint64
		if revision > 1 {
			retained = []uint64{oldest, revision - 1}
		}
		known := map[string]uint32{}
		want := map[string]uint32{}
		for _, key := range incoming {
			if id, ok := live[key]; ok {
				known[key], want[key] = id, id
				continue
			}
			for id, holder := range retired {
				if holder.Key == key && holder.Revision > oldest {
					want[key] = id
					delete(retired, id)
					break
				}
			}
		}
		for _, key := range incoming {
			if _, ok := want[key]; ok {
				continue
			}
			minimum := uint64(math.MaxUint32) + 1
			for id, row := range retired {
				if row.Revision <= oldest && uint64(id) < minimum {
					minimum = uint64(id)
				}
			}
			if minimum <= math.MaxUint32 {
				want[key] = uint32(minimum)
				delete(retired, uint32(minimum))
			} else {
				want[key] = uint32(next)
				next++
			}
		}
		after, assigned, e := registry.Allocate(incoming, known, retained)
		if e != nil || !reflect.DeepEqual(assigned, want) || after.Next != next {
			t.Fatalf("revision %d: got %v next %d want %v next %d: %v", revision, assigned, after.Next, want, next, e)
		}
		for key, id := range assigned {
			live[key] = id
		}
		var expected []ReleasedID
		for _, row := range retired {
			expected = append(expected, row)
		}
		sort.Slice(expected, func(i, j int) bool { return expected[i].ID < expected[j].ID })
		if !reflect.DeepEqual(after.Quarantine, expected) {
			t.Fatalf("revision %d: release ledger differs", revision)
		}
		registry = after
		seen := map[uint32]bool{}
		for _, id := range live {
			if _, bad := retired[id]; bad || seen[id] {
				t.Fatalf("revision %d: duplicate or retired live ID %d", revision, id)
			}
			seen[id] = true
		}
	}
}
func TestSC075StrictRegistryJSON(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, bad := range []string{`{"next":0,"next":1,"quarantine":[]}`, `{"next":0,"quarantine":[],"extra":1}`, `{"Next":0,"quarantine":[]}`, `{"next":null,"quarantine":[]}`, `{"next":0,"quarantine":null}`, `{"next":0}`, `{"next":0,"quarantine":[]} {}`, `{"next":-1,"quarantine":[]}`, `{"next":0.5,"quarantine":[]}`} {
		var r Registry
		if e := r.UnmarshalJSON([]byte(bad)); e == nil {
			t.Errorf("bad durable registry accepted: %s", bad)
		}
	}
	r := Registry{Next: 1 << 32, Quarantine: []ReleasedID{{ID: math.MaxUint32, Key: "last", Revision: math.MaxUint64}}}
	encoded, e := r.MarshalJSON()
	if e != nil {
		t.Fatal(e)
	}
	var decoded Registry
	if e = decoded.UnmarshalJSON(encoded); e != nil || !reflect.DeepEqual(decoded, r) {
		t.Fatal("full-width JSON integers changed", string(encoded), decoded, e)
	}
	if _, e = NextRevision(math.MaxUint64); CodeOf(e) != CodeRevisionExhausted {
		t.Fatal("revision overflow", e)
	}
}
func FuzzRegistryJSON(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte(`{"next":0,"quarantine":[]}`))
	f.Add([]byte(`{"next":9,"quarantine":[[0,"a",7],[5,"b",8]]}`))
	f.Add([]byte(`{"next":4294967296,"quarantine":[]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		var r Registry
		if e := r.UnmarshalJSON(data); e != nil {
			return
		}
		if e := r.Validate(); e != nil {
			t.Fatal(e)
		}
		encoded, e := r.MarshalJSON()
		if e != nil {
			t.Fatal(e)
		}
		var round Registry
		if e = round.UnmarshalJSON(encoded); e != nil || !reflect.DeepEqual(round, r) {
			t.Fatal("registry JSON changed value", e)
		}
	})
}
