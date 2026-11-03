package publishdriver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

type observingHost struct {
	*publish.LocalHost
	ops []string
}

func (h *observingHost) Put(c context.Context, p string, b []byte) error {
	h.ops = append(h.ops, "put "+p)
	return h.LocalHost.Put(c, p, b)
}
func (h *observingHost) Read(c context.Context, p string, n uint32) ([]byte, error) {
	h.ops = append(h.ops, "read "+p)
	return h.LocalHost.Read(c, p, n)
}
func (h *observingHost) Head(c context.Context) (publish.HeadState, error) {
	h.ops = append(h.ops, "head")
	return h.LocalHost.Head(c)
}
func (h *observingHost) SwapHead(c context.Context, t string, b []byte) error {
	h.ops = append(h.ops, "swap")
	return h.LocalHost.SwapHead(c, t, b)
}

type hostFetcher struct{ h *observingHost }

func (f hostFetcher) Fetch(c context.Context, p string, n int64) ([]byte, error) {
	if n < 0 || n > int64(^uint32(0)) {
		return nil, fmt.Errorf("invalid fetch bound")
	}
	return f.h.Read(c, p, uint32(n))
}
func filesAt(dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	e := filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular fixture path")
		}
		rel, e := filepath.Rel(dir, p)
		if e != nil {
			return e
		}
		out[filepath.ToSlash(rel)], e = os.ReadFile(p)
		return e
	})
	return out, e
}
func closure(s *state.Store, manifest format.Descriptor, roots ...state.Root) (map[format.Digest]format.Descriptor, error) {
	type item struct {
		d       format.Descriptor
		private bool
	}
	queue := []item{}
	if manifest.Digest != "" {
		queue = append(queue, item{manifest, false})
	}
	for _, r := range roots {
		for _, x := range r.Entries {
			queue = append(queue, item{x.Child, true})
		}
	}
	out := map[format.Digest]format.Descriptor{}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		if _, ok := out[x.d.Digest]; ok {
			continue
		}
		out[x.d.Digest] = x.d
		b, e := s.Fetch(context.Background(), x.d)
		if e != nil {
			return nil, e
		}
		r, e := format.DecodeRecord(b, x.d, format.Context{Private: x.private})
		if e != nil {
			return nil, e
		}
		if x.private {
			if n, ok := r.(*format.Node); ok {
				for _, entry := range n.Entries {
					queue = append(queue, item{entry.Child, true})
				}
			}
		} else {
			refs, e := index.PublicReferences(r)
			if e != nil {
				return nil, e
			}
			for _, d := range refs {
				queue = append(queue, item{d, false})
			}
		}
	}
	return out, nil
}
func identifiers(s *state.Store) (map[string]uint32, error) {
	p, e := s.Root(context.Background())
	if e != nil {
		return nil, e
	}
	if p == nil {
		return nil, fmt.Errorf("missing committed pointer")
	}
	objects, e := closure(s, format.Descriptor{}, p.Pointer.Keys)
	if e != nil {
		return nil, e
	}
	ids := map[string]uint32{}
	for _, d := range objects {
		b, e := s.Fetch(context.Background(), d)
		if e != nil {
			return nil, e
		}
		r, e := format.DecodeRecord(b, d, format.Context{Private: true})
		if e != nil {
			return nil, e
		}
		if leaf, ok := r.(*format.KeyLeaf); ok {
			for _, row := range leaf.Rows {
				ids[row.SourceKey] = row.DocID
			}
		}
	}
	return ids, nil
}
func termRoute(s *state.Store, r format.Root, key string) (format.Descriptor, error) {
	entries := r.Entries
	for len(entries) > 0 {
		var d format.Descriptor
		for _, x := range entries {
			if x.Low.Text <= key && key <= x.High.Text {
				d = x.Child
				break
			}
		}
		if d.Digest == "" {
			return d, fmt.Errorf("missing body route")
		}
		b, e := s.Fetch(context.Background(), d)
		if e != nil {
			return d, e
		}
		rec, e := format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return d, e
		}
		if n, ok := rec.(*format.Node); ok {
			entries = n.Entries
			continue
		}
		return d, nil
	}
	return format.Descriptor{}, fmt.Errorf("empty body route")
}
func resultURLs(h *observingHost, text string) ([]string, error) {
	e, err := search.Open(context.Background(), hostFetcher{h})
	if err != nil {
		return nil, err
	}
	r, err := e.Query(context.Background(), search.Request{Text: text, Profile: "en"})
	if err != nil {
		return nil, err
	}
	urls := []string{}
	for _, hit := range r.Results {
		resolved, _, err := e.Data(context.Background(), hit.Reference())
		if err != nil {
			return nil, err
		}
		urls = append(urls, resolved.URL)
	}
	slices.Sort(urls)
	return urls, nil
}

