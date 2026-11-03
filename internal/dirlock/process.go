package dirlock

import (
	"context"
	"sync"
)

type lockQueue struct {
	token chan struct{}
	refs  int
}

var processLocks = struct {
	sync.Mutex
	entries map[string]*lockQueue
}{entries: map[string]*lockQueue{}}

func Process(ctx context.Context, path string) (func(), error) {
	processLocks.Lock()
	q := processLocks.entries[path]
	if q == nil {
		q = &lockQueue{token: make(chan struct{}, 1)}
		q.token <- struct{}{}
		processLocks.entries[path] = q
	}
	q.refs++
	processLocks.Unlock()
	drop := func() {
		processLocks.Lock()
		q.refs--
		if q.refs == 0 {
			delete(processLocks.entries, path)
		}
		processLocks.Unlock()
	}
	select {
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	case <-q.token:
		return func() { q.token <- struct{}{}; drop() }, nil
	}
}
