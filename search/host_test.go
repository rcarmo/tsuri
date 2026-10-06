package search

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// hostReject keeps checks explicit while reporting their full diagnostic.
func hostReject(t *testing.T, bad bool, message string, args ...any) {
	t.Helper()
	if bad {
		t.Fatalf(message, args...)
	}
}

func hostNeed(t *testing.T, o *Operation) HostNeed {
	t.Helper()
	s, err := o.Next(context.Background())
	hostReject(t, err != nil || s.Need == nil || s.Done || s.Output != nil, "need: %+v, %v", s, err)
	n := *s.Need
	s.Need.Path = "caller mutation"
	again, err := o.Next(context.Background())
	hostReject(t, err != nil || again.Need == nil || *again.Need != n || again.Done || again.Output != nil, "unstable copied need: %+v, %v", again, err)
	return n
}

func hostDrive(t *testing.T, o *Operation, files map[string][]byte) *HostOutput {
	t.Helper()
	for i := 0; i < 200; i++ {
		s, err := o.Next(context.Background())
		hostReject(t, err != nil, "advance: %v", err)
		if s.Done {
			hostReject(t, s.Need != nil || s.Output == nil, "completion: %+v", s)
			again, err := o.Next(context.Background())
			hostReject(t, err != nil || !again.Done || again.Need != nil || again.Output != nil, "repeated output: %+v, %v", again, err)
			o.Close()
			hostReject(t, o.e != nil || o.open != nil || o.query != nil || o.data != nil || o.need != nil, "operation retained work")
			return s.Output
		}
		hostReject(t, s.Need == nil || s.Output != nil, "partial/no output: %+v", s)
		n := hostNeed(t, o)
		original, ok := files[n.Path]
		hostReject(t, !ok, "missing fixture file %s", n.Path)
		b := append([]byte(nil), original...)
		if err := o.Supply(context.Background(), n, b, nil); err != nil {
			t.Fatalf("supply %s: %v", n.Path, err)
		}
		for j := range b {
			b[j] ^= 0xff
		} // Supply must not retain the borrowed buffer.
	}
	t.Fatal("host operation did not finish")
	return nil
}

func hostError(t *testing.T, o *Operation, err error, code format.Code, path string, cause error) {
	t.Helper()
	var typed *Error
	hostReject(t, err == nil || !errors.As(err, &typed) || typed.Code != code || (path != "" && typed.Path != path) || (cause != nil && !errors.Is(err, cause)), "error %v; want %s at %q, cause %v", err, code, path, cause)
	s, again := o.Next(context.Background())
	hostReject(t, again != err || s != (HostStep{}) || o.Supply(context.Background(), HostNeed{}, nil, nil) != err, "first terminal error/output changed")
	o.Cancel()
	o.Close()
	hostReject(t, o.e != nil || o.open != nil || o.query != nil || o.data != nil || o.need != nil, "terminal work retained")
}

func hostClean(t *testing.T, e *Engine) {
	t.Helper()
	hostReject(t, e.hostOperation != nil || e.dataOwner != nil || e.request != nil || e.pending != nil, "engine retained operation/transaction")
}

