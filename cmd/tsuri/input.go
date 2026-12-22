package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
)

// maxPage is the largest page a site scan reads (TSURI-001.3).
const maxPage = 16 << 20

// resolve returns the absolute path of p with symbolic links resolved in
// its longest existing prefix.
func resolve(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rest := []string{}
	cur := abs
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(append([]string{r}, rest...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		// A dangling link would resolve somewhere else once its target is
		// created.
		if _, lerr := os.Lstat(cur); lerr == nil {
			return "", fmt.Errorf("%s is a dangling symbolic link", cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
		cur = parent
	}
}

func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// disjoint resolves the named directories and requires that none equals
// or contains another (TSURI-001.2). It returns the resolved paths in
// order.
func disjoint(named ...[2]string) ([]string, error) {
	out := make([]string, len(named))
	for i, n := range named {
		r, err := resolve(n[1])
		if err != nil {
			return nil, fail(codeUnsafePath, "%s directory %s: %v", n[0], n[1], err)
		}
		out[i] = r
	}
	for i := range out {
		for j := range out {
			if i != j && within(out[i], out[j]) {
				return nil, fail(codeUnsafePath, "the %s directory %s contains or equals the %s directory %s", named[i][0], named[i][1], named[j][0], named[j][1])
			}
		}
	}
	return out, nil
}

// scanSite reads every page under root as an upsert (TSURI-001.3,
// TSURI-001.4). Any read error fails the whole scan.
func scanSite(root string) ([]build.Change, map[string]bool, error) {
	var changes []build.Change
	seen := map[string]bool{}
	err := walkSite(context.Background(), root, func(change build.Change) error {
		seen[change.Upsert.SourceKey] = true
		changes = append(changes, change)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return changes, seen, nil
}

// walkSite emits one extracted page at a time; it never seals a partial scan.
func walkSite(ctx context.Context, root string, emit func(build.Change) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return fail(codeIncompleteInput, "site root: %v", err)
	}
	if !info.IsDir() {
		return fail(codeUnsafePath, "site root %s is not a directory", root)
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			return fail(codeIncompleteInput, "scanning %s: %v", p, err)
		}
		if p == root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		switch t := d.Type(); {
		case t&fs.ModeSymlink != 0:
			return fail(codeUnsafePath, "%s is a symbolic link", p)
		case d.IsDir():
			return nil
		case !t.IsRegular():
			return fail(codeUnsafePath, "%s is not a regular file", p)
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".html" && ext != ".htm" {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return fail(codeIncompleteInput, "%s: %v", p, err)
		}
		key := filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return fail(codeIncompleteInput, "%s: %v", p, err)
		}
		b, err := readPage(p, info)
		if err != nil {
			return err
		}
		u, err := pageUpsert(key, pageURL(key), "", b)
		if err != nil {
			return err
		}
		return emit(build.Change{Upsert: u})
	})
	if err != nil {
		return err
	}
	return ctx.Err()
}

// readPage reads the regular file the scan saw at p. A file replaced
// after the scan's check, for example by a link, fails.
func readPage(p string, seen fs.FileInfo) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, fail(codeIncompleteInput, "reading %s: %v", p, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fail(codeIncompleteInput, "reading %s: %v", p, err)
	}
	if !info.Mode().IsRegular() || !os.SameFile(info, seen) {
		return nil, fail(codeUnsafePath, "%s changed during the scan", p)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxPage+1))
	if err != nil {
		return nil, fail(codeIncompleteInput, "reading %s: %v", p, err)
	}
	if len(b) > maxPage {
		return nil, fail(codeIncompleteInput, "%s is larger than %d bytes", p, maxPage)
	}
	return b, nil
}

// pageURL maps a source key to its URL (TSURI-001.4).
func pageURL(key string) string {
	base := path.Base(key)
	if base == "index.html" || base == "index.htm" {
		dir := path.Dir(key)
		if dir == "." {
			return "/"
		}
		return (&url.URL{Path: "/" + dir + "/"}).EscapedPath()
	}
	return (&url.URL{Path: "/" + key}).EscapedPath()
}

// pageUpsert extracts a page. An empty title falls back to the title
// metadata field, the document's title element, the first h1 anchor and
// then the URL (TSURI-001.4).
func pageUpsert(key, url, title string, doc []byte) (*build.Document, error) {
	ex, err := analysis.ExtractHTML(key, doc)
	if err != nil {
		return nil, fail(codeIncompleteInput, "extracting %s: %v", key, err)
	}
	if title == "" && ex.Fields != nil {
		title = ex.Fields.Meta["title"]
	}
	if title == "" {
		title = titleElement(doc)
	}
	if title == "" {
		for _, a := range ex.Anchors {
			if a.Element == "h1" && strings.TrimSpace(a.Text) != "" {
				title = strings.TrimSpace(a.Text)
				break
			}
		}
	}
	if title == "" {
		title = url
	}
	return &build.Document{SourceKey: key, URL: url, Title: title, Extraction: ex}, nil
}

type record struct {
	Upsert *struct {
		Key   string `json:"key"`
		URL   string `json:"url"`
		Title string `json:"title"`
		HTML  string `json:"html"`
	} `json:"upsert"`
	Remove *string `json:"remove"`
}