type observation struct {
	beforeOld, beforeNew, afterOld, afterNew               []string
	idsBefore, idsAfter                                    map[string]uint32
	leafCount                                              int
	unrelated                                              format.Descriptor
	unrelatedBefore, unrelatedAfter                        []byte
	reachable, uploads, ops                                []string
	manifest                                               string
	analysed                                               uint64
	writtenBytes, pointerBytes, writtenObjects             uint64
	submitted, unchangedFingerprints                       int
	unchanged                                              bool
	public, private, released, client                      int
	sourceSame, hostSame                                   bool
	receipt                                                bool
	publishError                                           error
	checkpointFailed, checkpointAdvanced, verifiedRetained bool
}

func checkBefore(o observation) error {
	if !slices.Contains(o.beforeOld, "/a.html") || slices.Contains(o.beforeNew, "/a.html") {
		return fmt.Errorf("A-SC007-001 initial search content differs")
	}
	return nil
}
func checkAbsent(o observation) error {
	if slices.Contains(o.afterOld, "/a.html") {
		return fmt.Errorf("A-SC007-002 obsolete term still matches a")
	}
	return nil
}
func checkPresent(o observation) error {
	if !slices.Contains(o.afterNew, "/a.html") {
		return fmt.Errorf("A-SC007-003 replacement term does not match a")
	}
	return nil
}
func checkIDs(o observation) error {
	if len(o.idsBefore) != 3 || !reflect.DeepEqual(o.idsBefore, o.idsAfter) {
		return fmt.Errorf("A-SC007-004 durable live identifiers changed")
	}
	return nil
}
func checkReuse(o observation) error {
	p := o.unrelated.Path()
	if o.leafCount < 3 || o.unrelated.Digest == "" || len(o.unrelatedBefore) == 0 || !bytes.Equal(o.unrelatedBefore, o.unrelatedAfter) || !slices.Contains(o.reachable, p) || slices.Contains(o.uploads, p) || slices.Contains(o.ops, "put "+p) || !slices.Contains(o.ops, "put "+o.manifest) {
		return fmt.Errorf("A-SC007-005 unrelated routed leaf was rewritten, absent or publication was unobserved")
	}
	return nil
}
func checkWork(o observation) error {
	if o.analysed != 1 || o.submitted != 3 || o.unchangedFingerprints != 2 {
		return fmt.Errorf("A-SC007-006 one edited and two identical fingerprints were not observed")
	}
	return nil
}
func checkNoOpPlan(o observation) error {
	if !o.unchanged || o.public+o.private+o.released+o.client != 0 || o.writtenBytes != 0 || o.pointerBytes != 0 || o.writtenObjects != 0 || !o.sourceSame || !o.hostSame {
		return fmt.Errorf("A-SC008-001 unchanged preparation wrote state or supplied a delta")
	}
	return nil
}
func checkNoOpPublish(o observation) error {
	if o.publishError != nil || o.receipt || len(o.ops) != 0 || !o.sourceSame || !o.hostSame || !o.unchanged {
		return fmt.Errorf("A-SC008-002 unchanged publication performed work or returned a receipt")
	}
	return nil
}
func checkCheckpoint(o observation) error {
	if !o.checkpointFailed || !o.checkpointAdvanced || !o.verifiedRetained || !o.sourceSame || !o.hostSame {
		return fmt.Errorf("A-SC008-003 application checkpoint was not independently verification-gated")
	}
	return nil
}

