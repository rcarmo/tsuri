// Package retentiondriver exercises the retained-ID root scenario.
package retentiondriver

import (
	"fmt"
	"math"
	"reflect"

	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

type world struct {
	initial, protected, eligible, mixed, exhausted    state.Registry
	protectedIDs, eligibleIDs, mixedIDs, exhaustedIDs map[string]uint32
	exhaustedErr                                      error
	ready, allocated                                  bool
}

func (w *world) fixture() error {
	*w = world{initial: state.Registry{Next: 10, Quarantine: []state.ReleasedID{
		{ID: 1, Key: "free-one", Revision: 2},
		{ID: 2, Key: "returning", Revision: 4},
		{ID: 7, Key: "free-seven", Revision: 3},
	}}, ready: true}
	return nil
}
func (w *world) allocate() error {
	if !w.ready {
		return fmt.Errorf("A-SC075-001: registry fixture missing")
	}
	var err error
	w.protected, w.protectedIDs, err = w.initial.Allocate([]string{"new"}, nil, []uint64{1, 4})
	if err != nil {
		return err
	}
	w.eligible, w.eligibleIDs, err = w.initial.Allocate([]string{"new"}, nil, []uint64{4})
	if err != nil {
		return err
	}
	w.mixed, w.mixedIDs, err = w.initial.Allocate([]string{"z", "returning", "a", "live"}, map[string]uint32{"live": 5}, []uint64{3, 4})
	if err != nil {
		return err
	}
	w.exhausted, w.exhaustedIDs, w.exhaustedErr = (state.Registry{Next: math.MaxUint32}).Allocate([]string{"a", "z"}, nil, nil)
	w.allocated = true
	return nil
}
func (w *world) protection() error {
	if !w.allocated || !reflect.DeepEqual(w.protectedIDs, map[string]uint32{"new": 10}) || w.protected.Next != 11 || !reflect.DeepEqual(w.protected.Quarantine, w.initial.Quarantine) || !reflect.DeepEqual(w.eligibleIDs, map[string]uint32{"new": 1}) || len(w.eligible.Quarantine) != 2 {
		return fmt.Errorf("A-SC075-001: protected or eligible holder differs")
	}
	return nil
}
func (w *world) restoration() error {
	if !w.allocated || w.mixedIDs["returning"] != 2 || w.mixedIDs["live"] != 5 {
		return fmt.Errorf("A-SC075-002: protected holder not restored")
	}
	return nil
}
func (w *world) order() error {
	want := map[string]uint32{"a": 1, "returning": 2, "z": 7, "live": 5}
	if !w.allocated || !reflect.DeepEqual(w.mixedIDs, want) || w.mixed.Next != 10 || len(w.mixed.Quarantine) != 0 {
		return fmt.Errorf("A-SC075-003: eligible IDs or key order differ")
	}
	return nil
}
func (w *world) exhaustion() error {
	if !w.allocated || state.CodeOf(w.exhaustedErr) != state.CodeIDExhausted || w.exhaustedIDs != nil || !reflect.DeepEqual(w.exhausted, state.Registry{}) || w.initial.Next != 10 || len(w.initial.Quarantine) != 3 {
		return fmt.Errorf("A-SC075-004: exhaustion changed the registry or returned partial assignments")
	}
	return nil
}

// Initialise registers the root SC-075 scenario.
func Initialise(ctx *godog.ScenarioContext) {
	w := &world{}
	ctx.Step(`^removed IDs and retained generations on both sides of their release revisions$`, w.fixture)
	ctx.Step(`^returning holders and new source keys are allocated together$`, w.allocate)
	ctx.Step(`^retained generations prevent protected IDs passing to another holder$`, w.protection)
	ctx.Step(`^returning protected holders restore their IDs before new-key allocation$`, w.restoration)
	ctx.Step(`^eligible IDs are allocated lowest first to new keys in byte order without a record scan$`, w.order)
	ctx.Step(`^uint32 exhaustion returns id_exhausted without partial assignments or registry changes$`, w.exhaustion)
}
