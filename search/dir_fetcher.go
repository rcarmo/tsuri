//go:build !wasm

package search

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"strings"

	"github.com/rcarmo/tsuri/format"
)

// DirFetcher reads bounded regular files beneath a trusted local directory.
type DirFetcher string

var _ Fetcher = DirFetcher("")

// NewDirFetcher returns a fetcher rooted at dir.
func NewDirFetcher(dir string) DirFetcher { return DirFetcher(dir) }

// Fetch implements Fetcher. It rejects symbolic links below the root.
func (d DirFetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 0 {
		return nil, &format.Error{Code: format.CodeSize, Message: "negative fetch bound"}
	}
	if !fs.ValidPath(p) || p == "." || strings.ContainsAny(p, "\\\x00") {
		return nil, fmt.Errorf("invalid fetch path %q: %w", p, fs.ErrInvalid)
	}
	root, err := os.OpenRoot(string(d))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for i := range len(p) {
		if p[i] == '/' {
			entry, err := root.Lstat(p[:i])
			if err != nil {
				return nil, err
			}
			if !entry.IsDir() {
				return nil, fmt.Errorf("fetch path component %q is not a directory: %w", p[:i], fs.ErrInvalid)
			}
		}
	}
	seen, err := root.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !seen.Mode().IsRegular() {
		return nil, fmt.Errorf("fetch path %q is not a regular file: %w", p, fs.ErrInvalid)
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entry, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !entry.Mode().IsRegular() || !os.SameFile(seen, entry) {
		return nil, fmt.Errorf("fetch path %q changed during open: %w", p, fs.ErrInvalid)
	}
	readLimit := limit
	if readLimit < math.MaxInt64 {
		readLimit++
	}
	data, err := io.ReadAll(io.LimitReader(f, readLimit))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &format.Error{Code: format.CodeSize, Message: "file exceeds fetch bound"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}
