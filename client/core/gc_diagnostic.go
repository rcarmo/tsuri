//go:build js && wasm && tsurireactorgc

package main

import "runtime"

// Diagnostic-only collection runs between operations, after their stack frames
// and transport roots have been released. No global statistics snapshot exists.
//
//go:wasmexport reactor_collect
func collect() { runtime.GC() }

//go:wasmexport reactor_heap_alloc
func heapAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}