type world struct {
	repo, tmp, privatePath      string
	store                       *state.Store
	host                        *observingHost
	plan                        *build.Plan
	parent                      *state.Snapshot
	beforePrivate, beforePublic map[string][]byte
	changes                     []build.Change
	state                       observation
	checkpoint                  string
}

func (w *world) close() error {
	var e error
	if w.host != nil {
		e = w.host.Close()
	}
	if w.tmp != "" {
		e = errors.Join(e, os.RemoveAll(w.tmp))
	}
	return e
}
func (w *world) record(key, file string, padding bool) (build.Change, error) {
	b, e := os.ReadFile(filepath.Join(w.repo, "testdata/fixtures/incremental", file))
	if e != nil {
		return build.Change{}, e
	}
	if padding {
		var words strings.Builder
		for i := 0; i < 4096; i++ {
			words.WriteString(" kingzz")
			n := i
			for j := 0; j < 4; j++ {
				words.WriteByte(byte('a' + n%26))
				n /= 26
			}
			words.WriteByte('q')
		}
		next := bytes.Replace(b, []byte("</body>"), []byte("<p>"+words.String()+"</p></body>"), 1)
		if bytes.Equal(next, b) {
			return build.Change{}, fmt.Errorf("unchanged routing padding was not inserted")
		}
		b = next
	}
	ex, e := analysis.ExtractHTML(key, b)
	if e != nil {
		return build.Change{}, e
	}
	return build.Change{Upsert: &build.Document{SourceKey: key, URL: "/" + key + ".html", Title: strings.ToUpper(key), Extraction: ex}}, nil
}
func (w *world) initial(padding bool) error {
	base := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(base) {
		return fmt.Errorf("absolute TSURI_SCRATCH_DIR required")
	}
	var e error
	w.tmp, e = os.MkdirTemp(base, "publication-")
	if e != nil {
		return e
	}
	w.privatePath = filepath.Join(w.tmp, "private")
	w.store, e = state.Open(w.privatePath, filepath.Join(w.tmp, "public"))
	if e != nil {
		return e
	}
	h, e := publish.NewLocalHost(context.Background(), w.store.OutputDir(), publish.LocalHostOptions{})
	if e != nil {
		return e
	}
	w.host = &observingHost{LocalHost: h}
	for _, key := range []string{"a", "b", "c"} {
		ch, e := w.record(key, key+".html", padding && key == "b")
		if e != nil {
			return e
		}
		w.changes = append(w.changes, ch)
	}
	w.plan, e = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: w.changes}, build.Options{Lineage: "publication-fixture"})
	if e != nil {
		return e
	}
	if e = w.publish(); e != nil {
		return e
	}
	w.parent, e = w.store.Root(context.Background())
	if e != nil {
		return e
	}
	w.state.idsBefore, e = identifiers(w.store)
	return e
}
func (w *world) publish() error {
	c := context.Background()
	r, e := publish.Publish(c, w.store, w.host, w.plan, publish.Options{Verify: publish.VerifyCandidate})
	if e != nil {
		return e
	}
	if r == nil || !r.Verified || r.DryRun {
		return fmt.Errorf("publication lacks verified non-dry receipt")
	}
	if e = w.store.WithLock(c, func(tx *state.Locked) error { return tx.Commit(*r) }); e != nil {
		return e
	}
	p, e := w.store.Root(c)
	if e != nil {
		return e
	}
	if p == nil || p.Pointer.Manifest != w.plan.Pointer.Manifest {
		return fmt.Errorf("publication pointer mismatch")
	}
	b, e := w.host.Read(c, "head.json", format.MaxHeadSize)
	if e != nil {
		return e
	}
	if !bytes.Equal(b, w.plan.Head) {
		return fmt.Errorf("publication head mismatch")
	}
	_, e = search.Verify(c, hostFetcher{w.host})
	return e
}
func (w *world) publishedFixture() error { return w.initial(true) }
func (w *world) docContains(doc, word, not string) error {
	if doc != "a" || word != "obsolete" || not != "replacement" {
		return fmt.Errorf("unexpected incremental precondition")
	}
	var e error
	w.state.beforeOld, e = resultURLs(w.host, word)
	if e != nil {
		return e
	}
	w.state.beforeNew, e = resultURLs(w.host, not)
	if e != nil {
		return e
	}
	return checkBefore(w.state)
}
func (w *world) unrelated() error {
	b, e := w.store.Fetch(context.Background(), w.parent.Pointer.Manifest)
	if e != nil {
		return e
	}
	r, e := format.DecodeRecord(b, w.parent.Pointer.Manifest, format.Context{})
	if e != nil {
		return e
	}
	var body format.Root
	for _, p := range r.(*format.Manifest).Profiles {
		if p.Name == "en" {
			for _, f := range p.Fields {
				if f.Name == "body" {
					body = f.Terms
				}
			}
		}
	}
	objects, e := closure(w.store, format.Descriptor{}, state.Root(body))
	if e != nil {
		return e
	}
	for _, d := range objects {
		if d.Kind != format.KindTermLeaf {
			continue
		}
		w.state.leafCount++
		b, e := w.store.Fetch(context.Background(), d)
		if e != nil {
			return e
		}
		r, e := format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return e
		}
		leaf := r.(*format.TermLeaf)
		owned := len(leaf.Terms) > 1
		for _, t := range leaf.Terms {
			owned = owned && strings.HasPrefix(t.Key, "kingzz") && !t.Body.Chunked && len(t.Body.Postings) == 1 && t.Body.Postings[0].DocDelta == w.state.idsBefore["b"]
		}
		if owned && (w.state.unrelated.Digest == "" || d.Path() < w.state.unrelated.Path()) {
			route, e := termRoute(w.store, body, leaf.Terms[0].Key)
			if e != nil {
				return e
			}
			if route != d {
				return fmt.Errorf("unrelated descriptor route differs")
			}
			w.state.unrelated = d
			w.state.unrelatedBefore = slices.Clone(b)
		}
	}
	if w.state.leafCount < 3 || w.state.unrelated.Digest == "" {
		return fmt.Errorf("routing fixture has no independent unchanged leaf")
	}
	for _, file := range []string{"a.html", "a-v2.html"} {
		ch, e := w.record("a", file, false)
		if e != nil {
			return e
		}
		for _, t := range ch.Upsert.Extraction.Tokens {
			if strings.HasPrefix(t.Text, "kingzz") {
				return fmt.Errorf("edited document owns unrelated routing keys")
			}
		}
	}
	return nil
}
func (w *world) replace(doc, yes, no string) error {
	if doc != "a" || yes != "replacement" || no != "obsolete" {
		return fmt.Errorf("unexpected replacement")
	}
	ch, e := w.record("a", "a-v2.html", false)
	if e != nil {
		return e
	}
	w.changes[0] = ch
	return nil
}
func (w *world) preparePublish() error {
	var e error
	for _, key := range []string{"b", "c"} {
		current := w.changes[1]
		if key == "c" {
			current = w.changes[2]
		}
		old, e := w.record(key, key+".html", key == "b")
		if e != nil {
			return e
		}
		a, e := build.Fingerprint(state.Config{}, *old.Upsert)
		if e != nil {
			return e
		}
		b, e := build.Fingerprint(state.Config{}, *current.Upsert)
		if e != nil {
			return e
		}
		if a == b {
			w.state.unchangedFingerprints++
		}
	}
	w.host.ops = nil
	w.plan, e = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: w.changes}, build.Options{})
	if e != nil {
		return e
	}
	w.state.submitted = len(w.changes)
	w.state.analysed = w.plan.Counters.DocumentsAnalysed
	for _, o := range w.plan.Public {
		w.state.uploads = append(w.state.uploads, o.Descriptor.Path())
	}
	if e = w.publish(); e != nil {
		return e
	}
	w.state.ops = slices.Clone(w.host.ops)
	w.state.manifest = w.plan.Pointer.Manifest.Path()
	w.state.idsAfter, e = identifiers(w.store)
	if e != nil {
		return e
	}
	p, e := w.store.Root(context.Background())
	if e != nil {
		return e
	}
	objects, e := closure(w.store, p.Pointer.Manifest)
	if e != nil {
		return e
	}
	for _, d := range objects {
		w.state.reachable = append(w.state.reachable, d.Path())
	}
	w.state.unrelatedAfter, e = w.store.Fetch(context.Background(), w.state.unrelated)
	return e
}
func (w *world) absent(doc, text string) error {
	if doc != "a" || text != "obsolete" {
		return fmt.Errorf("unexpected obsolete query")
	}
	var e error
	w.state.afterOld, e = resultURLs(w.host, text)
	if e != nil {
		return e
	}
	return checkAbsent(w.state)
}
func (w *world) present(doc, text string) error {
	if doc != "a" || text != "replacement" {
		return fmt.Errorf("unexpected replacement query")
	}
	var e error
	w.state.afterNew, e = resultURLs(w.host, text)
	if e != nil {
		return e
	}
	return checkPresent(w.state)
}
func (w *world) ids() error    { return checkIDs(w.state) }
func (w *world) reused() error { return checkReuse(w.state) }
func (w *world) work() error   { return checkWork(w.state) }

