package publishdriver

import (
	"bytes"
	"context"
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

type dirFetcher string

func (dir dirFetcher) Fetch(_ context.Context, p string, limit int64) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(string(dir), filepath.FromSlash(p)))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("exceeds limit")
	}
	return raw, nil
}

func filesAt(dir string) (map[string][]byte, error) {
	out := map[string][]byte{}
	e := filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if os.IsNotExist(e) && p == dir {
			return nil
		}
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

func publicClosure(s *state.Store, manifest format.Descriptor) (map[format.Digest]format.Descriptor, error) {
	queue := []format.Descriptor{}
	if manifest.Digest != "" {
		queue = append(queue, manifest)
	}
	out := map[format.Digest]format.Descriptor{}
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		if _, ok := out[d.Digest]; ok {
			continue
		}
		out[d.Digest] = d
		b, e := s.FetchPublic(context.Background(), d)
		if e != nil {
			return nil, e
		}
		r, e := format.DecodeRecord(b, d, format.Context{})
		if e != nil {
			return nil, e
		}
		refs, e := index.PublicReferences(r)
		if e != nil {
			return nil, e
		}
		queue = append(queue, refs...)
	}
	return out, nil
}

func rootClosure(s *state.Store, root format.Root) (map[format.Digest]format.Descriptor, error) {
	out := map[format.Digest]format.Descriptor{}
	var walk func([]format.Entry) error
	walk = func(entries []format.Entry) error {
		for _, ent := range entries {
			d := ent.Child
			if _, ok := out[d.Digest]; ok {
				continue
			}
			out[d.Digest] = d
			b, e := s.FetchPublic(context.Background(), d)
			if e != nil {
				return e
			}
			r, e := format.DecodeRecord(b, d, format.Context{})
			if e != nil {
				return e
			}
			if n, ok := r.(*format.Node); ok {
				if e := walk(n.Entries); e != nil {
					return e
				}
			}
		}
		return nil
	}
	return out, walk(root.Entries)
}

func identifiers(s *state.Store) (map[string]uint32, error) {
	recs, err := s.ReadRecords(context.Background())
	if err != nil {
		return nil, err
	}
	ids := make(map[string]uint32, len(recs))
	for _, r := range recs {
		ids[r.SourceKey] = r.DocID
	}
	return ids, nil
}

