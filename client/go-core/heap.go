//go:build wasip1 && wasm && tsurireactorheap

package main

import "runtime"

//go:wasmexport reactor_heap_alloc
func heapAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

//go:wasmexport reactor_gc_cycles
func reactorGCCycles() uint32 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.NumGC
}
