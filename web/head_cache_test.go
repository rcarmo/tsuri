package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TSURI-001.10: revalidation must observe head changes within one second.
func TestHeadSameSecondRefresh(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "head.json")
	stamp := time.Unix(1700000000, 0).UTC()
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	h := Handler(dir)
	write(`{"generation":"old"}`)
	first := httptest.NewRecorder()
	h.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/head.json", nil))
	if first.Code != http.StatusOK || first.Body.String() != `{"generation":"old"}` {
		t.Fatalf("initial head: %d %s", first.Code, first.Body.String())
	}
	write(`{"generation":"new"}`)
	// Include a date validator saved by an older server version even when
	// the current response no longer advertises Last-Modified.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			r := httptest.NewRequest(method, "/head.json", nil)
			r.Header.Set("If-Modified-Since", stamp.Format(http.TimeFormat))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("changed head reused stale date validator: status %d", w.Code)
			}
			if method == http.MethodGet && w.Body.String() != `{"generation":"new"}` || method == http.MethodHead && w.Body.Len() != 0 {
				t.Fatalf("changed head body: %q", w.Body.String())
			}
			if w.Header().Get("Last-Modified") != "" || w.Header().Get("Cache-Control") != "no-cache, must-revalidate" {
				t.Fatalf("mutable head validators: %v", w.Header())
			}
		})
	}
	// Other files keep their ordinary conditional-request behaviour.
	r := httptest.NewRequest(http.MethodGet, "/index.html", nil)
	r.Header.Set("If-Modified-Since", stamp.Format(http.TimeFormat))
	if err := os.Rename(name, filepath.Join(dir, "index.html")); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("ordinary file revalidation: %d %q", w.Code, w.Body.String())
	}
}
