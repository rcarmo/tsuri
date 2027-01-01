package web

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"strings"

	"github.com/rcarmo/tsuri/format"
	"github.com/rcarmo/tsuri/search"
)

// Fetcher is a search.Fetcher over HTTP GET of Base plus the path
// (TSURI-001.11). A nil Client uses http.DefaultClient. It lives here,
// not in package search, so the query path does not depend on net/http.
type Fetcher struct {
	Base   string
	Client *http.Client
}

var _ search.Fetcher = Fetcher{}

// NewHTTPFetcher returns a fetcher for base. A nil client uses http.DefaultClient.
func NewHTTPFetcher(base string, client *http.Client) Fetcher {
	return Fetcher{Base: base, Client: client}
}

// Fetch implements search.Fetcher. A 404 maps to fs.ErrNotExist; any other
// status other than 200 fails.
func (h Fetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	if limit < 0 || limit == math.MaxInt64 {
		return nil, &format.Error{Code: format.CodeSize, Message: "invalid fetch bound"}
	}
	if !fs.ValidPath(p) || strings.ContainsAny(p, "?#\\") {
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
		data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > limit {
			return nil, &format.Error{Code: format.CodeSize, Message: "response exceeds fetch bound"}
		}
		return data, nil
	case http.StatusNotFound:
		return nil, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	default:
		return nil, fmt.Errorf("%s: HTTP status %d", p, resp.StatusCode)
	}
}