func termRoute(s *state.Store, r format.Root, key string) (format.Descriptor, error) {
	key = format.TermKey(key, 0).Text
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
		b, e := s.FetchPublic(context.Background(), d)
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

func resultURLs(indexDir, text string) ([]string, error) {
	e, err := search.Open(context.Background(), dirFetcher(indexDir))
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
	plan                        *build.Plan
	parent                      *state.Snapshot
	beforePrivate, beforePublic map[string][]byte
	changes                     []build.Change
	state                       observation
	checkpoint                  string
}

func (w *world) close() error {
	if w.tmp != "" {
		return os.RemoveAll(w.tmp)
	}
	return nil
}

func (w *world) record(key, file string, padding bool) (build.Change, error) {
	b, e := os.ReadFile(filepath.Join(w.repo, "testdata/fixtures/incremental", file))
	if e != nil {
		return build.Change{}, e
	}
	if padding {
		var words strings.Builder
		for i := range 8192 {
			words.WriteString(" kingzz")
			n := i
			for range 4 {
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
	for _, key := range []string{"a", "b", "c"} {
		ch, e := w.record(key, key+".html", padding && key == "b")
		if e != nil {
			return e
		}
		w.changes = append(w.changes, ch)
	}
	w.plan, e = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: w.changes}, build.Options{IndexDir: w.store.IndexDir(), Lineage: "publication-fixture"})
	if e != nil {
		return e
	}
	if _, e = w.publish(); e != nil {
		return e
	}
	w.parent, e = w.store.Root(context.Background())
	if e != nil {
		return e
	}
	w.state.idsBefore, e = identifiers(w.store)
	return e
}

func (w *world) publish() ([]string, error) {
	c := context.Background()
	before, e := filesAt(w.store.IndexDir())
	if e != nil {
		return nil, e
	}
	r, e := publish.Publish(c, w.store, w.plan, publish.Options{})
	if e != nil {
		return nil, e
	}
	if r == nil {
		return nil, fmt.Errorf("publication returned nil receipt")
	}
	after, e := filesAt(w.store.IndexDir())
	if e != nil {
		return nil, e
	}
	var ops []string
	for rel, raw := range after {
		if rel == "head.json" {
			continue
		}
		if prev, ok := before[rel]; !ok || !bytes.Equal(prev, raw) {
			ops = append(ops, "put "+rel)
		}
	}
	slices.Sort(ops)
	_, e = search.Verify(c, dirFetcher(w.store.IndexDir()))
	return ops, e
}

func (w *world) publishedFixture() error { return w.initial(true) }

func (w *world) docContains(doc, word, not string) error {
	if doc != "a" || word != "obsolete" || not != "replacement" {
		return fmt.Errorf("unexpected incremental precondition")
	}
	var e error
	w.state.beforeOld, e = resultURLs(w.store.IndexDir(), word)
	if e != nil {
		return e
	}
	w.state.beforeNew, e = resultURLs(w.store.IndexDir(), not)
	if e != nil {
		return e
	}
	return checkBefore(w.state)
}

func (w *world) unrelated() error {
	b, e := w.store.FetchPublic(context.Background(), w.parent.Pointer.Manifest)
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
			pb, pe := w.store.FetchPublic(context.Background(), p.Index)
			if pe != nil {
				return pe
			}
			pr, pe := format.DecodeRecord(pb, p.Index, format.Context{Profile: p.Name})
			if pe != nil {
				return pe
			}
			body = pr.(*format.ProfileIndex).Terms
		}
	}
	objects, e := rootClosure(w.store, body)
	if e != nil {
		return e
	}
	for _, d := range objects {
		if d.Kind != format.KindTermLeaf {
			continue
		}
		w.state.leafCount++
		b, e := w.store.FetchPublic(context.Background(), d)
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
	w.plan, e = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: w.changes}, build.Options{IndexDir: w.store.IndexDir()})
	if e != nil {
		return e
	}
	w.state.submitted = len(w.changes)
	w.state.analysed = w.plan.Counters.DocumentsAnalysed
	// Record staged files before Publish cleans staging
	stageObjs := filepath.Join(w.store.Dir(), "staging", "objects")
	if entries, re := os.ReadDir(stageObjs); re == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				w.state.uploads = append(w.state.uploads, "objects/"+ent.Name())
			}
		}
	}
	w.state.ops, e = w.publish()
	if e != nil {
		return e
	}
	w.state.manifest = w.plan.Pointer.Manifest.Path()
	w.state.idsAfter, e = identifiers(w.store)
	if e != nil {
		return e
	}
	p, e := w.store.Root(context.Background())
	if e != nil {
		return e
	}
	objects, e := publicClosure(w.store, p.Pointer.Manifest)
	if e != nil {
		return e
	}
	for _, d := range objects {
		w.state.reachable = append(w.state.reachable, d.Path())
	}
	w.state.unrelatedAfter, e = w.store.FetchPublic(context.Background(), w.state.unrelated)
	return e
}

func (w *world) absent(doc, text string) error {
	if doc != "a" || text != "obsolete" {
		return fmt.Errorf("unexpected obsolete query")
	}
	var e error
	w.state.afterOld, e = resultURLs(w.store.IndexDir(), text)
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
	w.state.afterNew, e = resultURLs(w.store.IndexDir(), text)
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
	w.beforePublic, e = filesAt(w.store.IndexDir())
	if e != nil {
		return e
	}
	w.checkpoint = filepath.Join(w.tmp, "application-checkpoint")
	return os.WriteFile(w.checkpoint, []byte("r1"), 0o600)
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
	b, e := filesAt(w.store.IndexDir())
	if e != nil {
		return e
	}
	w.state.sourceSame = reflect.DeepEqual(a, w.beforePrivate)
	w.state.hostSame = reflect.DeepEqual(b, w.beforePublic)
	return nil
}

