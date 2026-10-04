// Package web serves a Tsuri public output as ordinary static files
// (TSURI-001.10). It needs no search API: browsers and the native
// reader fetch the head, manifests and objects directly.
package web

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Handler serves the public output in dir for GET and HEAD. Paths with a
// segment starting with ".", directories and symbolic links are not
// found. The head is revalidated on every use; hashed files are
// immutable.
func Handler(dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if !fs.ValidPath(p) || hidden(p) {
			http.NotFound(w, r)
			return
		}
		f, info, err := open(dir, p)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		h := w.Header()
		switch {
		case p == "head.json":
			h.Set("Cache-Control", "no-cache, must-revalidate")
			h.Set("Content-Type", "application/json")
		case strings.HasPrefix(p, "manifests/"):
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
			h.Set("Content-Type", "application/json")
		case strings.HasPrefix(p, "objects/"), strings.HasPrefix(p, "fragments/"):
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
			h.Set("Content-Type", "application/octet-stream")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, path.Base(p), info.ModTime().Truncate(time.Second), f)
	})
}

func hidden(p string) bool {
	for _, s := range strings.Split(p, "/") {
		if strings.HasPrefix(s, ".") {
			return true
		}
	}
	return false
}

// open opens a regular file under dir without following a symbolic link
// at any segment of p. The opened file must be the one checked, so a
// final component replaced after the check is not served. The served
// tree is the user's own output; concurrent replacement of its
// directories is outside this preview server's threat model.
func open(dir, p string) (*os.File, os.FileInfo, error) {
	cur := dir
	var last os.FileInfo
	for _, s := range strings.Split(p, "/") {
		cur = filepath.Join(cur, s)
		info, err := os.Lstat(cur)
		if err != nil {
			return nil, nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, nil, errors.New("symbolic link")
		}
		last = info
	}
	if !last.Mode().IsRegular() {
		return nil, nil, errors.New("not a regular file")
	}
	f, err := os.Open(cur)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || !os.SameFile(info, last)) {
		err = errors.New("file changed")
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}
