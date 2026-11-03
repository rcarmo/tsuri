package browsercore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

const (
	Misuse uint32 = iota
	OK
	Need
	Result
	Error
	Done
)

const (
	Open uint32 = iota + 1
	QueryKind
	DataKind
	AnalyseDocumentKind
	AnalyseQueryKind
	Profiles
	FilterValues
)

// Reactor owns a single operation and independent input and output slots.
// Calls are synchronous; callers must release borrowed slots explicitly.
// The handle sequence is shared by all three identities and never resets.
type Reactor struct {
	opt          search.Options
	engine       *search.Engine
	sequence     uint32
	inputHandle  uint32
	input        []byte
	inputSpare   []byte
	outputHandle uint32
	output       []byte
	op           uint32
	kind         uint32
	snapshot     *search.SnapshotCursor
	query        *search.QueryCursor
	data         *search.DataCursor
	opening      *search.Engine
	valuesOnly   bool
	need         *reactorCursorNeed
	args         []string
	terminal     error
	done         bool
	busy         bool
}

// BrowserOptions returns the snapshot policy shared by browser entry points.
func BrowserOptions() search.Options {
	return search.Options{SnapshotLifetime: format.ClientSnapshotLifetime}
}

func NewReactor(opt search.Options) *Reactor { return &Reactor{opt: opt} }

// reserve checks the whole reservation before changing the sequence.
func (r *Reactor) reserve(n uint32) uint32 {
	if uint64(r.sequence)+uint64(n) > uint64(^uint32(0)) {
		return 0
	}
	first := r.sequence + 1
	r.sequence += n
	return first
}

// wasmLength also bounds native allocations to the wasm32 signed-int ABI.
func wasmLength(n uint64) bool { return n <= uint64(1<<31-1) }

func (r *Reactor) InputAlloc(length uint32) uint32 {
	if r.busy || r.inputHandle != 0 || !wasmLength(uint64(length)) {
		return 0
	}
	h := r.reserve(1)
	if h == 0 {
		return 0
	}
	if cap(r.inputSpare) < int(length) {
		r.input = make([]byte, int(length))
	} else {
		r.input = r.inputSpare[:int(length)]
	}
	r.inputSpare = nil
	r.inputHandle = h
	return h
}
func (r *Reactor) Input(handle uint32) []byte {
	if handle == 0 || handle != r.inputHandle {
		return nil
	}
	return r.input
}
func (r *Reactor) InputRelease(handle uint32) {
	if !r.busy && handle != 0 && handle == r.inputHandle {
		r.inputHandle = 0
		if cap(r.input) <= 1<<20 {
			clear(r.input)
			r.inputSpare = r.input[:0]
		}
		r.input = nil
	}
}
func (r *Reactor) Handle() uint32       { return r.op }
func (r *Reactor) OutputHandle() uint32 { return r.outputHandle }
func (r *Reactor) Output(handle uint32) []byte {
	if handle == 0 || handle != r.outputHandle {
		return nil
	}
	return r.output
}
func (r *Reactor) OutputRelease(handle uint32) {
	if !r.busy && handle != 0 && handle == r.outputHandle {
		r.outputHandle, r.output = 0, nil
	}
}

type reactorFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type reactorCursorNeed struct {
	kind uint32
	need search.Need
}

type reactorNeed struct {
	Kind      uint32 `json:"kind"`
	Path      string `json:"path"`
	Limit     int64  `json:"limit"`
	TokenLow  uint32 `json:"tokenLow"`
	TokenHigh uint32 `json:"tokenHigh"`
}

func invalidReactor(message string) error {
	return &format.Error{Code: format.CodeInvalid, Message: message}
}
func (r *Reactor) clearChild() {
	if r.snapshot != nil {
		r.snapshot.Close()
	}
	if r.query != nil {
		r.query.Close()
	}
	if r.data != nil {
		r.data.Close()
	}
	r.snapshot, r.query, r.data, r.opening = nil, nil, nil, nil
	r.need, r.args, r.valuesOnly = nil, nil, false
}
func (r *Reactor) hasCursor() bool { return r.snapshot != nil || r.query != nil || r.data != nil }

// Cursor I/O is supplied by the worker, never by synchronous Go fetches.
type reactorFetcher struct{}