func (w *world) checkpointFixture() error {
	if e := w.initial(false); e != nil {
		return e
	}
	var e error
	w.beforePrivate, e = filesAt(w.privatePath)
	if e != nil {
		return e
	}
	w.beforePublic, e = filesAt(w.store.OutputDir())
	if e != nil {
		return e
	}
	w.checkpoint = filepath.Join(w.tmp, "application-checkpoint")
	return os.WriteFile(w.checkpoint, []byte("r1"), 0600)
}
func (w *world) presentation() error {
	original, e := w.record("b", "b.html", false)
	if e != nil {
		return e
	}
	changed, e := w.record("b", "b-presentation.html", false)
	if e != nil {
		return e
	}
	a, e := build.Fingerprint(state.Config{}, *original.Upsert)
	if e != nil {
		return e
	}
	b, e := build.Fingerprint(state.Config{}, *changed.Upsert)
	if e != nil {
		return e
	}
	if a != b {
		return fmt.Errorf("presentation fixture changed semantic fingerprint")
	}
	w.changes[1] = changed
	return nil
}
func (w *world) compareFiles() error {
	a, e := filesAt(w.privatePath)
	if e != nil {
		return e
	}
	b, e := filesAt(w.store.OutputDir())
	if e != nil {
		return e
	}
	w.state.sourceSame = reflect.DeepEqual(a, w.beforePrivate)
	w.state.hostSame = reflect.DeepEqual(b, w.beforePublic)
	return nil
}
func (w *world) prepareSame() error {
	var e error
	w.host.ops = nil
	w.plan, e = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: w.changes}, build.Options{})
	if e != nil {
		return e
	}
	w.state.unchanged = w.plan.Unchanged
	w.state.public = len(w.plan.Public)
	w.state.private = len(w.plan.Private)
	w.state.released = len(w.plan.Released)
	w.state.client = len(w.plan.ClientFiles)
	w.state.writtenBytes = w.plan.Counters.BytesWritten
	w.state.pointerBytes = w.plan.Counters.PointerBytesWritten
	for _, n := range w.plan.Counters.ObjectsWritten {
		w.state.writtenObjects += n
	}
	if w.plan.Pointer.Manifest != w.parent.Pointer.Manifest || !bytes.Equal(w.plan.Head, w.beforePublic["head.json"]) {
		return fmt.Errorf("A-SC008-001 unchanged plan replaced manifest/head")
	}
	return w.compareFiles()
}
func (w *world) nothing() error { return checkNoOpPlan(w.state) }
func (w *world) noOpPublish() error {
	w.host.ops = nil
	r, e := publish.Publish(context.Background(), w.store, w.host, w.plan, publish.Options{Verify: publish.VerifyCandidate})
	w.state.receipt = r != nil
	w.state.publishError = e
	w.state.ops = slices.Clone(w.host.ops)
	if e = w.compareFiles(); e != nil {
		return e
	}
	return checkNoOpPublish(w.state)
}
func (w *world) advanceCheckpoint() error {
	advance := func(verify func() error) error {
		if e := verify(); e != nil {
			return e
		}
		return os.WriteFile(w.checkpoint, []byte("r2"), 0600)
	}
	failure := errors.New("injected application verification failure")
	e := advance(func() error { return failure })
	b, readErr := os.ReadFile(w.checkpoint)
	w.state.checkpointFailed = errors.Is(e, failure) && readErr == nil && string(b) == "r1"
	if e = advance(func() error {
		paths, e := search.Verify(context.Background(), hostFetcher{w.host})
		if e != nil {
			return e
		}
		head, e := w.host.Read(context.Background(), "head.json", format.MaxHeadSize)
		if e != nil {
			return e
		}
		if len(paths) == 0 || !bytes.Equal(head, w.beforePublic["head.json"]) {
			return fmt.Errorf("retained generation was not verified")
		}
		w.state.verifiedRetained = true
		return nil
	}); e != nil {
		return e
	}
	b, e = os.ReadFile(w.checkpoint)
	if e != nil {
		return e
	}
	w.state.checkpointAdvanced = string(b) == "r2"
	if e = w.compareFiles(); e != nil {
		return e
	}
	return checkCheckpoint(w.state)
}
func Initialise(ctx *godog.ScenarioContext, repo string) {
	w := &world{repo: repo}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		*w = world{repo: repo}
		return c, nil
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) { return c, w.close() })
	ctx.Step(`^a published fixture with stable document IDs and persisted lexical partitions$`, w.publishedFixture)
	ctx.Step(`^document "([^"]*)" contains "([^"]*)" but not "([^"]*)"$`, w.docContains)
	ctx.Step(`^a routed unchanged body-term leaf among at least three leaves is owned only by document "b" and absent from both versions of "a"$`, w.unrelated)
	ctx.Step(`^I replace document "([^"]*)" so it contains "([^"]*)" but not "([^"]*)"$`, w.replace)
	ctx.Step(`^I prepare and publish the updated generation$`, w.preparePublish)
	ctx.Step(`^document "([^"]*)" is absent from a search for "([^"]*)"$`, w.absent)
	ctx.Step(`^document "([^"]*)" is present in a search for "([^"]*)"$`, w.present)
	ctx.Step(`^existing document IDs are unchanged$`, w.ids)
	ctx.Step(`^the unrelated segment retains its object key and is not uploaded$`, w.reused)
	ctx.Step(`^the work report shows that only changed search records were analysed$`, w.work)
	ctx.Step(`^a successfully published generation and its private checkpoint$`, w.checkpointFixture)
	ctx.Step(`^a new source revision changes only presentation outside searchable content$`, w.presentation)
	ctx.Step(`^I prepare the same search records using the same profiles$`, w.prepareSame)
	ctx.Step(`^no search object or head write is planned$`, w.nothing)
	ctx.Step(`^publishing the unchanged plan returns no receipt, performs no host operation and preserves the manifest$`, w.noOpPublish)
	ctx.Step(`^a hosting application's verified source revision can advance separately$`, w.advanceCheckpoint)
}
