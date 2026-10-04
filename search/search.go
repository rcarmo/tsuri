// Package search queries a Tsuri index generation through a Fetcher.
package search

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/format"
)

// Ranking parameters of tsuri-ranking-v1.
const (
	K1         = 1.2
	B          = 0.75
	BodyWeight = 24
)

// Codes added to the format failure codes.
const (
	CodeFetch               format.Code = "fetch"
	CodeIncompatibleRanking format.Code = "incompatible_ranking"
	CodeInconsistent        format.Code = "inconsistent"
)

// Fetcher returns the bytes of a file relative to the index root.
type Fetcher interface {
	Fetch(ctx context.Context, path string) ([]byte, error)
}

// DirFetcher reads files under a local directory.
type DirFetcher string

// Fetch implements Fetcher.
func (d DirFetcher) Fetch(_ context.Context, p string) ([]byte, error) {
	if !fs.ValidPath(p) {
		return nil, fmt.Errorf("invalid path %q", p)
	}
	return os.ReadFile(filepath.Join(string(d), filepath.FromSlash(p)))
}

// Error is a failed request.
type Error struct {
	Path string
	Code format.Code
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("tsuri search: %s: %s: %v", e.Path, e.Code, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the code of a search or format error, or "".
func CodeOf(err error) format.Code {
	var se *Error
	if errors.As(err, &se) {
		return se.Code
	}
	return format.CodeOf(err)
}

func wrap(p string, err error) error {
	code := format.CodeOf(err)
	if code == "" {
		code = CodeFetch
	}
	return &Error{Path: p, Code: code, Err: err}
}

func inconsistent(p, msg string, args ...any) error {
	return &Error{Path: p, Code: CodeInconsistent, Err: fmt.Errorf(msg, args...)}
}

// Engine reads one generation. It is not safe for concurrent use.
type Engine struct {
	fetcher  Fetcher
	head     format.Head
	manifest *format.Manifest
	cache    map[string]format.Record
}

var errNotImplemented = errors.New("search: not implemented")

// Open reads and verifies head.json and its manifest.
func Open(ctx context.Context, f Fetcher) (*Engine, error) { return nil, errNotImplemented }

// Cached reports whether the object with digest has been decoded.
func (e *Engine) Cached(digest string) bool { return false }

// Result is one matching document.
type Result struct {
	DocID     uint32
	URL       string
	Score     float64
	Positions []uint32
}

// Search runs query under the analysis profile.
func (e *Engine) Search(ctx context.Context, query, profile string) ([]Result, error) {
	return nil, errNotImplemented
}

// Fragment loads a result's fragment.
func (e *Engine) Fragment(ctx context.Context, r Result) (*format.Fragment, error) {
	return nil, errNotImplemented
}

// Verify checks that every file reachable from the head exists.
func Verify(ctx context.Context, f Fetcher) ([]string, error) { return nil, errNotImplemented }

// MapFetcher serves files from memory and records each request.
type MapFetcher struct {
	Files    map[string][]byte
	Requests []string
}

// Fetch implements Fetcher.
func (m *MapFetcher) Fetch(_ context.Context, p string) ([]byte, error) {
	m.Requests = append(m.Requests, p)
	b, ok := m.Files[path.Clean(p)]
	if !ok {
		return nil, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	return b, nil
}

// Fetched reports how many times p was requested.
func (m *MapFetcher) Fetched(p string) int {
	n := 0
	for _, r := range m.Requests {
		if r == p {
			n++
		}
	}
	return n
}