func (reactorFetcher) Fetch(context.Context, string, int64) ([]byte, error) {
	return nil, errors.New("reactor cursor attempted synchronous I/O")
}
func (r *Reactor) fail(h uint32, err error) uint32 {
	if r.terminal == nil {
		r.terminal = err
	}
	r.clearChild()
	r.done = true
	// Strings are always JSON encodable. Allocation failures are fatal traps.
	b, _ := json.Marshal(reactorFailure{ErrorCode(r.terminal), r.terminal.Error()})
	if !wasmLength(uint64(len(b))) {
		r.terminal = &format.Error{Code: format.CodeSize, Message: "reactor error output exceeds wasm32 signed int"}
		b, _ = json.Marshal(reactorFailure{ErrorCode(r.terminal), r.terminal.Error()})
	}
	r.outputHandle, r.output = h, b
	return Error
}
func (r *Reactor) publish(h, status uint32, value any) uint32 {
	b, err := json.Marshal(value)
	if err != nil {
		return r.fail(h, err)
	}
	if !wasmLength(uint64(len(b))) {
		return r.fail(h, &format.Error{Code: format.CodeSize, Message: "reactor output exceeds wasm32 signed int"})
	}
	r.outputHandle, r.output = h, b
	return status
}

// Begin borrows a JSON string array. Even a domain failure owns an operation
// until Close; successful immediate operations produce their result in Next.
func (r *Reactor) Begin(kind, input uint32) uint32 {
	if r.busy || r.op != 0 || r.outputHandle != 0 || input == 0 || input != r.inputHandle || kind < Open || kind > FilterValues {
		return Misuse
	}
	// Reserve both operation identity and a possible error output atomically.
	h := r.reserve(2)
	if h == 0 {
		return Misuse
	}
	r.busy = true
	defer func() { r.busy = false }()
	r.op, r.kind, r.done, r.terminal = h, kind, false, nil
	out := h + 1
	// Keep unopened search/data precedence ahead of argument parsing.
	if (kind == QueryKind || kind == DataKind || kind == FilterValues) && r.engine == nil {
		return r.fail(out, errors.New("the core is not open"))
	}
	var args []string
	if err := json.Unmarshal(r.input, &args); err != nil {
		return r.fail(out, invalidReactor("reactor arguments: "+err.Error()))
	}
	count := 0
	switch kind {
	case QueryKind, AnalyseQueryKind:
		count = 2
	case DataKind, AnalyseDocumentKind, FilterValues:
		count = 1
	}
	if args == nil || len(args) != count {
		return r.fail(out, invalidReactor(fmt.Sprintf("reactor arguments: expected %d strings", count)))
	}
	switch kind {
	case Open:
		var err error
		r.opening, r.snapshot, err = search.BeginOpen(reactorFetcher{}, r.opt)
		if err != nil {
			return r.fail(out, err)
		}
	case QueryKind:
		req, err := ParseRequest(args[0], args[1])
		if err != nil {
			return r.fail(out, err)
		}
		r.query = r.engine.BeginQuery(req)
	case DataKind:
		ref, err := ParseReference(args[0])
		if err != nil {
			return r.fail(out, err)
		}
		r.data = r.engine.BeginData(ref)
	case FilterValues:
		r.valuesOnly = true
		r.query = r.engine.BeginFilterValues(args[0])
	default:
		r.args = args
	}
	return OK
}