func (w *world) prepareSame() error {
	var e error
	w.plan, e = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: w.changes}, build.Options{IndexDir: w.store.IndexDir()})
	if e != nil {
		return e
	}
	w.state.unchanged = w.plan.Unchanged
	w.state.client = len(w.plan.ClientFiles)
	w.state.writtenBytes = w.plan.Counters.BytesWritten
	for _, n := range w.plan.Counters.ObjectsWritten {
		w.state.writtenObjects += n
	}
	return w.compareFiles()
}

func (w *world) nothing() error { return checkNoOpPlan(w.state) }

func (w *world) noOpPublish() error {
	r, e := publish.Publish(context.Background(), w.store, w.plan, publish.Options{})
	w.state.publishError = e
	w.state.receipt = r != nil
	if compareErr := w.compareFiles(); compareErr != nil {
		return compareErr
	}
	return checkNoOpPublish(w.state)
}

func (w *world) advanceCheckpoint() error {
	advance := func(verified bool) error {
		if !verified {
			return fmt.Errorf("application source check failed")
		}
		return os.WriteFile(w.checkpoint, []byte("r2"), 0o600)
	}
	if advance(false) != nil {
		b, _ := os.ReadFile(w.checkpoint)
		w.state.checkpointFailed = string(b) == "r1"
	}
	if advance(true) == nil {
		b, _ := os.ReadFile(w.checkpoint)
		w.state.checkpointAdvanced = string(b) == "r2"
	}
	_, verifyErr := search.Verify(context.Background(), dirFetcher(w.store.IndexDir()))
	w.state.verifiedRetained = verifyErr == nil
	if e := w.compareFiles(); e != nil {
		return e
	}
	return checkCheckpoint(w.state)
}

// Initialise registers SC-007 and SC-008 steps.
func Initialise(ctx *godog.ScenarioContext, repo string) {
	var w *world
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		w = &world{repo: repo}
		return c, nil
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w != nil {
			return c, w.close()
		}
		return c, nil
	})
	ctx.Step(`^a published fixture with stable document IDs and persisted lexical partitions$`, func() error { return w.publishedFixture() })
	ctx.Step(`^document "([^"]*)" contains "([^"]*)" but not "([^"]*)"$`, func(d, y, n string) error { return w.docContains(d, y, n) })
	ctx.Step(`^a routed unchanged body-term leaf among at least three leaves is owned only by document "b" and absent from both versions of "a"$`, func() error { return w.unrelated() })
	ctx.Step(`^I replace document "([^"]*)" so it contains "([^"]*)" but not "([^"]*)"$`, func(d, y, n string) error { return w.replace(d, y, n) })
	ctx.Step(`^I prepare and publish the updated generation$`, func() error { return w.preparePublish() })
	ctx.Step(`^document "([^"]*)" is absent from a search for "([^"]*)"$`, func(d, q string) error { return w.absent(d, q) })
	ctx.Step(`^document "([^"]*)" is present in a search for "([^"]*)"$`, func(d, q string) error { return w.present(d, q) })
	ctx.Step(`^existing document IDs are unchanged$`, func() error { return w.ids() })
	ctx.Step(`^the unrelated segment retains its object key and is not uploaded$`, func() error { return w.reused() })
	ctx.Step(`^the work report shows that only changed search records were analysed$`, func() error { return w.work() })
	ctx.Step(`^a successfully published generation and its private checkpoint$`, func() error { return w.checkpointFixture() })
	ctx.Step(`^a new source revision changes only presentation outside searchable content$`, func() error { return w.presentation() })
	ctx.Step(`^I prepare the same search records using the same profiles$`, func() error { return w.prepareSame() })
	ctx.Step(`^no search object or head write is planned$`, func() error { return w.nothing() })
	ctx.Step(`^publishing the unchanged plan returns no receipt, performs no host operation and preserves the manifest$`, func() error { return w.noOpPublish() })
	ctx.Step(`^a hosting application's verified source revision can advance separately$`, func() error { return w.advanceCheckpoint() })
}
