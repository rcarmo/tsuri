package index

import "context"

// PostingObserver reports newly assembled posting rows. Callbacks run
// synchronously and must be safe if the context is shared across goroutines.
type PostingObserver func(profile string, field uint8, id uint32)
type postingObserverKey struct{}

func ObservePostings(ctx context.Context, observer PostingObserver) context.Context {
	return context.WithValue(ctx, postingObserverKey{}, observer)
}
func observePosting(ctx context.Context, profile string, field uint8, id uint32) {
	if observer, _ := ctx.Value(postingObserverKey{}).(PostingObserver); observer != nil {
		observer(profile, field, id)
	}
}