func (r *Reactor) profiles() []string {
	out := []string{}
	if r.engine != nil {
		for _, profile := range r.engine.Profiles() {
			out = append(out, profile)
		}
	}
	return out
}
func (r *Reactor) Next(op uint32) uint32 {
	if r.busy && op != 0 && op == r.op {
		r.interrupt(false)
		return Misuse
	}
	if op == 0 || op != r.op || r.outputHandle != 0 {
		return Misuse
	}
	if r.done && r.terminal == nil {
		return Done
	}
	// No child advancement may transfer output without a reserved identity.
	h := r.reserve(1)
	if h == 0 {
		return Misuse
	}
	r.busy = true
	defer func() { r.busy = false }()
	if r.terminal != nil {
		return r.fail(h, r.terminal)
	}
	if r.need != nil {
		return r.publishNeed(h)
	}
	if !r.hasCursor() {
		var value any
		var err error
		switch r.kind {
		case AnalyseDocumentKind:
			value, err = AnalyseDocument(r.args[0])
		case AnalyseQueryKind:
			value = analysis.AnalyseQuery(r.args[0], r.args[1])
		case Profiles:
			value = r.profiles()
		default:
			err = errors.New("reactor operation has no child")
		}
		r.args = nil
		r.done = true
		if err != nil {
			return r.fail(h, err)
		}
		return r.publish(h, Result, value)
	}
	ctx := context.Background()
	var need *search.Need
	var done bool
	var value any
	var err error
	switch {
	case r.snapshot != nil:
		var step search.SnapshotStep
		step, err = r.snapshot.Next(ctx)
		need, done = step.Need, step.Done
		if done && err == nil {
			r.engine = r.opening
			value = r.profiles()
		}
	case r.query != nil:
		var step search.QueryStep
		step, err = r.query.Next(ctx)
		need, done = step.Need, step.Done
		if done && err == nil {
			if r.valuesOnly {
				step.Response.Results = nil
				step.Response.Total = 0
			}
			value = queryBorrowed(step.Response)
		}
	case r.data != nil:
		var step search.DataStep
		step, err = r.data.Next(ctx)
		need, done = step.Need, step.Done
		if done && err == nil {
			if step.Fragment == nil {
				err = errors.New("reactor data returned no fragment")
			} else {
				value, err = Data(step.Result, step.Fragment)
			}
		}
	}
	if err != nil {
		return r.fail(h, err)
	}
	if r.terminal != nil {
		return r.fail(h, r.terminal)
	}
	if need != nil {
		kind := uint32(2)
		if need.Path == "head.json" || strings.HasPrefix(need.Path, "manifests/") {
			kind = 1
		}
		r.need = &reactorCursorNeed{kind: kind, need: *need}
		return r.publishNeed(h)
	}
	if !done {
		return r.fail(h, errors.New("reactor cursor returned no step"))
	}
	r.clearChild()
	r.done = true
	return r.publish(h, Result, value)
}
func (r *Reactor) publishNeed(h uint32) uint32 {
	n := r.need
	return r.publish(h, Need, reactorNeed{n.kind, n.need.Path, n.need.Limit, uint32(n.need.Token), uint32(n.need.Token >> 32)})
}

// Supply validates transport identity before handing the exact retained Need
// to search. Input bytes remain caller-owned and are borrowed synchronously.
func (r *Reactor) Supply(op, kind, low, high, input, mode uint32) uint32 {
	if r.busy && op != 0 && op == r.op {
		r.interrupt(false)
		return Misuse
	}
	if op == 0 || op != r.op || r.outputHandle != 0 || r.done || r.need == nil || !r.hasCursor() || input == 0 || input != r.inputHandle || mode > 1 {
		return Misuse
	}
	n := *r.need
	if kind != n.kind || low != uint32(n.need.Token) || high != uint32(n.need.Token>>32) {
		return Misuse
	}
	h := r.reserve(1)
	if h == 0 {
		return Misuse
	}
	r.busy = true
	defer func() { r.busy = false }()
	var fetchErr error
	b := r.input
	if mode == 1 {
		var failure reactorFailure
		if err := json.Unmarshal(b, &failure); err != nil {
			return r.fail(h, invalidReactor("fetch error: "+err.Error()))
		}
		fetchErr = FetchError(failure.Code, failure.Message)
		b = nil
	}
	var err error
	switch {
	case r.snapshot != nil:
		err = r.snapshot.Supply(context.Background(), n.need, b, fetchErr)
	case r.query != nil:
		err = r.query.Supply(context.Background(), n.need, b, fetchErr)
	case r.data != nil:
		err = r.data.Supply(context.Background(), n.need, b, fetchErr)
	}
	if err != nil {
		return r.fail(h, err)
	}
	if r.terminal != nil {
		return r.fail(h, r.terminal)
	}
	r.need = nil
	return OK
}

// interrupt invalidates the child immediately during a callback. Pointer/slot
// cleanup waits until the outer call returns; fail preserves the first cause.
func (r *Reactor) interrupt(cancel bool) {
	if r.terminal == nil {
		if cancel {
			r.terminal = context.Canceled
		} else {
			r.terminal = errors.New("reactor operation interrupted")
		}
	}
	r.clearChild()
}

func (r *Reactor) Close(op uint32) {
	if op == 0 || op != r.op {
		return
	}
	if r.busy {
		r.interrupt(false)
		return
	}
	r.clearChild()
	r.op, r.kind, r.done, r.terminal = 0, 0, false, nil
}
func (r *Reactor) Cancel(op uint32) {
	if op == 0 || op != r.op || r.done {
		return
	}
	if r.busy {
		r.interrupt(true)
		return
	}
	r.interrupt(true)
	r.done = true
}
