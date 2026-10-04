package search

import (
	"context"
	"errors"
	"net/http"
)

// HTTPFetcher fetches public files over HTTP GET of Base plus the path
// (TSURI-001.11).
type HTTPFetcher struct {
	Base   string
	Client *http.Client
}

// Fetch implements Fetcher.
func (h HTTPFetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	return nil, errors.New("not implemented")
}
