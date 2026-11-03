package state

import "testing"

func TestSC075RepeatedKeyLifetimes(t *testing.T) {
	initial := Registry{Next: 10, Quarantine: []ReleasedID{{ID: 0, Key: "old-other", Revision: 2}, {ID: 9, Key: "returning", Revision: 2}}}
	live, assigned, e := initial.Allocate([]string{"returning"}, nil, []uint64{2})
	if e != nil || assigned["returning"] != 0 {
		t.Fatal("first free ID", assigned, e)
	}
	if _, _, e = live.Allocate([]string{"returning"}, assigned, []uint64{2}); e != nil {
		t.Fatal("older free lifetime blocked live holder", e)
	}
	released, e := live.Release(3, assigned)
	if e != nil {
		t.Fatal("older free lifetime blocked release", e)
	}
	_, restored, e := released.Allocate([]string{"returning"}, nil, []uint64{2})
	if e != nil || restored["returning"] != 0 {
		t.Fatal("free lifetime replaced the protected holder", restored, e)
	}
	corrupt := Registry{Next: 2, Quarantine: []ReleasedID{{ID: 0, Key: "same", Revision: 2}, {ID: 1, Key: "same", Revision: 3}}}
	if _, _, e = corrupt.Allocate(nil, nil, []uint64{1}); CodeOf(e) != CodeCorruptState {
		t.Fatal("multiple protected holders accepted", e)
	}
}
