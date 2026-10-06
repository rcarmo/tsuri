//go:build js && wasm && tsurireactorheap && !tsurireactorgc

package main

import "runtime"

// Heap-only diagnostics leave automatic collection and operation timing intact.
// Reading counters does not request a collection.
//
//go:wasmexport reactor_heap_alloc
func heapAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

//go:wasmexport reactor_gc_count
func gcCount() uint32 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.NumGC
}

//go:wasmexport reactor_cache_bytes
func reactorCacheBytes() uint64 { n, _, _ := reactor.DiagnosticOwnedBytes(); return n }

//go:wasmexport reactor_pending_bytes
func reactorPendingBytes() uint64 { _, n, _ := reactor.DiagnosticOwnedBytes(); return n }

//go:wasmexport reactor_buffer_bytes
func reactorBufferBytes() uint64 { _, _, n := reactor.DiagnosticOwnedBytes(); return n }

//go:wasmexport reactor_active
func reactorActive() uint32 { return reactor.DiagnosticActive() }

//go:wasmexport reactor_total_alloc
func totalAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc
}
