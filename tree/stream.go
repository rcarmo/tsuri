package tree

import (
	"context"
	"runtime"
	"sort"
	"sync"

	"gitea.local/rcarmo/tsuri/format"
)

// ReusePolicy enables skipping leaf assembly and compression when a cut leaf
// contains zero dirty keys and matches an existing parent descriptor on disk.
type ReusePolicy struct {
	ParentEntries []format.Entry
	DirtyRange    func(low, high format.Key) bool
	ObjectExists  func(format.Descriptor) bool
}

func (r *ReusePolicy) match(low, high format.Key, count uint32) (format.Entry, bool) {
	if r == nil || len(r.ParentEntries) == 0 {
		return format.Entry{}, false
	}
	if r.DirtyRange != nil && r.DirtyRange(low, high) {
		return format.Entry{}, false
	}
	i := sort.Search(len(r.ParentEntries), func(i int) bool {
		return format.Compare(r.ParentEntries[i].Low, low) >= 0
	})
	if i >= len(r.ParentEntries) {
		return format.Entry{}, false
	}
	e := r.ParentEntries[i]
	if e.Count != count || format.Compare(e.Low, low) != 0 || format.Compare(e.High, high) != 0 {
		return format.Entry{}, false
	}
	if r.ObjectExists != nil && !r.ObjectExists(e.Child) {
		return format.Entry{}, false
	}
	return e, true
}

// LazyItem carries key and canonical byte size for chunking while deferring
// row materialisation until a leaf is known to be dirty.
type LazyItem struct {
	Key         format.Key
	Dirty       bool
	Size        uint32
	SkipEntry   *format.Entry
	Materialise func() (Item, error)
}

// BuildStream emits a collection through sink without retaining its objects.
func BuildStream(ctx context.Context, c Collection, next func() (Item, bool, error), sink func(Object) error) (format.Root, error) {
	if next == nil {
		return format.Root{}, fail(format.CodeInvalid, "missing stream source or sink")
	}
	return BuildLazyStream(ctx, c, nil, func() (LazyItem, bool, error) {
		item, ok, err := next()
		if err != nil || !ok {
			return LazyItem{}, ok, err
		}
		if err := c.checkItem(item); err != nil {
			return LazyItem{}, false, err
		}
		sz := item.EncodedSize()
		if sz == 0 {
			return LazyItem{}, false, fail(format.CodeInvalid, "invalid item size")
		}
		return LazyItem{
			Key:  item.key,
			Size: sz,
			Materialise: func() (Item, error) {
				return item, nil
			},
		}, true, nil
	}, sink)
}

type leafJob struct {
	seq   int
	reuse *format.Entry
	items []Item
}

type leafDone struct {
	seq    int
	entry  format.Entry
	object *Object
	err    error
}

// BuildLazyStream builds a collection from ordered LazyItems, reusing clean
// parent leaf descriptors when reuse matches and encoding dirty leaves across
// bounded workers in deterministic order.
func BuildLazyStream(ctx context.Context, c Collection, reuse *ReusePolicy, next func() (LazyItem, bool, error), sink func(Object) error) (format.Root, error) {
	if next == nil {
		return format.Root{}, fail(format.CodeInvalid, "missing stream source or sink")
	}
	return BuildSplicedStream(ctx, c, reuse, func(bool) (LazyItem, bool, error) {
		return next()
	}, sink)
}

