//go:build js && wasm

// Command core is the browser client's search core, built with TinyGo
// into core.wasm (TSURI-012.5). It runs in a worker; worker.js supplies
// tsuriFetch and calls the functions on globalThis.tsuriCore. Every
// function returns a Promise of a JSON string, or rejects with
// {code, message}.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"syscall/js"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
)

// excerptWindow matches the CLI's excerpt window in words.
const excerptWindow = 30

type fetcher struct {
	head []byte // the bootstrap's head, served for the first read
}

func (f *fetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	if p == "head.json" && f.head != nil {
		b := f.head
		f.head = nil
		if int64(len(b)) > limit {
			return nil, &format.Error{Code: format.CodeSize, Msg: fmt.Sprintf("%d bytes, limit %d", len(b), limit)}
		}
		return b, nil
	}
	v, err := await(js.Global().Call("tsuriFetch", p, float64(limit)))
	if err != nil {
		return nil, err
	}
	b := make([]byte, v.Get("length").Int())
	js.CopyBytesToGo(b, v)
	return b, nil
}

// jsError is a rejection from JavaScript.
type jsError struct{ code, msg string }

func (e *jsError) Error() string { return e.code + ": " + e.msg }

func await(p js.Value) (js.Value, error) {
	type outcome struct {
		v  js.Value
		ok bool
	}
	ch := make(chan outcome, 1)
	then := js.FuncOf(func(_ js.Value, a []js.Value) any { ch <- outcome{a[0], true}; return nil })
	catch := js.FuncOf(func(_ js.Value, a []js.Value) any { ch <- outcome{a[0], false}; return nil })
	defer then.Release()
	defer catch.Release()
	p.Call("then", then, catch)
	o := <-ch
	if o.ok {
		return o.v, nil
	}
	code, msg := "fetch_failed", o.v.String()
	if o.v.Type() == js.TypeObject {
		if c := o.v.Get("code"); c.Type() == js.TypeString {
			code = c.String()
		}
		if m := o.v.Get("message"); m.Type() == js.TypeString {
			msg = m.String()
		}
	}
	if code == "not_found" {
		return js.Value{}, fmt.Errorf("%s: %w", msg, fs.ErrNotExist)
	}
	if code == string(format.CodeSize) {
		return js.Value{}, &format.Error{Code: format.CodeSize, Msg: msg}
	}
	return js.Value{}, &jsError{code, msg}
}

func errorCode(err error) string {
	var se *search.Error
	var fe *format.Error
	var je *jsError
	switch {
	case errors.As(err, &se) && se.Code != "":
		return string(se.Code)
	case errors.As(err, &fe):
		return string(fe.Code)
	case errors.As(err, &je):
		return je.code
	case errors.Is(err, fs.ErrNotExist):
		return "not_found"
	}
	return "failed"
}

// promise runs fn in a goroutine and settles a Promise with its JSON.
func promise(fn func() (any, error)) js.Value {
	executor := js.FuncOf(func(_ js.Value, pa []js.Value) any {
		resolve, reject := pa[0], pa[1]
		go func() {
			v, err := fn()
			var b []byte
			if err == nil {
				b, err = json.Marshal(v)
			}
			if err != nil {
				e := js.Global().Get("Object").New()
				e.Set("code", errorCode(err))
				e.Set("message", err.Error())
				reject.Invoke(e)
				return
			}
			resolve.Invoke(string(b))
		}()
		return nil
	})
	// Promise construction invokes the executor synchronously. The goroutine
	// retains resolve/reject values, not the Go callback registration.
	defer executor.Release()
	return js.Global().Get("Promise").New(executor)
}

type core struct {
	engine *search.Engine
	// searches holds each result set until the entry releases it, which it
	// does once the page can no longer reach the set's data() handles.
	searches map[int][]search.Result
	next     int
}

type hit struct {
	ID    int     `json:"id"`
	DocID uint32  `json:"doc"`
	URL   string  `json:"url"`
	Score float64 `json:"score"`
}

type subHit struct {
	ID         string         `json:"id"`
	Title      string         `json:"title"`
	URL        string         `json:"url"`
	Excerpt    string         `json:"excerpt"`
	Highlights []search.Range `json:"highlights"`
}

type data struct {
	URL        string         `json:"url"`
	Title      string         `json:"title"`
	Excerpt    string         `json:"excerpt"`
	Highlights []search.Range `json:"highlights"`
	SubResults []subHit       `json:"subResults"`
}

