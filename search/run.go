package search

import (
	"context"
	"sync"

	"gitea.local/rcarmo/tsuri/format"
)

// DefaultConcurrency bounds parallel Needs fetches in synchronous Go callers.
const DefaultConcurrency = 16

type fetchedNeed struct {
	raw []byte
	err error
}

func fetchBatchConcurrently(ctx context.Context, f Fetcher, concurrency int, needs []Need) []fetchedNeed {
	out := make([]fetchedNeed, len(needs))
	if len(needs) == 1 || concurrency <= 1 {
		for i, n := range needs {
			out[i].raw, out[i].err = f.Fetch(ctx, n.Path, n.Limit)
		}
		return out
	}
	workers := min(concurrency, len(needs))
	var nextIdx int
	var mu sync.Mutex
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := nextIdx
				nextIdx++
				mu.Unlock()
				if i >= len(needs) {
					return
				}
				n := needs[i]
				out[i].raw, out[i].err = f.Fetch(ctx, n.Path, n.Limit)
			}
		}()
	}
	wg.Wait()
	return out
}

// Run executes a query on an opened Engine, fetching deduplicated Needs waves concurrently.
func (e *Engine) Run(ctx context.Context, r Request) (Response, error) {
	return e.RunWithConcurrency(ctx, r, DefaultConcurrency)
}

// RunWithConcurrency executes a query with an explicit per-wave concurrency cap.
func (e *Engine) RunWithConcurrency(ctx context.Context, r Request, concurrency int) (Response, error) {
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	c := e.BeginQuery(r)
	defer c.Close()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return Response{}, err
		}
		if step.Done {
			return step.Response, nil
		}
		needs := step.Needs
		if len(needs) == 0 && step.Need != nil {
			needs = []Need{*step.Need}
		}
		fetched := fetchBatchConcurrently(ctx, e.fetcher, concurrency, needs)
		for i, n := range needs {
			if err := c.Supply(ctx, n, fetched[i].raw, fetched[i].err); err != nil {
				return Response{}, err
			}
		}
	}
}

// RunData resolves multiple ResultReferences in parallel PageLeaf and Fragment waves.
func (e *Engine) RunData(ctx context.Context, refs []ResultReference) ([]DataBatchItem, error) {
	c := e.BeginDataBatch(refs)
	defer c.Close()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return nil, err
		}
		if step.Done {
			return step.Items, nil
		}
		needs := step.Needs
		if len(needs) == 0 && step.Need != nil {
			needs = []Need{*step.Need}
		}
		fetched := fetchBatchConcurrently(ctx, e.fetcher, DefaultConcurrency, needs)
		for i, n := range needs {
			if err := c.Supply(ctx, n, fetched[i].raw, fetched[i].err); err != nil {
				return nil, err
			}
		}
	}
}

type prefetchingFetcher struct {
	inner Fetcher
	mu    sync.Mutex
	memo  map[string]fetchedNeed
}

func (p *prefetchingFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	p.mu.Lock()
	if hit, ok := p.memo[path]; ok {
		delete(p.memo, path)
		p.mu.Unlock()
		if hit.err == nil && int64(len(hit.raw)) <= limit {
			return hit.raw, nil
		}
	} else {
		p.mu.Unlock()
	}
	return p.inner.Fetch(ctx, path, limit)
}

// Run opens a public generation from f, prefetches Manifest and requested ProfileIndex
// objects in parallel when listed in head.json, and executes r with bounded concurrency.
func Run(ctx context.Context, f Fetcher, r Request) (Response, error) {
	if f == nil {
		return Response{}, failure("head.json", format.CodeInvalid, "fetcher required")
	}
	if err := validateQuery(r); err != nil {
		return Response{}, err
	}
	effProfs, _, err := effectiveProfiles(r)
	if err != nil {
		return Response{}, err
	}

	e, snap, err := BeginOpen(f, Options{})
	if err != nil {
		return Response{}, err
	}
	defer snap.Close()

	step, err := snap.Next(ctx)
	if err != nil {
		return Response{}, err
	}
	headNeed := *step.Need
	headRaw, headErr := f.Fetch(ctx, headNeed.Path, headNeed.Limit)
	if err := snap.Supply(ctx, headNeed, headRaw, headErr); err != nil {
		return Response{}, err
	}

	// Inspect decoded head: prefetch Manifest + requested ProfileIndex objects in ONE parallel wave!
	pf := &prefetchingFetcher{inner: f, memo: map[string]fetchedNeed{}}
	e.fetcher = pf
	step, err = snap.Next(ctx)
	if err != nil {
		return Response{}, err
	}
	mNeed := *step.Need
	wave := []Need{mNeed}
	if snap.head != nil && len(snap.head.Profiles) > 0 {
		wanted := map[string]bool{}
		for _, p := range effProfs {
			wanted[p] = true
		}
		for _, hp := range snap.head.Profiles {
			if wanted[hp.Name] {
				wave = append(wave, Need{Path: hp.Path, Limit: int64(hp.Size)})
			}
		}
	}
	waveRes := fetchBatchConcurrently(ctx, f, DefaultConcurrency, wave)
	for i := 1; i < len(wave); i++ {
		pf.memo[wave[i].Path] = waveRes[i]
	}
	if err := snap.Supply(ctx, mNeed, waveRes[0].raw, waveRes[0].err); err != nil {
		return Response{}, err
	}
	if _, err := snap.Next(ctx); err != nil {
		return Response{}, err
	}
	return e.Run(ctx, r)
}
