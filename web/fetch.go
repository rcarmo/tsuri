package web

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"strings"

	"gitea.local/rcarmo/tsuri/search"
)

// Fetcher is a search.Fetcher over HTTP GET of Base plus the path
// (TSURI-001.11). A nil Client uses http.DefaultClient. It lives here,
// not in package search, so the query path does not depend on net/http.
type Fetcher struct {
	Base   string
	Client *http.Client
}

// Fetch implements search.Fetcher. A 404 maps to fs.ErrNotExist; any other
// status other than 200 fails.
func (h Fetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	if !fs.ValidPath(p) {
		return nil, fmt.Errorf("invalid path %q", p)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(h.Base, "/")+"/"+p, nil)
	if err != nil {
		return nil, err
	}
	c := h.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return search.ReadLimited(resp.Body, limit)
	case http.StatusNotFound:
		return nil, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	default:
		return nil, fmt.Errorf("%s: HTTP status %d", p, resp.StatusCode)
	}
}
