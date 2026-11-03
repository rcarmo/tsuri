package web

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestFetcher(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/base/ok":
			w.Write([]byte("12345"))
		case "/base/fail":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	f := Fetcher{Base: srv.URL + "/base/", Client: srv.Client()}
	if b, err := f.Fetch(ctx, "ok", 5); err != nil || string(b) != "12345" {
		t.Fatalf("ok: %q %v", b, err)
	}
	if _, err := f.Fetch(ctx, "ok", 4); format.CodeOf(err) != format.CodeSize {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := f.Fetch(ctx, "missing", 5); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := f.Fetch(ctx, "fail", 5); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("server error: %v", err)
	}
	before := requests.Load()
	for _, path := range []string{"../x", "ok?query", "ok#fragment", "ok\\\\path"} {
		if _, err := f.Fetch(ctx, path, 5); err == nil {
			t.Fatalf("invalid path fetched: %q", path)
		}
	}
	for _, limit := range []int64{-1, math.MaxInt64} {
		if _, err := f.Fetch(ctx, "ok", limit); format.CodeOf(err) != format.CodeSize {
			t.Fatalf("invalid bound %d: %v", limit, err)
		}
	}
	if requests.Load() != before {
		t.Fatal("invalid input reached the network")
	}
	if _, err := f.Fetch(ctx, "ok", 0); format.CodeOf(err) != format.CodeSize {
		t.Fatalf("zero bound: %v", err)
	}
}
