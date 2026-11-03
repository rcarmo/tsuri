package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHandler(t *testing.T) {
	dir := t.TempDir()
	for p, body := range map[string]string{
		"head.json":                  `{}`,
		"manifests/abc.cbor.gz":      `{}`,
		"objects/abc.cbor.gz":        "obj",
		"objects/def.cbor.gz":        "frag",
		"index.html":                 "<p>home</p>",
		".private/published.json.gz": "secret",
		"objects/.hidden":            "secret",
	} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("secret"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, "objects", "link.cbor.gz")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(dir))
	defer srv.Close()
	get := func(method, p string) (*http.Response, string) {
		req, _ := http.NewRequest(method, srv.URL+p, nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	for p, want := range map[string][3]string{
		"/head.json":             {"no-cache, must-revalidate", "application/json", `{}`},
		"/manifests/abc.cbor.gz": {"public, max-age=31536000, immutable", "application/octet-stream", `{}`},
		"/objects/abc.cbor.gz":   {"public, max-age=31536000, immutable", "application/octet-stream", "obj"},
		"/objects/def.cbor.gz":   {"public, max-age=31536000, immutable", "application/octet-stream", "frag"},
		"/":                      {"", "text/html; charset=utf-8", "<p>home</p>"},
	} {
		resp, body := get(http.MethodGet, p)
		if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != want[0] || resp.Header.Get("Content-Type") != want[1] || body != want[2] {
			t.Errorf("%s: %d %q %q %q", p, resp.StatusCode, resp.Header.Get("Cache-Control"), resp.Header.Get("Content-Type"), body)
		}
		if resp.Header.Get("Content-Encoding") != "" {
			t.Errorf("%s: content encoding %q", p, resp.Header.Get("Content-Encoding"))
		}
	}
	for _, p := range []string{"/.private/published.json.gz", "/objects/.hidden", "/objects/link.cbor.gz", "/linked/secret", "/objects/", "/objects", "/missing", "/../etc/passwd", "/%2e%2e/secret"} {
		if resp, body := get(http.MethodGet, p); resp.StatusCode != 404 || body == "secret" {
			t.Errorf("%s: %d %q", p, resp.StatusCode, body)
		}
	}
	if resp, body := get(http.MethodHead, "/head.json"); resp.StatusCode != 200 || body != "" {
		t.Errorf("HEAD: %d %q", resp.StatusCode, body)
	}
	if resp, _ := get(http.MethodPost, "/head.json"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", resp.StatusCode)
	}
}
