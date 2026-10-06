//go:build tsurireactorheap

package browsercore

// DiagnosticOwnedBytes counts explicit reactor buffer and decoded-cache roots.
// It does not traverse the Go heap or request collection.
func (r *Reactor) DiagnosticOwnedBytes() (resident, pending, buffers uint64) {
	if r.engine != nil {
		s := r.engine.CacheStats()
		resident = uint64(s.ResidentBytes)
		pending = uint64(s.PendingBytes)
	}
	buffers = uint64(cap(r.input) + cap(r.inputSpare) + cap(r.output))
	return
}
func (r *Reactor) DiagnosticActive() uint32 {
	if r.child != nil || r.op != 0 || r.inputHandle != 0 || r.outputHandle != 0 {
		return 1
	}
	return 0
}
