package browsercore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/search"
)

// The bundle wrapper is test input only; production decoding remains unchanged.
func reactorFixture(tb testing.TB) map[string][]byte {
	tb.Helper()
	b, err := os.ReadFile("../../testdata/fixtures/legacy-v1/bundle.json")
	if err != nil {
		tb.Fatal(err)
	}
	var bundle struct {
		Files map[string]struct {
			Base64 string `json:"base64"`
		} `json:"files"`
	}
	if err := json.Unmarshal(b, &bundle); err != nil {
		tb.Fatal(err)
	}
	if len(bundle.Files) == 0 {
		tb.Fatal("empty fixture file map")
	}
	files := make(map[string][]byte, len(bundle.Files))
	for path, entry := range bundle.Files {
		data, err := base64.StdEncoding.DecodeString(entry.Base64)
		if err != nil {
			tb.Fatalf("decode %s: %v", path, err)
		}
		files[path] = data
	}
	return files
}

func reactorInput(tb testing.TB, r *Reactor, b []byte) uint32 {
	tb.Helper()
	h := r.InputAlloc(uint32(len(b)))
	if h == 0 {
		tb.Fatal("input allocation rejected")
	}
	copy(r.Input(h), b)
	return h
}

func reactorBegin(tb testing.TB, r *Reactor, kind uint32, args []string) (uint32, uint32) {
	tb.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		tb.Fatal(err)
	}
	h := reactorInput(tb, r, b)
	borrowed := r.Input(h)
	status := r.Begin(kind, h)
	for i := range borrowed {
		borrowed[i] = 0xff
	}
	r.InputRelease(h)
	if r.Input(h) != nil {
		tb.Fatal("released input remains addressable")
	}
	return r.Handle(), status
}

func reactorCopyOutput(tb testing.TB, r *Reactor) []byte {
	tb.Helper()
	h := r.OutputHandle()
	if h == 0 {
		tb.Fatal("missing output handle")
	}
	b := append([]byte(nil), r.Output(h)...)
	r.OutputRelease(h)
	r.OutputRelease(h)
	if r.Output(h) != nil || r.OutputHandle() != 0 {
		tb.Fatal("released output remains addressable")
	}
	return b
}

// Every Supply gets a separate borrowed buffer, poisoned before the next step.
func reactorDrive(tb testing.TB, r *Reactor, op uint32, files map[string][]byte) ([]byte, []string) {
	tb.Helper()
	var paths []string
	for i := 0; i < 200; i++ {
		status := r.Next(op)
		switch status {
		case Need:
			var need reactorNeed
			if err := json.Unmarshal(reactorCopyOutput(tb, r), &need); err != nil {
				tb.Fatal(err)
			}
			original, ok := files[need.Path]
			if !ok {
				tb.Fatalf("missing fixture path %s", need.Path)
			}
			paths = append(paths, need.Path)
			h := reactorInput(tb, r, original)
			borrowed := r.Input(h)
			status = r.Supply(op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 0)
			for j := range borrowed {
				borrowed[j] ^= 0xff
			}
			r.InputRelease(h)
			if status != OK {
				tb.Fatalf("supply %s: status %d", need.Path, status)
			}
		case Result:
			b := reactorCopyOutput(tb, r)
			for j := 0; j < 2; j++ {
				if r.Next(op) != Done || r.OutputHandle() != 0 {
					tb.Fatal("completion transferred output twice")
				}
			}
			r.Close(op)
			if r.Next(op) != Misuse {
				tb.Fatal("closed operation accepted")
			}
			return b, paths
		case Error:
			tb.Fatalf("reactor error: %s", reactorCopyOutput(tb, r))
		default:
			tb.Fatalf("unexpected step %d", status)
		}
	}
	tb.Fatal("reactor did not finish")
	return nil, nil
}

func reactorOpen(tb testing.TB, files map[string][]byte) *Reactor {
	tb.Helper()
	r := NewReactor(search.Options{})
	op, status := reactorBegin(tb, r, Open, []string{})
	if status != OK {
		tb.Fatalf("open begin: %d", status)
	}
	b, paths := reactorDrive(tb, r, op, files)
	if string(b) != `["en"]` || len(paths) == 0 || paths[0] != "head.json" {
		tb.Fatalf("open: %s, paths %v", b, paths)
	}
	return r
}

