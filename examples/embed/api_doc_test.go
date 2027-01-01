package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/rcarmo/tsuri/format"
	"github.com/rcarmo/tsuri/publish"
	"github.com/rcarmo/tsuri/search"
	"github.com/rcarmo/tsuri/state"
	"github.com/rcarmo/tsuri/web"
)

func TestDocumentedConsumerAPI(t *testing.T) {
	dir := t.TempDir()
	indexDir := filepath.Join(dir, "index")
	store, err := state.Open(filepath.Join(dir, "state"), indexDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publish.GC(t.Context(), store, publish.GCOptions{KeepGenerations: 2}); err != nil {
		t.Fatal(err)
	}

	digest := format.Digest(fmt.Sprintf("%x", sha256.Sum256([]byte("manifest"))))
	d := format.Descriptor{Kind: format.KindManifest, Digest: digest, StoredSize: 80, DecodedSize: 100}
	ref := format.FileRef{Path: d.Path(), Digest: digest, Size: d.StoredSize}
	profile := format.HeadProfile{Name: "en", Path: ref.Path, Digest: ref.Digest, Size: ref.Size}
	want, err := format.EncodeHead(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref, Profiles: []format.HeadProfile{profile}})
	if err != nil {
		t.Fatal(err)
	}
	tag := format.Digest(fmt.Sprintf("%x", sha256.Sum256(want)))
	raw, err := format.RestoreHead(d, nil, tag, profile)
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatalf("restore head = %s, %v", raw, err)
	}
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(indexDir, "head.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(indexDir)))
	defer srv.Close()
	for _, f := range []search.Fetcher{search.NewDirFetcher(indexDir), web.NewHTTPFetcher(srv.URL, srv.Client())} {
		if got, err := f.Fetch(t.Context(), "head.json", format.MaxHeadSize); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%T fetch = %s, %v", f, got, err)
		}
	}
}
