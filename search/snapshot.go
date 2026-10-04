package search

import (
	"context"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// CodeStaleResult reports a result of a generation the reader no longer
// pins (TSURI-008.7).
const CodeStaleResult format.Code = "stale_result"

// Options configures a reader.
type Options struct {
	// SnapshotLifetime is how long a pinned generation is used before the
	// head is read again; zero never expires.
	SnapshotLifetime time.Duration
	// Now returns the current time; nil uses the system clock.
	Now func() time.Time
}

// OpenWith opens the generation the head names with options.
func OpenWith(ctx context.Context, f Fetcher, opt Options) (*Engine, error) {
	return Open(ctx, f)
}