func TestReactorFixtureQueryAndLazyData(t *testing.T) {
	files := reactorFixture(t)
	r := reactorOpen(t, files)
	op, status := reactorBegin(t, r, QueryKind, []string{"heron", `{"profile":"en","facets":true}`})
	if status != OK {
		t.Fatalf("query begin: %d", status)
	}
	b, paths := reactorDrive(t, r, op, files)
	for _, path := range paths {
		if strings.HasPrefix(path, "fragments/") {
			t.Fatalf("query fetched fragment %s", path)
		}
	}
	var q QueryResponse
	if err := json.Unmarshal(b, &q); err != nil {
		t.Fatal(err)
	}
	if q.Total != 1 || len(q.Results) != 1 || q.Facets == nil || len(q.Facets) != 0 {
		t.Fatalf("query: %s", b)
	}
	hit := q.Results[0]
	ref := hit.Ref
	// Independent oracle from the retained fixture: one English word in doc 0.
	if hit.DocID != 0 || hit.URL != "" || ref.DocID != 0 || ref.Profile != "en" || ref.WordCount != 1 || ref.Generation == "" || !reflect.DeepEqual(ref.Positions, []uint32{0}) || !reflect.DeepEqual(ref.Weights, []float64{24}) {
		t.Fatalf("hit: %+v", hit)
	}
	encoded, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	op, status = reactorBegin(t, r, DataKind, []string{string(encoded)})
	if status != OK {
		t.Fatalf("data begin: %d", status)
	}
	b, paths = reactorDrive(t, r, op, files)
	fragments := 0
	for _, path := range paths {
		if strings.HasPrefix(path, "fragments/") {
			fragments++
		}
	}
	if fragments != 1 {
		t.Fatalf("lazy data fragment fetches: %v", paths)
	}
	var data ResultData
	if err := json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	if data.URL != "/a" || data.Excerpt != "heron" || !reflect.DeepEqual(data.Highlights, []search.Range{{Start: 0, End: 5}}) || data.SubResults == nil || len(data.SubResults) != 0 {
		t.Fatalf("data: %s", b)
	}
}

func TestReactorSlotsAndStaleHandles(t *testing.T) {
	r := NewReactor(search.Options{})
	h := reactorInput(t, r, []byte(`[]`))
	if r.InputAlloc(0) != 0 || r.Input(h+1) != nil || r.Input(0) != nil {
		t.Fatal("input slot/identity")
	}
	r.InputRelease(h + 1)
	if r.Input(h) == nil {
		t.Fatal("stale release cleared input")
	}
	if r.Begin(0, h) != Misuse || r.Begin(Profiles, h+1) != Misuse {
		t.Fatal("invalid begin accepted")
	}
	if r.Begin(Profiles, h) != OK {
		t.Fatal("profiles begin")
	}
	op := r.Handle()
	if r.Begin(Profiles, h) != Misuse || r.Next(op+1) != Misuse {
		t.Fatal("occupied/stale operation accepted")
	}
	r.Close(op + 1)
	r.Cancel(op + 1)
	r.InputRelease(h)
	if r.Next(op) != Result {
		t.Fatal("profiles result")
	}
	out := r.OutputHandle()
	saved := append([]byte(nil), r.Output(out)...)
	if r.Next(op) != Misuse || r.Output(out+1) != nil || r.Output(0) != nil {
		t.Fatal("output slot/identity")
	}
	r.OutputRelease(out + 1)
	r.Close(op)
	if !bytes.Equal(saved, r.Output(out)) {
		t.Fatal("close destroyed independent output")
	}
	h2 := reactorInput(t, r, []byte(`[]`))
	if h2 == h || r.Begin(Profiles, h2) != Misuse {
		t.Fatal("output must block begin")
	}
	r.OutputRelease(out)
	if r.Begin(Profiles, h2) != OK {
		t.Fatal("recovery begin")
	}
	op2 := r.Handle()
	if op2 == op || r.Next(op) != Misuse {
		t.Fatal("operation identity reused")
	}
	r.InputRelease(h)
	if r.Input(h2) == nil {
		t.Fatal("old input release cleared new input")
	}
	r.InputRelease(h2)
	if r.Next(op2) != Result {
		t.Fatal("second result")
	}
	out2 := r.OutputHandle()
	r.OutputRelease(out)
	if r.Output(out2) == nil {
		t.Fatal("old output release cleared new output")
	}
	reactorCopyOutput(t, r)
	if r.Next(op2) != Done || r.Next(op2) != Done {
		t.Fatal("done state")
	}
	r.Close(op2)
}

func TestReactorMalformedArgumentsAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  uint32
		input string
	}{
		{"syntax", Profiles, `[`}, {"null", Profiles, `null`}, {"object", Profiles, `{}`},
		{"nonstring", Profiles, `[1]`}, {"count", Profiles, `["en"]`},
		{"analysis-count", AnalyseQueryKind, `["heron"]`},
		{"document-json", AnalyseDocumentKind, `["{"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReactor(search.Options{})
			h := reactorInput(t, r, []byte(tc.input))
			status := r.Begin(tc.kind, h)
			op := r.Handle()
			r.InputRelease(h)
			if status == OK {
				status = r.Next(op)
			}
			if status != Error {
				t.Fatalf("status %d", status)
			}
			first := reactorCopyOutput(t, r)
			var failure reactorFailure
			if err := json.Unmarshal(first, &failure); err != nil || failure.Code != "invalid" || failure.Message == "" {
				t.Fatalf("failure %s: %v", first, err)
			}
			if r.Next(op) != Error || !bytes.Equal(first, reactorCopyOutput(t, r)) {
				t.Fatal("terminal error changed")
			}
			r.Close(op)
			op, status = reactorBegin(t, r, Profiles, []string{})
			if status != OK {
				t.Fatal("error recovery begin")
			}
			b, _ := reactorDrive(t, r, op, nil)
			if string(b) != `[]` {
				t.Fatalf("profiles %s", b)
			}
		})
	}
	for _, kind := range []uint32{QueryKind, DataKind, FilterValues} {
		r := NewReactor(search.Options{})
		h := reactorInput(t, r, []byte(`[`))
		if r.Begin(kind, h) != Error {
			t.Fatal("unopened operation accepted")
		}
		if !strings.Contains(string(reactorCopyOutput(t, r)), "not open") {
			t.Fatal("unopened precedence changed")
		}
		r.InputRelease(h)
		r.Close(r.Handle())
	}
}

func TestReactorSupplyIdentityAndRetainedNeed(t *testing.T) {
	files := reactorFixture(t)
	r := NewReactor(search.Options{})
	op, status := reactorBegin(t, r, Open, []string{})
	if status != OK || r.Next(op) != Need {
		t.Fatal("open need")
	}
	var need reactorNeed
	output := r.OutputHandle()
	if err := json.Unmarshal(append([]byte(nil), r.Output(output)...), &need); err != nil {
		t.Fatal(err)
	}
	h := reactorInput(t, r, files[need.Path])
	if r.Supply(op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 0) != Misuse {
		t.Fatal("supply with output occupied")
	}
	r.OutputRelease(output)
	for _, tc := range []struct {
		name                             string
		op, kind, low, high, input, mode uint32
	}{
		{"operation", op + 1, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 0},
		{"kind", op, 0, need.TokenLow, need.TokenHigh, h, 0},
		{"low", op, uint32(need.Kind), need.TokenLow ^ 1, need.TokenHigh, h, 0},
		{"high", op, uint32(need.Kind), need.TokenLow, need.TokenHigh ^ 1, h, 0},
		{"input", op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h + 1, 0},
		{"mode", op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if r.Supply(tc.op, tc.kind, tc.low, tc.high, tc.input, tc.mode) != Misuse {
				t.Fatal("bad supply accepted")
			}
			if r.Next(op) != Need {
				t.Fatal("misuse lost need")
			}
			var again reactorNeed
			if err := json.Unmarshal(reactorCopyOutput(t, r), &again); err != nil || again != need {
				t.Fatalf("need changed: %+v %v", again, err)
			}
		})
	}
	borrowed := r.Input(h)
	if r.Supply(op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 0) != OK {
		t.Fatal("correct supply rejected")
	}
	for i := range borrowed {
		borrowed[i] = 0xff
	}
	if r.Supply(op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 0) != Misuse {
		t.Fatal("duplicate supply accepted")
	}
	r.InputRelease(h)
	reactorDrive(t, r, op, files)
}

func TestReactorFetchFailureAndCancel(t *testing.T) {
	for _, mode := range []string{"fetch", "bad-error-json", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			r := NewReactor(search.Options{})
			op, status := reactorBegin(t, r, Open, []string{})
			if status != OK || r.Next(op) != Need {
				t.Fatal("open need")
			}
			var need reactorNeed
			if err := json.Unmarshal(reactorCopyOutput(t, r), &need); err != nil {
				t.Fatal(err)
			}
			if mode == "cancel" {
				r.Cancel(op)
				status = r.Next(op)
			} else {
				b := []byte(`{"code":"offline","message":"unavailable"}`)
				if mode == "bad-error-json" {
					b = []byte(`{`)
				}
				h := reactorInput(t, r, b)
				status = r.Supply(op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 1)
				r.InputRelease(h)
			}
			if status != Error {
				t.Fatalf("status %d", status)
			}
			first := reactorCopyOutput(t, r)
			var failure reactorFailure
			if err := json.Unmarshal(first, &failure); err != nil || failure.Code == "" || failure.Message == "" {
				t.Fatalf("error %s: %v", first, err)
			}
			if mode == "bad-error-json" && failure.Code != "invalid" {
				t.Fatalf("code %s", failure.Code)
			}
			if r.Next(op) != Error || !bytes.Equal(first, reactorCopyOutput(t, r)) {
				t.Fatal("error replay")
			}
			r.Close(op)
			op, status = reactorBegin(t, r, Open, []string{})
			if status != OK {
				t.Fatal("reopen begin")
			}
			reactorDrive(t, r, op, reactorFixture(t))
		})
	}
}

func TestReactorLengthAndSequenceBounds(t *testing.T) {
	r := NewReactor(search.Options{})
	if r.InputAlloc(1<<31) != 0 || r.InputAlloc(^uint32(0)) != 0 || r.sequence != 0 || r.input != nil {
		t.Fatal("oversize input allocated or reserved identity")
	}
	if !wasmLength(1<<31-1) || wasmLength(1<<31) {
		t.Fatal("signed wasm length boundary")
	}
	h := r.InputAlloc(0)
	if h == 0 || len(r.Input(h)) != 0 {
		t.Fatal("zero-length input")
	}
	if r.Begin(Profiles, h) != Error {
		t.Fatal("empty JSON must be a domain error")
	}
	reactorCopyOutput(t, r)
	r.Close(r.Handle())
	r.InputRelease(h)
	r.sequence = ^uint32(0) - 1
	h = reactorInput(t, r, []byte(`[]`))
	if r.Begin(Profiles, h) != Misuse || r.Handle() != 0 || r.sequence != ^uint32(0) {
		t.Fatal("non-atomic begin reservation")
	}
	r.InputRelease(h)
	if r.InputAlloc(0) != 0 {
		t.Fatal("sequence wrapped")
	}
	r = NewReactor(search.Options{})
	op, status := reactorBegin(t, r, Profiles, []string{})
	if status != OK {
		t.Fatal("begin")
	}
	r.sequence = ^uint32(0)
	if r.Next(op) != Misuse || r.done || r.OutputHandle() != 0 {
		t.Fatal("next advanced without output identity")
	}
	r.Close(op)
	r = NewReactor(search.Options{})
	op, status = reactorBegin(t, r, Open, []string{})
	if status != OK || r.Next(op) != Need {
		t.Fatal("need")
	}
	var need reactorNeed
	if err := json.Unmarshal(reactorCopyOutput(t, r), &need); err != nil {
		t.Fatal(err)
	}
	h = reactorInput(t, r, []byte(`{}`))
	r.sequence = ^uint32(0)
	if r.Supply(op, uint32(need.Kind), need.TokenLow, need.TokenHigh, h, 0) != Misuse || r.need == nil || r.done {
		t.Fatal("supply advanced at exhaustion")
	}
	r.InputRelease(h)
	r.Close(op)
}

var reactorBenchBytes []byte
var reactorBenchQuery QueryResponse

func BenchmarkReactorWarmQueryCompletion(b *testing.B) {
	files := reactorFixture(b)
	r := reactorOpen(b, files)
	args := []string{"heron", `{"profile":"en","facets":true}`}
	op, status := reactorBegin(b, r, QueryKind, args)
	if status != OK {
		b.Fatal("warm begin")
	}
	reactorDrive(b, r, op, files)
	encoded, err := json.Marshal(args)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Use a fresh transport identity space over the already warmed engine.
		*r = Reactor{engine: r.engine, opt: r.opt}
		h := r.InputAlloc(uint32(len(encoded)))
		copy(r.Input(h), encoded)
		if r.Begin(QueryKind, h) != OK {
			b.Fatal("begin")
		}
		r.InputRelease(h)
		op = r.Handle()
		if r.Next(op) != Result {
			b.Fatal("warm query unexpectedly needs I/O")
		}
		reactorBenchBytes = r.Output(r.OutputHandle())
		r.OutputRelease(r.OutputHandle())
		if r.Next(op) != Done {
			b.Fatal("done")
		}
		r.Close(op)
	}
}

func BenchmarkReactorWarmQueryConversion(b *testing.B) {
	files := reactorFixture(b)
	r := reactorOpen(b, files)
	req := search.Request{Text: "heron", Profile: "en", Facets: true}
	op, status := reactorBegin(b, r, QueryKind, []string{"heron", `{"profile":"en","facets":true}`})
	if status != OK {
		b.Fatal("warm begin")
	}
	reactorDrive(b, r, op, files)
	child := r.engine.BeginQuery(req)
	step, err := child.Next(context.Background())
	if err != nil || !step.Done || step.Output == nil {
		b.Fatalf("warm response: %+v %v", step, err)
	}
	resp := step.Output.Response
	defer step.Output.Release()
	defer child.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		reactorBenchQuery = Query(resp)
	}
}

func BenchmarkReactorInputCopy(b *testing.B) {
	for _, size := range []int{64, 1 << 20} {
		name := "64B"
		if size > 64 {
			name = "1MiB"
		}
		b.Run(name, func(b *testing.B) {
			src := bytes.Repeat([]byte{'x'}, size)
			r := NewReactor(search.Options{})
			b.ReportAllocs()
			b.SetBytes(int64(size))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				*r = Reactor{}
				h := r.InputAlloc(uint32(size))
				copy(r.Input(h), src)
				r.InputRelease(h)
			}
		})
	}
}

func TestReactorOpenedMalformedOptionsAndReference(t *testing.T) {
	files := reactorFixture(t)
	r := reactorOpen(t, files)
	for _, tc := range []struct {
		kind uint32
		args []string
	}{
		{QueryKind, []string{"heron", `{`}},
		{DataKind, []string{`{`}},
	} {
		op, status := reactorBegin(t, r, tc.kind, tc.args)
		if status != Error {
			t.Fatalf("malformed begin: %d", status)
		}
		var failure reactorFailure
		if err := json.Unmarshal(reactorCopyOutput(t, r), &failure); err != nil || failure.Code != "invalid" {
			t.Fatalf("failure: %+v %v", failure, err)
		}
		r.Close(op)
	}
	op, status := reactorBegin(t, r, QueryKind, []string{"heron", `{"profile":"en","facets":true}`})
	if status != OK {
		t.Fatal("query after errors")
	}
	reactorDrive(t, r, op, files)
}

func TestReactorImmediateSourceTable(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind uint32
		args []string
	}{
		{"profiles", Profiles, []string{}},
		{"query-analysis", AnalyseQueryKind, []string{"heron", "en"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReactor(search.Options{})
			op, status := reactorBegin(t, r, tc.kind, tc.args)
			if status != OK {
				t.Fatalf("begin: %d", status)
			}
			b, paths := reactorDrive(t, r, op, nil)
			if len(paths) != 0 || !json.Valid(b) || string(b) == "null" {
				t.Fatalf("immediate output: %s, %v", b, paths)
			}
		})
	}
}

func TestReactorWarmInputNoAllocation(t *testing.T) {
	var r Reactor
	h := r.InputAlloc(4096)
	r.InputRelease(h)
	n := testing.AllocsPerRun(20, func() {
		h := r.InputAlloc(4096)
		if h == 0 || len(r.Input(h)) != 4096 {
			t.Fatal("input slot")
		}
		r.InputRelease(h)
	})
	if n != 0 {
		t.Fatalf("warm input allocations %.0f, want0", n)
	}
	if r.Input(h) != nil {
		t.Fatal("released handle remains usable")
	}
	large := r.InputAlloc(2 << 20)
	r.InputRelease(large)
	if r.input != nil || r.inputSpare != nil {
		t.Fatal("oversized input retained")
	}
}

func TestReactorInputAllocationCeiling(t *testing.T) {
	var r Reactor
	source := bytes.Repeat([]byte{'x'}, 4096)
	allocations := testing.AllocsPerRun(20, func() {
		r = Reactor{}
		h := r.InputAlloc(uint32(len(source)))
		copy(r.Input(h), source)
		r.InputRelease(h)
	})
	// One owned input buffer; no extra copy or per-slot wrapper is required.
	if allocations > 1 {
		t.Fatalf("input allocations %.0f, want <= 1", allocations)
	}
}
