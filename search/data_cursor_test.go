package search

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func dataCursorNeed(t *testing.T, c *dataCursor) *dataNeed {
	t.Helper()
	s, err := c.next(context.Background())
	if err != nil || s.Done || s.Need == nil {
		t.Fatalf("need: %+v, %v", s, err)
	}
	return s.Need
}

func dataCursorBytes(t *testing.T, f *MapFetcher, n *dataNeed) []byte {
	t.Helper()
	path := ""
	if n.Metadata != nil {
		path = n.Metadata.Path
	} else {
		path = n.Record.Desc.Path()
	}
	b, ok := f.Files[path]
	if !ok {
		t.Fatalf("missing host file %s", path)
	}
	return b
}

func dataCursorDrive(t *testing.T, c *dataCursor, f *MapFetcher) dataStep {
	t.Helper()
	for i := 0; i < 64; i++ {
		s, err := c.next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if s.Done {
			return s
		}
		if s.Need == nil {
			t.Fatal("neither need nor completion")
		}
		if err := c.supply(context.Background(), s.Need, dataCursorBytes(t, f, s.Need), nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("cursor did not progress")
	return dataStep{}
}

func dataCursorSticky(t *testing.T, c *dataCursor, n *dataNeed, err error) {
	t.Helper()
	if CodeOf(err) != CodeInconsistent {
		t.Fatalf("supply error: %v", err)
	}
	for i := 0; i < 2; i++ {
		s, again := c.next(context.Background())
		if again != err || !reflect.DeepEqual(s, dataStep{}) {
			t.Fatalf("non-sticky next: %+v, %v", s, again)
		}
		if again := c.supply(context.Background(), n, nil, nil); again != err {
			t.Fatalf("non-sticky supply: %v", again)
		}
	}
}

func TestDataCursorHostCombined(t *testing.T) {
	for _, columns := range []bool{false, true} {
		for _, budget := range []int64{0, -1, 1} {
			e, f, ref, _ := dataBaseline(t, columns)
			e.opt.CacheBytes = budget
			c := newDataCursor(e, dataCombined, ref, Result{})
			defer c.close()
			ref.Positions[0], ref.Weights[0] = 1, 99
			n := dataCursorNeed(t, c)
			stable := cloneDataNeed(n)
			if n.Record != nil {
				n.Record.Token++
			} else {
				n.Metadata.Path = "mutated"
			}
			next := dataCursorNeed(t, c)
			if !sameDataNeed(next, stable) || next == stable || next == n {
				t.Fatal("need aliases cursor state")
			}
			if err := c.supply(context.Background(), stable, dataCursorBytes(t, f, stable), nil); err != nil {
				t.Fatal(err)
			}
			s := dataCursorDrive(t, c, f)
			dataWantResult(t, s.Result, ref.DocID, ref.Generation)
			dataWantFragment(t, s.Fragment, ref.DocID)
			s.Result.Positions[0], s.Result.Weights[0] = 1, 99
			again, err := c.next(context.Background())
			if err != nil || !again.Done {
				t.Fatalf("repeat completion: %+v, %v", again, err)
			}
			dataWantResult(t, again.Result, ref.DocID, ref.Generation)
			if len(f.Requests) != 0 || e.request != nil || e.pending != nil {
				t.Fatal("host fetched or leaked transaction")
			}
			if budget != 0 && (len(e.cache) != 0 || e.cacheBytes != 0) {
				t.Fatal("tiny/disabled cache retained records")
			}
		}
	}
}

func TestDataCursorFragmentFailureKeepsQueryCommit(t *testing.T) {
	e, f, ref, fragment := dataBaseline(t, true)
	c := newDataCursor(e, dataCombined, ref, Result{})
	defer c.close()
	residents := map[string]*cached{}
	for i := 0; i < 64; i++ {
		n := dataCursorNeed(t, c)
		if n.Record != nil && n.Record.Desc == fragment {
			query := false
			for digest, v := range e.cache {
				if v.pending || (v.desc.Kind != format.KindDirectory && v.desc.Kind != format.KindQueryValues) {
					t.Fatalf("unexpected committed record: %+v", v.desc)
				}
				residents[digest] = v
				query = query || v.desc.Kind == format.KindQueryValues
			}
			if !query || c.owned == nil || e.request != c.owned {
				t.Fatal("query phase not independently committed at fragment need")
			}
			bad := append([]byte(nil), dataCursorBytes(t, f, n)...)
			bad[len(bad)-1] ^= 1
			err := c.supply(context.Background(), n, bad, nil)
			if CodeOf(err) != format.CodeDigest {
				t.Fatalf("corruption: %v", err)
			}
			s, again := c.next(context.Background())
			if again != err || !reflect.DeepEqual(s, dataStep{}) {
				t.Fatalf("partial combined output: %+v, %v", s, again)
			}
			if len(e.cache) != len(residents) || e.pending != nil || e.request != nil || len(f.Requests) != 0 {
				t.Fatal("failed fragment changed commit or fetched")
			}
			for digest, v := range residents {
				if e.cache[digest] != v || v.pending {
					t.Fatal("query resident changed")
				}
			}
			return
		}
		if err := c.supply(context.Background(), n, dataCursorBytes(t, f, n), nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("no fragment need")
}

func TestDataCursorRejectedSupplies(t *testing.T) {
	for _, kind := range []string{"old", "cross-engine", "wrong", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			e, f, ref, _ := dataBaseline(t, true)
			c := newDataCursor(e, dataCombined, ref, Result{})
			defer c.close()
			n := dataCursorNeed(t, c)
			var newer *dataCursor
			switch kind {
			case "old":
				newer = newDataCursor(e, dataCombined, ref, Result{})
				defer newer.close()
			case "cross-engine":
				e2, _, ref2, _ := dataBaseline(t, true)
				other := newDataCursor(e2, dataCombined, ref2, Result{})
				defer other.close()
				n = dataCursorNeed(t, other)
			case "wrong":
				n = cloneDataNeed(n)
				if n.Record != nil {
					n.Record.Token++
				} else {
					n.Metadata.Path += ".wrong"
				}
			case "duplicate":
				if err := c.supply(context.Background(), n, dataCursorBytes(t, f, n), nil); err != nil {
					t.Fatal(err)
				}
			}
			dataCursorSticky(t, c, n, c.supply(context.Background(), n, nil, nil))
			if newer != nil {
				if e.request == nil || !e.request.abandoned || !newer.live() {
					t.Fatal("superseded request not deferred to newer owner")
				}
				newer.close()
			}
			if len(f.Requests) != 0 || e.request != nil || e.pending != nil {
				t.Fatal("rejection leaked work or fetched")
			}
		})
	}
}

func TestDataCursorLegacyV1Bundle(t *testing.T) {
	b, err := os.ReadFile("../testdata/fixtures/legacy-v1/bundle.json")
	if err != nil {
		t.Fatal(err)
	}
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
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	f := &MapFetcher{Files: files}
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if e.manifest.Schema != "tsuri-manifest-v1" {
		t.Fatalf("not legacy: %s", e.manifest.Schema)
	}
	ref := ResultReference{DocID: 0, URL: "/a", Profile: "en", WordCount: 1,
		Generation: e.head.Manifest.Digest, Positions: []uint32{0}, Weights: []float64{7}}
	e.resetCache()
	f.Requests = nil
	c := newDataCursor(e, dataCombined, ref, Result{})
	defer c.close()
	s := dataCursorDrive(t, c, f)
	r := s.Result
	if r.DocID != 0 || r.URL != "/a" || r.Score != 0 || r.profile != "en" || r.wordCount != 1 || r.generation != ref.Generation ||
		!reflect.DeepEqual(r.Positions, []uint32{0}) || !reflect.DeepEqual(r.Weights, []float64{7}) {
		t.Fatalf("legacy result: %+v", r)
	}
	// The retained /a CBOR payload is [0, "/a", "", "heron", [[0, 5]], [], [], []].
	fragment := s.Fragment
	if fragment == nil || fragment.DocID != 0 || fragment.URL != "/a" || fragment.Title != "" || fragment.Text != "heron" ||
		!reflect.DeepEqual(fragment.Spans, []format.Span{{Start: 0, End: 5}}) {
		t.Fatalf("legacy fragment: %+v", fragment)
	}
	if len(f.Requests) != 0 || e.request != nil || e.pending != nil {
		t.Fatal("legacy host fetched or leaked work")
	}
}

func TestDataCursorTransitionABAAndOldClose(t *testing.T) {
	for _, owned := range []bool{false, true} {
		e, f, ref, _ := dataBaseline(t, true)
		c := newDataCursor(e, dataCombined, ref, Result{})
		defer c.close()
		if owned {
			dataCursorNeed(t, c)
		}
		e.begin()
		e.end(nil)
		if e.request != nil {
			t.Fatal("ABA did not return to nil")
		}
		s, err := c.next(context.Background())
		if !reflect.DeepEqual(s, dataStep{}) {
			t.Fatalf("invalidated output: %+v", s)
		}
		dataCursorSticky(t, c, nil, err)
		if len(f.Requests) != 0 {
			t.Fatal("ABA invoked fetcher")
		}
	}
	e, f, ref, _ := dataBaseline(t, true)
	old := newDataCursor(e, dataCombined, ref, Result{})
	dataCursorNeed(t, old)
	newer := newDataCursor(e, dataCombined, ref, Result{})
	defer newer.close()
	n := dataCursorNeed(t, newer)
	if err := newer.supply(context.Background(), n, dataCursorBytes(t, f, n), nil); err != nil {
		t.Fatal(err)
	}
	before := e.CacheStats()
	if before.PendingObjects == 0 {
		t.Fatal("newer request has no pending records")
	}
	request := e.request
	if request == nil || request != newer.owned {
		t.Fatal("new request not owned")
	}
	old.close()
	if e.request != request || !newer.live() || e.CacheStats() != before {
		t.Fatal("old close rolled back newer request")
	}
	s := dataCursorDrive(t, newer, f)
	dataWantResult(t, s.Result, ref.DocID, ref.Generation)
	dataWantFragment(t, s.Fragment, ref.DocID)
	if len(f.Requests) != 0 || e.request != nil || e.pending != nil {
		t.Fatal("new cursor leaked work or fetched")
	}
}
