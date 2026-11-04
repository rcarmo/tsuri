package retentiondriver

import "gitea.local/rcarmo/tsuri/state"

type world struct {
	protectedIDs, mixedIDs, exhaustedIDs map[string]uint32
	initial                              state.Registry
}

func (*world) fixture() error { return nil }
func (w *world) allocate() error {
	w.protectedIDs, w.mixedIDs = map[string]uint32{}, map[string]uint32{}
	return nil
}
func (*world) protection() error  { return nil }
func (*world) restoration() error { return nil }
func (*world) order() error       { return nil }
func (*world) exhaustion() error  { return nil }