// readRecords reads a JSON Lines change file (TSURI-001.6).
func readRecords(p string) ([]build.Change, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, fail(codeIncompleteInput, "records: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), maxPage*2)
	var changes []build.Change
	for line := 1; sc.Scan(); line++ {
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		if err := validateRecordJSON(b); err != nil {
			return nil, fail(codeInvalidRecords, "line %d: %v", line, err)
		}
		var r record
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&r); err != nil {
			return nil, fail(codeInvalidRecords, "line %d: %v", line, err)
		}
		if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
			return nil, fail(codeInvalidRecords, "line %d: trailing data", line)
		}
		switch {
		case (r.Upsert == nil) == (r.Remove == nil):
			return nil, fail(codeInvalidRecords, "line %d: need exactly one of upsert or remove", line)
		case r.Remove != nil:
			if *r.Remove == "" {
				return nil, fail(codeInvalidRecords, "line %d: empty remove key", line)
			}
			changes = append(changes, build.Change{Remove: *r.Remove})
		default:
			u := r.Upsert
			if u.Key == "" || u.URL == "" {
				return nil, fail(codeInvalidRecords, "line %d: upsert needs a key and url", line)
			}
			up, err := pageUpsert(u.Key, u.URL, u.Title, []byte(u.HTML))
			if err != nil {
				return nil, fail(codeInvalidRecords, "line %d: %v", line, err)
			}
			changes = append(changes, build.Change{Upsert: up})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fail(codeInvalidRecords, "records: %v", err)
	}
	return changes, nil
}

// uniqueRecordObject checks property identity before typed decoding. Go's
// struct decoder otherwise accepts repeated and case-insensitive properties.
func uniqueRecordObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	opening, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if opening != json.Delim('{') {
		return nil, fmt.Errorf("expected a record object")
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name := key.(string)
		if _, exists := fields[name]; exists {
			return nil, fmt.Errorf("duplicate property %q", name)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing record data")
	}
	return fields, nil
}

func validateRecordJSON(data []byte) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("record is not UTF-8")
	}
	fields, err := uniqueRecordObject(data)
	if err != nil {
		return err
	}
	if len(fields) != 1 {
		return fmt.Errorf("need exactly one action property")
	}
	if value, exists := fields["upsert"]; exists {
		input, err := uniqueRecordObject(value)
		if err != nil {
			return err
		}
		for name, value := range input {
			switch name {
			case "key", "url", "title", "html":
			default:
				return fmt.Errorf("unknown upsert property %q", name)
			}
			if len(value) == 0 || value[0] != '"' {
				return fmt.Errorf("upsert property %q must be a string", name)
			}
		}
		return nil
	}
	if value, exists := fields["remove"]; !exists || len(value) == 0 || value[0] != '"' {
		return fmt.Errorf("remove must be the sole string action")
	}
	return nil
}

// titleElement returns the collapsed text of the first title element.
func titleElement(doc []byte) string {
	root, err := html.Parse(bytes.NewReader(doc))
	if err != nil {
		return ""
	}
	var find func(*html.Node) string
	find = func(n *html.Node) string {
		if n.Type == html.ElementNode && n.DataAtom == atom.Title {
			var b strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.TextNode {
					b.WriteString(c.Data)
				}
			}
			return strings.Join(strings.Fields(b.String()), " ")
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Body {
			return ""
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if t := find(c); t != "" {
				return t
			}
		}
		return ""
	}
	return find(root)
}

// streamPull converts a push producer into a single-item pull iterator with zero full-corpus buffering.
func streamPull(ctx context.Context, produce func(context.Context, func(build.Change) error) error) (func() (build.Change, bool, error), func()) {
	type item struct {
		change build.Change
		err    error
		done   bool
	}
	ch := make(chan item)
	subCtx, cancel := context.WithCancel(ctx)
	go func() {
		defer close(ch)
		err := produce(subCtx, func(c build.Change) error {
			select {
			case <-subCtx.Done():
				return subCtx.Err()
			case ch <- item{change: c}:
				return nil
			}
		})
		if err != nil {
			select {
			case <-subCtx.Done():
			case ch <- item{err: err}:
			}
		} else {
			select {
			case <-subCtx.Done():
			case ch <- item{done: true}:
			}
		}
	}()
	next := func() (build.Change, bool, error) {
		it, ok := <-ch
		if !ok || it.done {
			return build.Change{}, false, nil
		}
		if it.err != nil {
			return build.Change{}, false, it.err
		}
		return it.change, true, nil
	}
	stop := func() {
		cancel()
		for range ch {
		}
	}
	return next, stop
}

func walkRecords(ctx context.Context, p string, emit func(build.Change) error) error {
	f, err := os.Open(p)
	if err != nil {
		return fail(codeIncompleteInput, "records: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), maxPage*2)
	for line := 1; sc.Scan(); line++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		if err := validateRecordJSON(b); err != nil {
			return fail(codeInvalidRecords, "line %d: %v", line, err)
		}
		var r record
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&r); err != nil {
			return fail(codeInvalidRecords, "line %d: %v", line, err)
		}
		if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
			return fail(codeInvalidRecords, "line %d: trailing data", line)
		}
		switch {
		case (r.Upsert == nil) == (r.Remove == nil):
			return fail(codeInvalidRecords, "line %d: need exactly one of upsert or remove", line)
		case r.Remove != nil:
			if *r.Remove == "" {
				return fail(codeInvalidRecords, "line %d: empty remove key", line)
			}
			if err := emit(build.Change{Remove: *r.Remove}); err != nil {
				return err
			}
		default:
			u := r.Upsert
			if u.Key == "" || u.URL == "" {
				return fail(codeInvalidRecords, "line %d: upsert needs a key and url", line)
			}
			up, err := pageUpsert(u.Key, u.URL, u.Title, []byte(u.HTML))
			if err != nil {
				return fail(codeInvalidRecords, "line %d: %v", line, err)
			}
			if err := emit(build.Change{Upsert: up}); err != nil {
				return err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return fail(codeInvalidRecords, "records: %v", err)
	}
	return nil
}
