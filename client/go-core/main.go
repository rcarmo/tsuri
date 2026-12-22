//go:build wasip1 && wasm

// Command core exposes the synchronous browser reactor. JavaScript fetches
// dependencies between calls; no Go operation blocks on host I/O.
package main

import (
	"runtime/debug"
	"unsafe"

	"gitea.local/rcarmo/tsuri/internal/browsercore"
)

var reactor = browsercore.NewReactor(browsercore.BrowserOptions())

func init() {
	debug.SetMemoryLimit(64 << 20)
	debug.SetGCPercent(50)
}

func pointer(b []byte) uint32 {
	if len(b) == 0 {
		return 0
	}
	return uint32(uintptr(unsafe.Pointer(&b[0])))
}

func span(b []byte) uint64 {
	return uint64(pointer(b)) | (uint64(uint32(len(b))) << 32)
}

//go:wasmexport reactor_version
func version() uint32 { return 1 }

//go:wasmexport input_alloc
func inputAlloc(n uint32) uint32 { return reactor.InputAlloc(n) }

//go:wasmexport input_ptr
func inputPtr(h uint32) uint32 { return pointer(reactor.Input(h)) }

//go:wasmexport input_len
func inputLen(h uint32) uint32 { return uint32(len(reactor.Input(h))) }

//go:wasmexport input_span
func inputSpan(h uint32) uint64 { return span(reactor.Input(h)) }

//go:wasmexport input_release
func inputRelease(h uint32) { reactor.InputRelease(h) }

//go:wasmexport begin
func begin(kind, input uint32) uint32 { return reactor.Begin(kind, input) }

//go:wasmexport operation_handle
func operationHandle() uint32 { return reactor.Handle() }

//go:wasmexport next
func next(op uint32) uint32 { return reactor.Next(op) }

//go:wasmexport next_batch
func nextBatch(op uint32) uint32 { return reactor.NextBatch(op) }

//go:wasmexport supply
func supply(op, kind, low, high, input, mode uint32) uint32 {
	return reactor.Supply(op, kind, low, high, input, mode)
}

//go:wasmexport output_handle
func outputHandle() uint32 { return reactor.OutputHandle() }

//go:wasmexport output_ptr
func outputPtr(h uint32) uint32 { return pointer(reactor.Output(h)) }

//go:wasmexport output_len
func outputLen(h uint32) uint32 { return uint32(len(reactor.Output(h))) }

//go:wasmexport output_span
func outputSpan(h uint32) uint64 { return span(reactor.Output(h)) }

//go:wasmexport output_release
func outputRelease(h uint32) { reactor.OutputRelease(h) }

//go:wasmexport close_operation
func closeOperation(op uint32) { reactor.Close(op) }

//go:wasmexport cancel_operation
func cancelOperation(op uint32) { reactor.Cancel(op) }

func main() {}
