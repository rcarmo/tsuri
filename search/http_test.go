package search

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestHTTPFetcher(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	f := HTTPFetcher{Base: srv.URL + "/base/", Client: srv.Client()}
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
	if _, err := f.Fetch(ctx, "../x", 5); err == nil {
		t.Fatal("an invalid path was fetched")
	}
}