func TestHostFilesAndOwnership(t *testing.T) {
	files, _ := loadingGeneration(t) // Fixture setup is native; tested operations below are not.
	for _, budget := range []int64{-1, 1, 0} {
		opened := hostDrive(t, BeginOpen(Options{CacheBytes: budget}), files)
		e := opened.Engine
		hostReject(t, e == nil, "open did not transfer engine")
		opened.Release()
		opened.Release()
		req := Request{Text: "salmon", Profile: "en", Facets: true, Filters: []Filter{{Field: "tag", Any: []string{"keep"}}}}
		o := e.BeginQuery(req)
		req.Filters[0].Any[0] = "drop"
		out := hostDrive(t, o, files)
		hostReject(t, len(out.Response.Results) != 1 || out.Response.Results[0].DocID != 0 || out.Response.Results[0].URL != "" || !reflect.DeepEqual(out.Response.Results[0].Positions, []uint32{0, 2}) || !reflect.DeepEqual(out.Response.Facets, map[string]map[string]int{"tag": {"keep": 1, "drop": 0}}), "query: %+v", out.Response)
		ref := out.Response.Results[0].Reference()
		saved := out.Response
		out.Release()
		out.Release()
		hostReject(t, !reflect.DeepEqual(*out, HostOutput{}) || len(saved.Results) != 1, "release damaged transferred copy")
		data := hostDrive(t, e.BeginData(ref), files)
		hostReject(t, data.Engine != nil || data.Fragment == nil || data.Fragment.Text != "Salmon swim salmon" || len(data.Fragment.Filters) != 1 || !reflect.DeepEqual(data.Fragment.Filters[0].Values, []string{"keep"}), "data: %+v", data)
		data.Result.Positions[0] = 99
		data.Result.Weights[0] = 99
		data.Fragment.Spans[0].Start = 99
		data.Fragment.Filters[0].Values[0] = "changed"
		fresh := hostDrive(t, e.BeginData(ref), files)
		hostReject(t, fresh.Result.Positions[0] != 0 || fresh.Result.Weights[0] != ref.Weights[0] || fresh.Fragment.Spans[0].Start != 0 || fresh.Fragment.Filters[0].Values[0] != "keep", "output mutation reached cache/input")
		retained := fresh.Fragment
		fresh.Release()
		fresh.Release()
		hostReject(t, retained.Text != "Salmon swim salmon", "release mutated fragment")
		values := hostDrive(t, e.BeginFilterValues("en"), files)
		hostReject(t, values.Response.Results != nil || !reflect.DeepEqual(values.Response.Facets, map[string]map[string]int{"tag": {"keep": 1, "drop": 2}}), "values: %+v", values.Response)
		values.Response.Facets["tag"]["keep"] = 99
		hostReject(t, hostDrive(t, e.BeginFilterValues("en"), files).Response.Facets["tag"]["keep"] != 1, "facets aliased")
		hostClean(t, e)
	}
	// The real fixtures have empty metadata/anchors: independently cover nonempty copies.
	f := &format.Fragment{Meta: []format.MetaField{{Key: "k", Value: "v"}}, Anchors: []format.FragmentAnchor{{ID: "a"}}, Filters: []format.FragmentFilter{{Field: "f", Values: []string{"v"}}}}
	copied := copyHostFragment(f)
	copied.Meta[0].Value = "changed"
	copied.Anchors[0].ID = "changed"
	copied.Filters[0].Values[0] = "changed"
	hostReject(t, f.Meta[0].Value != "v" || f.Anchors[0].ID != "a" || f.Filters[0].Values[0] != "v", "fragment copy aliased nested fields")
	var nilOutput *HostOutput
	nilOutput.Release()
}

func TestHostDataFixtures(t *testing.T) {
	_, f, ref, _ := dataBaseline(t, true)
	e := hostDrive(t, BeginOpen(Options{}), f.Files).Engine
	out := hostDrive(t, e.BeginData(ref), f.Files)
	dataWantResult(t, out.Result, ref.DocID, ref.Generation)
	dataWantFragment(t, out.Fragment, ref.DocID)
	hostClean(t, e)
	b, err := os.ReadFile("../testdata/fixtures/legacy-v1/bundle.json")
	hostReject(t, err != nil, "read legacy fixture: %v", err)
	var bundle struct {
		Files map[string]struct {
			Base64 string `json:"base64"`
		} `json:"files"`
	}
	if err := json.Unmarshal(b, &bundle); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for path, entry := range bundle.Files {
		files[path], err = base64.StdEncoding.DecodeString(entry.Base64)
		hostReject(t, err != nil, "decode %s: %v", path, err)
	}
	e = hostDrive(t, BeginOpen(Options{}), files).Engine
	hostReject(t, e.manifest.Schema != "tsuri-manifest-v1", "schema %s", e.manifest.Schema)
	ref = ResultReference{DocID: 0, Profile: "en", WordCount: 1, Generation: e.head.Manifest.Digest, Positions: []uint32{0}, Weights: []float64{7}}
	out = hostDrive(t, e.BeginData(ref), files)
	hostReject(t, out.Result.URL != "/a" || !reflect.DeepEqual(out.Result.Positions, ref.Positions) || !reflect.DeepEqual(out.Result.Weights, ref.Weights) || out.Fragment == nil || out.Fragment.Text != "heron" || !reflect.DeepEqual(out.Fragment.Spans, []format.Span{{Start: 0, End: 5}}), "legacy: %+v", out)
	hostClean(t, e)
}