type searchOptions struct {
	Profile string          `json:"profile"`
	Filters []search.Filter `json:"filters"`
	Sort    *search.Sort    `json:"sort"`
	Facets  bool            `json:"facets"`
}

func (c *core) profiles() []string {
	out := []string{}
	if c.engine != nil {
		for _, l := range c.engine.Manifest().Languages {
			out = append(out, l.Profile)
		}
	}
	return out
}

func (c *core) open(head string) (any, error) {
	e, err := search.Open(context.Background(), &fetcher{head: []byte(head)})
	if err != nil {
		return nil, err
	}
	c.engine = e
	return c.profiles(), nil
}

func (c *core) search(text, opts string) (any, error) {
	if c.engine == nil {
		return nil, errors.New("the core is not open")
	}
	var o searchOptions
	if opts != "" {
		if err := json.Unmarshal([]byte(opts), &o); err != nil {
			return nil, &format.Error{Code: format.CodeInvalid, Msg: "search options: " + err.Error()}
		}
	}
	req := search.Request{Text: text, Profile: o.Profile, Filters: o.Filters, Facets: o.Facets}
	if o.Sort != nil {
		req.Sort = o.Sort
	}
	resp, err := c.engine.Query(context.Background(), req)
	if err != nil {
		return nil, err
	}
	c.next++
	id := c.next
	c.searches[id] = resp.Results
	hits := make([]hit, len(resp.Results))
	for i, r := range resp.Results {
		hits[i] = hit{ID: i, DocID: r.DocID, URL: r.URL, Score: r.Score}
	}
	facets := resp.Facets
	if facets == nil {
		facets = map[string]map[string]int{}
	}
	return map[string]any{"search": id, "total": len(hits), "results": hits, "facets": facets}, nil
}

// release forgets a result set; its data() handles then fail.
func (c *core) release(sid int) { delete(c.searches, sid) }

func (c *core) data(sid, i int) (any, error) {
	rs, ok := c.searches[sid]
	if !ok || i < 0 || i >= len(rs) {
		return nil, &format.Error{Code: format.CodeInvalid, Msg: "the result set is no longer held; search again"}
	}
	r := rs[i]
	f, err := c.engine.Fragment(context.Background(), r)
	if err != nil {
		return nil, err
	}
	x := search.MakeExcerpt(f, r.Positions, excerptWindow)
	d := data{URL: r.URL, Title: f.Title, Excerpt: x.Text, Highlights: nonNil(x.UTF16), SubResults: []subHit{}}
	for _, s := range search.SubResults(f, r.Positions, excerptWindow) {
		d.SubResults = append(d.SubResults, subHit{ID: s.ID, Title: s.Title, URL: s.URL, Excerpt: s.Excerpt.Text, Highlights: nonNil(s.Excerpt.UTF16)})
	}
	return d, nil
}

func nonNil(r []search.Range) []search.Range {
	if r == nil {
		return []search.Range{}
	}
	return r
}

func main() {
	c := &core{searches: map[int][]search.Result{}}
	api := js.Global().Get("Object").New()
	api.Set("open", js.FuncOf(func(_ js.Value, a []js.Value) any {
		head := a[0].String()
		return promise(func() (any, error) { return c.open(head) })
	}))
	api.Set("search", js.FuncOf(func(_ js.Value, a []js.Value) any {
		text, opts := a[0].String(), a[1].String()
		return promise(func() (any, error) { return c.search(text, opts) })
	}))
	api.Set("data", js.FuncOf(func(_ js.Value, a []js.Value) any {
		sid, i := a[0].Int(), a[1].Int()
		return promise(func() (any, error) { return c.data(sid, i) })
	}))
	api.Set("release", js.FuncOf(func(_ js.Value, a []js.Value) any {
		c.release(a[0].Int())
		return nil
	}))
	api.Set("profiles", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		return promise(func() (any, error) { return c.profiles(), nil })
	}))
	api.Set("analyseDocument", js.FuncOf(func(_ js.Value, a []js.Value) any {
		in := a[0].String()
		return promise(func() (any, error) {
			var e analysis.Extraction
			if err := json.Unmarshal([]byte(in), &e); err != nil {
				return nil, &format.Error{Code: format.CodeInvalid, Msg: "extraction: " + err.Error()}
			}
			return analysis.AnalyseDocument(e), nil
		})
	}))
	api.Set("analyseQuery", js.FuncOf(func(_ js.Value, a []js.Value) any {
		text, profile := a[0].String(), a[1].String()
		return promise(func() (any, error) { return analysis.AnalyseQuery(text, profile), nil })
	}))
	js.Global().Set("tsuriCore", api)
	select {}
}
