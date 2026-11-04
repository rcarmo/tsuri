package querydriver

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

type fieldSnapshotObservation struct {
	mode                                             string
	beforeFiles, afterFiles                          map[string][]byte
	beforePlan, afterPlan, encodedPlan, restoredPlan []byte
	pointerBytes, reencodedPointers                  [][]byte
	mutations                                        map[string]bool
	published, candidate                             state.Pointer
}

func checkFieldSnapshot(o fieldSnapshotObservation) error {
	id := "A-SC029-052"
	if o.mode == "json" {
		id = "A-SC029-053"
	} else if o.mode != "ownership" {
		return fmt.Errorf("unknown snapshot mode")
	}
	fail := func(message string) error { return fmt.Errorf("%s %s", id, message) }
	if len(o.beforeFiles) < 2 || !reflect.DeepEqual(o.beforeFiles, o.afterFiles) || len(o.beforePlan) == 0 || !bytes.Equal(o.beforePlan, o.afterPlan) || len(o.encodedPlan) == 0 || !bytes.Equal(o.encodedPlan, o.restoredPlan) {
		return fail("snapshot or plan encoding changed source, peer or stored bytes")
	}
	if len(o.pointerBytes) != 2 || len(o.reencodedPointers) != 2 {
		return fail("missing published or candidate pointer JSON")
	}
	for i, raw := range o.pointerBytes {
		if len(raw) == 0 || !bytes.Equal(raw, o.reencodedPointers[i]) {
			return fail("canonical pointer bytes differ")
		}
	}
	for i, p := range []state.Pointer{o.published, o.candidate} {
		if p.Schema != state.PointerSchema || p.Revision != uint64(i+2) || !slices.Equal(p.Config.Metadata, []string{"description"}) || p.Docs.Role != format.RoleDocs || p.Keys.Role != format.RoleKeys || p.URLs.Role != format.RoleKeys || p.Intervals.Role != format.RoleIntervals {
			return fail("pointer schema, revision, selection or root roles differ")
		}
		if p.IDs.Next != 2 || len(p.IDs.Quarantine) != 1 || p.IDs.Quarantine[0] != (state.ReleasedID{ID: 1, Key: "b", Revision: 2}) || len(p.Retained) != 2 || p.Retained[0].Revision != 1 || p.Retained[1].Revision != 2 {
			return fail("pointer quarantine or retained generations differ")
		}
	}
	if o.mode == "ownership" {
		required := []string{"config", "quarantine", "retained", "live-roots", "field-keys", "filters", "sorts", "tokens", "anchors", "metadata", "client-bytes", "object-bytes", "counter-maps"}
		if len(o.mutations) != len(required) {
			return fail("missing ownership mutation targets")
		}
		for _, name := range required {
			if !o.mutations[name] {
				return fail("ownership mutation failed: " + name)
			}
		}
	}
	return nil
}