func TestHostSupplyErrors(t *testing.T) {
	for _, mode := range []string{"kind", "token", "path", "limit", "descriptor", "identity", "duplicate", "oversize", "fetch"} {
		t.Run(mode, func(t *testing.T) {
			o := BeginOpen(Options{})
			n := hostNeed(t, o)
			path := n.Path
			b := []byte(nil)
			var fetchErr error
			code := CodeInconsistent
			switch mode {
			case "kind":
				n.Kind = HostRecord
			case "token":
				n.Token++
			case "path":
				n.Path = "wrong"
			case "limit":
				n.Limit++
			case "descriptor":
				n.Descriptor.StoredSize++
			case "identity":
				other := BeginOpen(Options{})
				n = hostNeed(t, other)
				other.Close()
			case "duplicate":
				files, _ := loadingGeneration(t)
				if err := o.Supply(context.Background(), n, files[path], nil); err != nil {
					t.Fatal(err)
				}
			case "oversize", "fetch":
				b = make([]byte, int(n.Limit)+1)
				code = format.CodeSize
				if mode == "fetch" {
					fetchErr = errors.New("host fetch failed")
					code = CodeFetch
				}
			}
			err := o.Supply(context.Background(), n, b, fetchErr)
			hostError(t, o, err, code, path, fetchErr)
		})
	}
	// An old Close must not invalidate sequentially replaced work.
	e, f := queryCursorFixture(t)
	old := e.BeginQuery(Request{Text: "salmon", Profile: "en"})
	n := hostNeed(t, old)
	newer := e.BeginFilterValues("en")
	old.Close()
	err := old.Supply(context.Background(), n, f.Files[n.Path], nil)
	hostError(t, old, err, CodeInconsistent, n.Path, nil)
	hostReject(t, hostDrive(t, newer, f.Files).Response.Facets["tag"]["keep"] != 1 || len(f.Requests) != 0, "old cleanup damaged new work or fetched")
	hostClean(t, e)
}

func TestHostCallbacksAndTermination(t *testing.T) {
	for _, point := range []string{"before", "context-next", "context-supply", "clock"} {
		for _, action := range []string{"cancel", "close", "next", "supply", "begin"} {
			if point == "before" && action != "cancel" && action != "close" {
				continue
			}
			t.Run(point+"/"+action, func(t *testing.T) {
				e, f := queryCursorFixture(t)
				o := e.BeginQuery(Request{Text: "salmon", Profile: "en"})
				var n HostNeed
				if point == "context-supply" {
					n = hostNeed(t, o)
				}
				var nested error
				var rejected *Operation
				calls := 0
				callback := func() {
					calls++
					switch action {
					case "cancel":
						o.Cancel()
					case "close":
						o.Close()
					case "next":
						_, nested = o.Next(context.Background())
					case "supply":
						nested = o.Supply(context.Background(), n, nil, nil)
					case "begin":
						rejected = e.BeginFilterValues("en")
					}
				}
				var ctx context.Context = context.Background()
				if point == "before" {
					callback()
				} else if point == "clock" {
					e.opt.SnapshotLifetime = time.Second
					e.opened = time.Unix(100, 0)
					e.opt.Now = func() time.Time {
						if calls == 0 {
							callback()
						}
						return time.Unix(100, 0)
					}
				} else {
					ctx = reviewContext(1, callback)
				}
				var err error
				if point == "context-supply" {
					err = o.Supply(ctx, n, f.Files[n.Path], nil)
				} else {
					var s HostStep
					s, err = o.Next(ctx)
					hostReject(t, s != (HostStep{}), "callback delivered work: %+v", s)
				}
				code := CodeInconsistent
				var cause error
				if action == "cancel" {
					code = CodeFetch
					cause = context.Canceled
				}
				hostError(t, o, err, code, "", cause)
				hostReject(t, calls != 1, "callback count %d", calls)
				hostReject(t, (action == "next" || action == "supply") && nested != err, "nested error %v differs from %v", nested, err)
				if rejected != nil {
					hostError(t, rejected, err, code, "", cause)
				}
				hostClean(t, e)
				hostReject(t, len(f.Requests) != 0 || len(e.cache) != 0, "terminal callback fetched/admitted records")
				e.opt.Now = nil
				hostDrive(t, e.BeginFilterValues("en"), f.Files)
				hostClean(t, e)
			})
		}
	}
	e, f := queryCursorFixture(t)
	o := e.BeginQuery(Request{Text: "salmon", Profile: "en"})
	n := hostNeed(t, o)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := o.Supply(ctx, n, f.Files[n.Path], nil)
	hostError(t, o, err, CodeFetch, n.Path, context.Canceled)
	hostClean(t, e)
}

func TestHostOpenClockLifetime(t *testing.T) {
	files, _ := loadingGeneration(t)
	calls := 0
	now := time.Unix(100, 0)
	o := BeginOpen(Options{Now: func() time.Time { calls++; return now }, SnapshotLifetime: time.Second})
	n := hostNeed(t, o)
	hostReject(t, calls != 0 || o.e.opt.Now != nil, "open options installed before validation")
	if err := o.Supply(context.Background(), n, files[n.Path], nil); err != nil {
		t.Fatal(err)
	}
	e := hostDrive(t, o, files).Engine
	hostReject(t, calls != 1 || !e.opened.Equal(now), "initial clock: %d, %v", calls, e.opened)
	now = now.Add(2 * time.Second)
	hostDrive(t, e.BeginFilterValues("en"), files)
	before := calls
	hostReject(t, !e.now().Equal(now) || calls != before+1 || o.terminal != nil, "clock lost or retained dead opening operation")
	hostClean(t, e)
}