// BuildSplicedStream passes atBoundary == true to next whenever the leaf buffer
// is empty, allowing next to return a clean parent SkipEntry without decoding it.
func BuildSplicedStream(ctx context.Context, c Collection, reuse *ReusePolicy, next func(atBoundary bool) (LazyItem, bool, error), sink func(Object) error) (format.Root, error) {
	if err := ctx.Err(); err != nil {
		return format.Root{}, err
	}
	if err := c.validate(); err != nil {
		return format.Root{}, err
	}
	if next == nil || sink == nil {
		return format.Root{}, fail(format.CodeInvalid, "missing stream source or sink")
	}
	bounds, err := Parameters(c.Role, 0)
	if err != nil {
		return format.Root{}, err
	}

	workers := min(max(runtime.GOMAXPROCS(0), 1), 4)
	if c.Role == format.RolePostings {
		workers = 1
	}
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan leafJob, workers)
	results := make(chan leafDone, workers*2)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if job.reuse != nil {
					results <- leafDone{seq: job.seq, entry: *job.reuse}
					continue
				}
				if e := subCtx.Err(); e != nil {
					results <- leafDone{seq: job.seq, err: e}
					continue
				}
				record, e := c.leaf(job.items)
				if e != nil {
					results <- leafDone{seq: job.seq, err: e}
					continue
				}
				stored, descriptor, e := format.Encode(record)
				if e != nil {
					results <- leafDone{seq: job.seq, err: e}
					continue
				}
				entry, e := rowSummary(job.items, descriptor)
				if e != nil {
					results <- leafDone{seq: job.seq, err: e}
					continue
				}
				obj := Object{Descriptor: descriptor, Stored: stored}
				results <- leafDone{seq: job.seq, entry: entry, object: &obj}
			}
		}()
	}

	var entries []format.Entry
	var sinkErr error
	pending := map[int]leafDone{}
	expect := 0
	handleRes := func(res leafDone) error {
		if sinkErr != nil {
			return sinkErr
		}
		if res.err != nil {
			sinkErr = res.err
			cancel()
			return sinkErr
		}
		pending[res.seq] = res
		for {
			cur, ok := pending[expect]
			if !ok {
				break
			}
			delete(pending, expect)
			expect++
			if cur.object != nil {
				if cur.object.Descriptor.Kind == c.Role.LeafKind() {
					if observe := workObserver(ctx).Chunk; observe != nil {
						observe(c.Role, cur.object.Descriptor)
					}
				}
				if e := sink(*cur.object); e != nil {
					sinkErr = e
					cancel()
					return sinkErr
				}
			}
			entries = append(entries, cur.entry)
		}
		return nil
	}
	inFlight := 0
	sendJob := func(job leafJob) error {
		for inFlight >= workers {
			select {
			case <-subCtx.Done():
				return subCtx.Err()
			case res := <-results:
				inFlight--
				if e := handleRes(res); e != nil {
					return e
				}
			}
		}
		select {
		case <-subCtx.Done():
			return subCtx.Err()
		case jobs <- job:
			inFlight++
			if workers == 1 {
				res := <-results
				inFlight--
				return handleRes(res)
			}
			return nil
		}
	}

	var leaf []LazyItem
	var size uint64
	var previous Point
	seq := 0

	submitLeaf := func() error {
		low, high := leaf[0].Key, leaf[len(leaf)-1].Key
		hasDirty := false
		for _, li := range leaf {
			if li.Dirty {
				hasDirty = true
				break
			}
		}
		mySeq := seq
		seq++
		if !hasDirty {
			if entry, ok := reuse.match(low, high, uint32(len(leaf))); ok {
				eCopy := entry
				clear(leaf)
				leaf = leaf[:0]
				size = 0
				return sendJob(leafJob{seq: mySeq, reuse: &eCopy})
			}
		}
		items := make([]Item, len(leaf))
		for i, li := range leaf {
			item, e := li.Materialise()
			if e != nil {
				return e
			}
			if e := c.checkItem(item); e != nil {
				return e
			}
			items[i] = item
		}
		clear(leaf)
		leaf = leaf[:0]
		size = 0
		return sendJob(leafJob{seq: mySeq, items: items})
	}

	havePrevious := false
	var streamErr error
	for {
		if e := subCtx.Err(); e != nil {
			streamErr = e
			break
		}
		li, ok, e := next(len(leaf) == 0)
		if e != nil {
			streamErr = e
			break
		}
		if !ok {
			break
		}
		if li.SkipEntry != nil {
			if len(leaf) != 0 {
				streamErr = fail(format.CodeInvalid, "cannot splice entry mid-leaf")
				break
			}
			if havePrevious {
				cmp := format.Compare(previous.Key, li.SkipEntry.Low)
				if cmp == 0 {
					streamErr = fail(format.CodeDuplicate, "duplicate tree key")
					break
				}
				if cmp > 0 {
					streamErr = fail(format.CodeOrder, "unordered tree keys")
					break
				}
			}
			previous = Point{Key: li.SkipEntry.High, Size: 1}
			havePrevious = true
			eCopy := *li.SkipEntry
			mySeq := seq
			seq++
			if e := sendJob(leafJob{seq: mySeq, reuse: &eCopy}); e != nil {
				streamErr = e
				break
			}
			continue
		}
		if li.Size == 0 {
			streamErr = fail(format.CodeInvalid, "invalid item size")
			break
		}
		h, e := Hash(c.Role, 0, li.Key)
		if e != nil {
			streamErr = e
			break
		}
		point := Point{Key: li.Key, Size: li.Size}
		if havePrevious {
			cmp := format.Compare(previous.Key, point.Key)
			if cmp == 0 {
				streamErr = fail(format.CodeDuplicate, "duplicate tree key")
				break
			}
			if cmp > 0 {
				streamErr = fail(format.CodeOrder, "unordered tree keys")
				break
			}
		}
		if len(leaf) != 0 && size+uint64(point.Size) > uint64(bounds.Max) {
			if e := submitLeaf(); e != nil {
				streamErr = e
				break
			}
		}
		leaf = append(leaf, li)
		size += uint64(point.Size)
		previous = point
		havePrevious = true
		if probabilisticCut(bounds, size, point.Size, h) {
			if e := submitLeaf(); e != nil {
				streamErr = e
				break
			}
		}
	}
	if streamErr == nil && len(leaf) != 0 {
		streamErr = submitLeaf()
	}
	close(jobs)
	go func() {
		wg.Wait()
		close(results)
	}()
	for res := range results {
		_ = handleRes(res)
	}

	if streamErr != nil && (sinkErr == nil || streamErr != context.Canceled) {
		return format.Root{}, streamErr
	}
	if sinkErr != nil {
		return format.Root{}, sinkErr
	}
	if e := ctx.Err(); e != nil {
		return format.Root{}, e
	}
	b := builder{ctx: ctx, collection: c, sink: func(object Object) error {
		if e := sink(object); e != nil {
			return e
		}
		return ctx.Err()
	}}
	root, err := b.finish(1, entries)
	if err != nil {
		return format.Root{}, err
	}
	if e := ctx.Err(); e != nil {
		return format.Root{}, e
	}
	return root, nil
}
