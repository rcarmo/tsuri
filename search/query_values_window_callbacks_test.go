package search

import (
	"context"
	"errors"
	"testing"
)

type windowContext struct {
	context.Context
	cursor *queryCursor
	close  bool
	called bool
}

func (ctx *windowContext) Err() error {
	if ctx.cursor.phase == 5 && ctx.cursor.valuesWindow != nil && !ctx.called {
		ctx.called = true
		if ctx.close {
			ctx.cursor.close()
			return nil
		}
		return context.Canceled
	}
	return nil
}

func TestQueryWindowCallbackCleanup(t *testing.T) {
	for _, close := range []bool{false, true} {
		f := &MapFetcher{Files: fieldGeneration(t)}
		e, err := Open(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		c := newQueryCursor(e, Request{Profile: "en", Filters: []Filter{{Field: "tag", Any: []string{"fish", "river"}}}}, false)
		ctx := &windowContext{Context: context.Background(), cursor: c, close: close}
		resp, err := c.run(ctx)
		if !ctx.called || err == nil || len(resp.Results) != 0 || c.valuesWindow != nil || e.request != nil || e.pending != nil || len(e.cache) != 0 {
			t.Fatalf("close=%v called=%v response=%+v error=%v", close, ctx.called, resp, err)
		}
		if close && CodeOf(err) != CodeInconsistent || !close && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}
