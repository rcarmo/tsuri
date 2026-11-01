//go:build bdd

package bdd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cucumber/godog"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// faultHost wraps a LocalHost with an operation log and injected faults.
type faultHost struct {
	*publish.LocalHost
	ops []string
	// failPut fails the first Put of a path that does not start with
	// "manifests/".
	failPut bool
	// swap overrides SwapHead once; nil uses the local host.
	swap func(ctx context.Context, ifTag string, body []byte) error
}

func (h *faultHost) Put(ctx context.Context, p string, b []byte, ct, cc string) error {
	if h.failPut && !strings.HasPrefix(p, "manifests/") {
		h.failPut = false
		h.ops = append(h.ops, "put-fail "+p)
		return errors.New("injected upload failure")
	}
	h.ops = append(h.ops, "put "+p)
	return h.LocalHost.Put(ctx, p, b, ct, cc)
}

func (h *faultHost) Get(ctx context.Context, p string, limit int64) ([]byte, error) {
	h.ops = append(h.ops, "get "+p)
	return h.LocalHost.Get(ctx, p, limit)
}

func (h *faultHost) SwapHead(ctx context.Context, ifTag string, body []byte) error {
	h.ops = append(h.ops, "swap "+ifTag)
	if s := h.swap; s != nil {
		h.swap = nil
		return s(ctx, ifTag, body)
	}
	return h.LocalHost.SwapHead(ctx, ifTag, body)
}

type site struct {
	store state.DirStore
	host  *faultHost
	ids   map[string]uint32
}

type publishWorld struct {
	root    string
	tmp     string
	site    *site
	plan    *build.Plan
	sink    build.MemorySink
	parent  []byte // head before the candidate
	stateB  []byte // published state bytes before an operation
	err     error
	report  *publish.Report
	receipt state.Receipt
	unrel   format.DirEntry
	// SC-008
	appCheckpoint string
	// SC-013
	outcomes []string
}

func (w *publishWorld) record(key, file string) (build.Change, error) {
	b, err := os.ReadFile(filepath.Join(w.root, "testdata", "fixtures", "incremental", file))
	if err != nil {
		return build.Change{}, err
	}
	e, err := analysis.ExtractHTML(key, b)
	if err != nil {
		return build.Change{}, err
	}
	return build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key + ".html", Title: strings.ToUpper(key), Extraction: e}}, nil
}

func (w *publishWorld) records(files ...string) ([]build.Change, error) {
	var out []build.Change
	for _, f := range files {
		c, err := w.record(strings.SplitN(strings.TrimSuffix(f, ".html"), "-", 2)[0], f)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

var smallLeaves = state.Options{LeafBytes: 1, DocsPerLeaf: 2, Fanout: 4}

// newSite publishes a.html, b.html and c.html as generation 1.
func (w *publishWorld) newSite(name string) (*site, error) {
	dir, err := os.MkdirTemp(w.tmp, name+"-")
	if err != nil {
		return nil, err
	}
	s := &site{store: state.DirStore{Dir: filepath.Join(dir, "private")}, host: &faultHost{LocalHost: &publish.LocalHost{Dir: filepath.Join(dir, "public")}}}
	if err := w.publishFiles(s, "a.html", "b.html", "c.html"); err != nil {
		return nil, err
	}
	pub, _, err := s.store.Published()
	if err != nil {
		return nil, err
	}
	s.ids = pub.IDs
	return s, nil
}

func (w *publishWorld) prepareFiles(s *site, files ...string) error {
	changes, err := w.records(files...)
	if err != nil {
		return err
	}
	w.sink = build.MemorySink{}
	w.plan, err = build.PrepareStore(context.Background(), s.store, "incremental-fixture", smallLeaves, changes, w.sink)
	return err
}

func (w *publishWorld) publishFiles(s *site, files ...string) error {
	if err := w.prepareFiles(s, files...); err != nil {
		return err
	}
	r, _, err := publish.Publish(context.Background(), s.store, s.host, w.plan, w.sink, publish.Options{})
	if err != nil {
		return err
	}
	return s.store.Commit(r)
}

func (w *publishWorld) urls(s *site, query string) ([]string, error) {
	e, err := search.Open(context.Background(), publish.Fetcher(s.host))
	if err != nil {
		return nil, err
	}
	rs, err := e.Search(context.Background(), query, "en")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rs {
		resolved, err := e.ResolveReference(context.Background(), r.Reference())
		if err != nil {
			return nil, err
		}
		out = append(out, resolved.URL)
	}
	return out, nil
}

func (w *publishWorld) expect(id string, ok bool, format string, args ...any) error {
	if !ok {
		return fmt.Errorf("%s "+format, append([]any{id}, args...)...)
	}
	return nil
}

func (w *publishWorld) headTag(s *site) string {
	_, tag, _ := s.host.ReadHead(context.Background())
	return tag
}

func (w *publishWorld) stateBytes(s *site) []byte {
	b, _ := os.ReadFile(filepath.Join(s.store.Dir, "published.json.gz"))
	return b
}

// SC-007

func (w *publishWorld) publishedFixture() (err error) {
	w.site, err = w.newSite("sc007")
	return err
}

func (w *publishWorld) docContains(doc, word, not string) error {
	in, err := w.urls(w.site, word)
	if err != nil {
		return err
	}
	out, err := w.urls(w.site, not)
	if err != nil {
		return err
	}
	u := "/" + doc + ".html"
	return w.expect("A-SC007-001", slices.Contains(in, u) && !slices.Contains(out, u), "precondition: %s in %q=%v, %q=%v", u, word, in, not, out)
}

func (w *publishWorld) unrelatedSegment(doc string) error {
	pub, _, err := w.site.store.Published()
	if err != nil {
		return err
	}
	id := w.site.ids[doc]
	for _, a := range []string{"a.html", "a-v2.html"} {
		c, err := w.record(doc, a)
		if err != nil {
			return err
		}
		for _, t := range analysis.AnalyseDocument(c.Upsert.Extraction).Terms {
			if t.Key == "kingfish" || t.Key == "kingfisher" {
				return fmt.Errorf("fixture %s mentions the unrelated term", a)
			}
		}
	}
	for _, e := range pub.Postings["en"] {
		if e.Low == e.High && strings.HasPrefix(e.Low, "kingfish") {
			b, err := w.site.host.Get(context.Background(), e.Descriptor().Path(), int64(e.StoredSize))
			if err != nil {
				return err
			}
			r, err := format.DecodeRecord(e.Descriptor(), b)
			if err != nil {
				return err
			}
			var inspect func(format.Record) error
			var load func(format.Descriptor) error
			load = func(d format.Descriptor) error {
				bytes, err := w.site.host.Get(context.Background(), d.Path(), int64(d.StoredSize))
				if err != nil {
					return err
				}
				child, err := format.DecodeRecord(d, bytes)
				if err != nil {
					return err
				}
				return inspect(child)
			}
			inspect = func(record format.Record) error {
				switch v := record.(type) {
				case *format.PostingsRoot:
					return load(v.Blocks.Descriptor())
				case *format.Directory:
					for _, entry := range v.Entries {
						if err := load(entry.Descriptor()); err != nil {
							return err
						}
					}
				case *format.PostingsLeaf:
					for _, term := range v.Terms {
						var doc uint32
						for _, posting := range term.Docs {
							doc += posting.DocDelta
							if doc == id {
								return errors.New("unrelated segment references document a")
							}
						}
					}
				default:
					return errors.New("unexpected unrelated postings record")
				}
				return nil
			}
			if err := inspect(r); err != nil {
				return err
			}
			w.unrel = e
			return nil
		}
	}
	return errors.New("no unrelated kingfisher segment")
}

func (w *publishWorld) replaceDoc(doc, _, _ string) error { return nil }

func (w *publishWorld) prepareAndPublish() error {
	w.site.host.ops = nil
	return w.publishFiles(w.site, "a-v2.html", "b.html", "c.html")
}

func (w *publishWorld) absent(doc, query string) error {
	got, err := w.urls(w.site, query)
	if err != nil {
		return err
	}
	return w.expect("A-SC007-002", !slices.Contains(got, "/"+doc+".html"), "%q gives %v", query, got)
}

func (w *publishWorld) present(doc, query string) error {
	got, err := w.urls(w.site, query)
	if err != nil {
		return err
	}
	return w.expect("A-SC007-003", slices.Contains(got, "/"+doc+".html"), "%q gives %v", query, got)
}

func (w *publishWorld) idsUnchanged() error {
	pub, _, err := w.site.store.Published()
	if err != nil {
		return err
	}
	for k, id := range w.site.ids {
		if pub.IDs[k] != id {
			return w.expect("A-SC007-004", false, "%s moved from %d to %d", k, id, pub.IDs[k])
		}
	}
	return w.expect("A-SC007-004", len(pub.IDs) == len(w.site.ids), "IDs %v", pub.IDs)
}

func (w *publishWorld) unrelatedReused() error {
	path := w.unrel.Descriptor().Path()
	pub, _, err := w.site.store.Published()
	if err != nil {
		return err
	}
	_, live := pub.Inventory[path]
	uploaded := false
	for _, u := range w.plan.Uploads {
		uploaded = uploaded || u.Path == path
	}
	written := slices.Contains(w.site.host.ops, "put "+path)
	observed := slices.Contains(w.site.host.ops, "put "+w.plan.Manifest.Path)
	return w.expect("A-SC007-005", live && !uploaded && !written && observed && slices.Contains(w.plan.Reused, path), "%s live=%v uploaded=%v written=%v publication-observed=%v", path, live, uploaded, written, observed)
}

func (w *publishWorld) onlyChangedAnalysed() error {
	c := w.plan.Counters
	return w.expect("A-SC007-006", c.DocumentsAnalysed == 1 && c.DocumentsSkipped == 2, "counters %+v", c)
}

// SC-008

func (w *publishWorld) publishedCheckpoint() (err error) {
	if w.site, err = w.newSite("sc008"); err != nil {
		return err
	}
	w.parent, _, err = w.site.host.ReadHead(context.Background())
	if err != nil {
		return err
	}
	w.stateB, err = os.ReadFile(filepath.Join(w.site.store.Dir, "published.json.gz"))
	if err != nil {
		return err
	}
	w.appCheckpoint = filepath.Join(filepath.Dir(w.site.store.Dir), "consumer-checkpoint")
	return os.WriteFile(w.appCheckpoint, []byte("r1"), 0600)
}

func (w *publishWorld) presentationChange() error {
	a, err := w.record("b", "b.html")
	if err != nil {
		return err
	}
	b, err := w.record("b", "b-presentation.html")
	if err != nil {
		return err
	}
	if build.Fingerprint(*a.Upsert) != build.Fingerprint(*b.Upsert) {
		return errors.New("fixture b-presentation.html changes searchable content")
	}
	return nil
}

func (w *publishWorld) prepareSame() error {
	return w.prepareFiles(w.site, "a.html", "b-presentation.html", "c.html")
}

func (w *publishWorld) nothingPlanned() error {
	return w.expect("A-SC008-001", w.plan.Unchanged && len(w.plan.Uploads) == 0 && len(w.sink) == 0, "unchanged=%v uploads=%d staged=%d", w.plan.Unchanged, len(w.plan.Uploads), len(w.sink))
}

func (w *publishWorld) manifestUnchanged() error {
	pub, _, err := w.site.store.Published()
	if err != nil {
		return err
	}
	_, _, perr := publish.Publish(context.Background(), w.site.store, w.site.host, w.plan, w.sink, publish.Options{})
	head, _, err := w.site.host.ReadHead(context.Background())
	if err != nil {
		return err
	}
	ok := w.plan.Manifest == pub.Manifest && bytes.Equal(head, w.parent) && publish.CodeOf(perr) == publish.CodeInvalidPlan
	return w.expect("A-SC008-002", ok, "manifest %s vs %s, publish error %v", w.plan.Manifest.Digest, pub.Manifest.Digest, perr)
}

func (w *publishWorld) appAdvances() error {
	advance := func(verify func() error) error {
		if err := verify(); err != nil {
			return err
		}
		return os.WriteFile(w.appCheckpoint, []byte("r2"), 0600)
	}
	verificationFailure := errors.New("injected consumer verification failure")
	err := advance(func() error { return verificationFailure })
	before, readErr := os.ReadFile(w.appCheckpoint)
	if !errors.Is(err, verificationFailure) || readErr != nil || string(before) != "r1" {
		return fmt.Errorf("A-SC008-003 failed verification advanced checkpoint: %q, %v, %v", before, err, readErr)
	}
	if err := advance(func() error {
		paths, err := search.Verify(context.Background(), publish.Fetcher(w.site.host))
		if err != nil {
			return err
		}
		head, _, err := w.site.host.ReadHead(context.Background())
		if err != nil {
			return err
		}
		if len(paths) == 0 || !bytes.Equal(head, w.parent) {
			return errors.New("consumer did not verify the retained generation")
		}
		return nil
	}); err != nil {
		return err
	}
	after, err := os.ReadFile(w.appCheckpoint)
	if err != nil {
		return err
	}
	j, err := w.site.store.Journal()
	if err != nil {
		return err
	}
	currentState, err := os.ReadFile(filepath.Join(w.site.store.Dir, "published.json.gz"))
	if err != nil {
		return err
	}
	ok := string(after) == "r2" && j == nil && bytes.Equal(currentState, w.stateB) && w.site.store.CheckNotBlocked() == nil
	return w.expect("A-SC008-003", ok, "checkpoint %q, journal %v or private state changed", after, j)
}

// SC-012

func (w *publishWorld) preparedCandidate() (err error) {
	if w.site, err = w.newSite("sc012"); err != nil {
		return err
	}
	w.parent, _, _ = w.site.host.ReadHead(context.Background())
	return w.prepareFiles(w.site, "a-v2.html", "b.html", "c.html")
}

func (w *publishWorld) uploadFails() error {
	w.site.host.failPut = true
	w.site.host.ops = nil
	_, _, w.err = publish.Publish(context.Background(), w.site.store, w.site.host, w.plan, w.sink, publish.Options{})
	return nil
}

func (w *publishWorld) notAnnounced() error {
	_, statErr := os.Stat(filepath.Join(w.site.host.Dir, filepath.FromSlash(w.plan.Manifest.Path)))
	head, _, _ := w.site.host.ReadHead(context.Background())
	ok := publish.CodeOf(w.err) == publish.CodeUpload && os.IsNotExist(statErr) && bytes.Equal(head, w.parent)
	return w.expect("A-SC012-001", ok, "error %v, manifest stat %v, head changed %v", w.err, statErr, !bytes.Equal(head, w.parent))
}

func (w *publishWorld) parentReadable() error {
	got, err := w.urls(w.site, "obsolete")
	return w.expect("A-SC012-002", err == nil && slices.Equal(got, []string{"/a.html"}), "parent search gives %v, %v", got, err)
}

func (w *publishWorld) notPromoted() error {
	pub, _, err := w.site.store.Published()
	if err != nil {
		return err
	}
	j, _ := w.site.store.Journal()
	ok := pub.Manifest == w.plan.Parent && j != nil && !j.Blocking() && w.site.store.CheckNotBlocked() == nil
	return w.expect("A-SC012-003", ok, "published %s, journal %+v", pub.Manifest.Digest, j)
}

func (w *publishWorld) retrySucceeds() (err error) {
	w.site.host.ops = nil
	w.receipt, w.report, err = publish.Publish(context.Background(), w.site.store, w.site.host, w.plan, w.sink, publish.Options{})
	if err != nil {
		return err
	}
	return w.site.store.Commit(w.receipt)
}

func (w *publishWorld) opIndex(prefix string) int {
	return slices.IndexFunc(w.site.host.ops, func(o string) bool { return strings.HasPrefix(o, prefix) })
}

func (w *publishWorld) depsBeforeManifest() error {
	manifest := w.opIndex("put " + w.plan.Manifest.Path)
	for _, u := range w.plan.Uploads[:len(w.plan.Uploads)-1] {
		put := slices.Index(w.site.host.ops, "put "+u.Path)
		get := slices.Index(w.site.host.ops, "get "+u.Path)
		if put < 0 || get < put || get > manifest {
			return w.expect("A-SC012-004", false, "%s put %d get %d manifest %d", u.Path, put, get, manifest)
		}
	}
	return w.expect("A-SC012-004", manifest > 0, "manifest put %d", manifest)
}

func (w *publishWorld) switchAfterManifest() error {
	manifestGet := slices.Index(w.site.host.ops, "get "+w.plan.Manifest.Path)
	swap := w.opIndex("swap ")
	ok := manifestGet > w.opIndex("put "+w.plan.Manifest.Path) && swap > manifestGet &&
		w.site.host.ops[swap] == "swap "+publish.Tag(w.parent) && w.receipt.Verified
	return w.expect("A-SC012-005", ok, "ops %v", w.site.host.ops)
}

// SC-013

func (w *publishWorld) uncertainCandidate() error { return nil }

// uncertain publishes a-v2 against a fresh site whose first head swap
// behaves as mode describes and returns the result.
func (w *publishWorld) uncertain(mode string) (*site, error, error) {
	s, err := w.newSite("sc013-" + mode)
	if err != nil {
		return nil, nil, err
	}
	if err := w.prepareFiles(s, "a-v2.html", "b.html", "c.html"); err != nil {
		return nil, nil, err
	}
	s.host.ops = nil
	lost := errors.New("connection reset after the request was sent")
	switch mode {
	case "applied":
		s.host.swap = func(ctx context.Context, tag string, b []byte) error {
			if err := s.host.LocalHost.SwapHead(ctx, tag, b); err != nil {
				return err
			}
			return lost
		}
	case "dropped":
		s.host.swap = func(context.Context, string, []byte) error { return lost }
	case "foreign":
		s.host.swap = func(ctx context.Context, tag string, _ []byte) error {
			if err := s.host.LocalHost.SwapHead(ctx, tag, []byte(`{"foreign":true}`)); err != nil {
				return err
			}
			return lost
		}
	}
	w.receipt, w.report, err = publish.Publish(context.Background(), s.store, s.host, w.plan, w.sink, publish.Options{})
	return s, err, nil
}

func (w *publishWorld) readBack() error { return nil }

func (w *publishWorld) candidateMatch() error {
	s, perr, err := w.uncertain("applied")
	if err != nil {
		return err
	}
	ok := perr == nil && w.receipt.Verified && w.report.Retries == 0 && w.headTag(s) == publish.Tag(w.plan.Head) && s.store.Commit(w.receipt) == nil
	return w.expect("A-SC013-001", ok, "error %v, receipt %+v", perr, w.receipt)
}

func (w *publishWorld) parentRetry() error {
	s, perr, err := w.uncertain("dropped")
	if err != nil {
		return err
	}
	var guards []string
	for _, o := range s.host.ops {
		if strings.HasPrefix(o, "swap ") {
			guards = append(guards, strings.TrimPrefix(o, "swap "))
		}
	}
	parentTag := publish.Tag(w.plan.ParentHead)
	ok := perr == nil && w.receipt.Verified && w.report.Retries == 1 && slices.Equal(guards, []string{parentTag, parentTag}) && w.headTag(s) == publish.Tag(w.plan.Head)
	return w.expect("A-SC013-002", ok, "error %v, retries %d, guard tags %v", perr, w.report.Retries, guards)
}

func (w *publishWorld) otherStops() error {
	s, perr, err := w.uncertain("foreign")
	if err != nil {
		return err
	}
	head, _, _ := s.host.ReadHead(context.Background())
	j, _ := s.store.Journal()
	_, blocked := build.PrepareStore(context.Background(), s.store, "incremental-fixture", smallLeaves, nil, build.MemorySink{})
	ok := publish.CodeOf(perr) == publish.CodeConflict && string(head) == `{"foreign":true}` &&
		j != nil && j.Phase == state.PhaseConflict && state.CodeOf(blocked) == state.CodeBlocked
	return w.expect("A-SC013-003", ok, "error %v, head %q, journal %+v, prepare %v", perr, head, j, blocked)
}

func (w *publishWorld) receiptsCannotPromote() error {
	s, err := w.newSite("sc013-receipt")
	if err != nil {
		return err
	}
	if err := w.prepareFiles(s, "a-v2.html", "b.html", "c.html"); err != nil {
		return err
	}
	dry, _, err := publish.Publish(context.Background(), s.store, s.host, w.plan, w.sink, publish.Options{DryRun: true})
	if err != nil {
		return err
	}
	if err := s.store.SaveCandidate(w.plan.Candidate); err != nil {
		return err
	}
	before := w.stateBytes(s)
	unverified := dry
	unverified.DryRun = false
	e1, e2 := s.store.Commit(dry), s.store.Commit(unverified)
	ok := dry.DryRun && state.CodeOf(e1) == state.CodeInvalidReceipt && state.CodeOf(e2) == state.CodeInvalidReceipt && bytes.Equal(before, w.stateBytes(s))
	return w.expect("A-SC013-004", ok, "dry-run %v, unverified %v", e1, e2)
}

// SC-018

func (w *publishWorld) headSwitched() (err error) {
	if w.site, err = w.newSite("sc018"); err != nil {
		return err
	}
	w.parent, _, _ = w.site.host.ReadHead(context.Background())
	return w.prepareFiles(w.site, "a-v2.html", "b.html", "c.html")
}

var errSmoke = errors.New("smoke: expected result missing")

func (w *publishWorld) smokeFails() error {
	w.receipt, w.report, w.err = publish.Publish(context.Background(), w.site.store, w.site.host, w.plan, w.sink,
		publish.Options{Smoke: func(context.Context, *search.Engine) error { return errSmoke }})
	return nil
}

func (w *publishWorld) journalRecords() error {
	j, err := (state.DirStore{Dir: w.site.store.Dir}).Journal()
	if err != nil {
		return err
	}
	ok := publish.CodeOf(w.err) == publish.CodeVerify && errors.Is(w.err, errSmoke) && j != nil &&
		j.Phase == state.PhaseHeadVisible && j.Candidate == w.plan.Manifest && j.Parent == w.plan.Parent &&
		j.CandTag == publish.Tag(w.plan.Head) && j.ParentTag == publish.Tag(w.parent) && w.headTag(w.site) == j.CandTag
	return w.expect("A-SC018-001", ok, "error %v, journal %+v", w.err, j)
}

func (w *publishWorld) publicationBlocked() error {
	_, perr := build.PrepareStore(context.Background(), w.site.store, "incremental-fixture", smallLeaves, nil, build.MemorySink{})
	_, _, uerr := publish.Publish(context.Background(), w.site.store, w.site.host, w.plan, w.sink, publish.Options{})
	ok := state.CodeOf(perr) == state.CodeBlocked && publish.CodeOf(uerr) == publish.CodeBlocked
	return w.expect("A-SC018-002", ok, "prepare %v, publish %v", perr, uerr)
}

func (w *publishWorld) privateRecoverable() error {
	cand, err := w.site.store.Candidate()
	if err != nil {
		return w.expect("A-SC018-003", false, "candidate: %v", err)
	}
	pub, _, err := w.site.store.Published()
	if err != nil {
		return err
	}
	var private []string
	err = filepath.WalkDir(w.site.host.Dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(w.site.host.Dir, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel != "head.json" && !strings.HasPrefix(rel, "objects/") && !strings.HasPrefix(rel, "fragments/") && !strings.HasPrefix(rel, "manifests/") {
				private = append(private, rel)
			}
		}
		return nil
	})
	if err != nil {
		return w.expect("A-SC018-003", false, "public tree walk: %v", err)
	}
	rel, err := filepath.Rel(w.site.host.Dir, w.site.store.Dir)
	if err != nil {
		return err
	}
	ok := cand.Manifest == w.plan.Manifest && pub.Manifest == w.plan.Parent && len(private) == 0 && strings.HasPrefix(rel, "..")
	return w.expect("A-SC018-003", ok, "candidate %s, published %s, public extras %v", cand.Manifest.Digest, pub.Manifest.Digest, private)
}

func (w *publishWorld) recoverySucceeds() (err error) {
	w.receipt, w.report, err = publish.Recover(context.Background(), w.site.store, w.site.host, publish.Options{})
	return err
}

func (w *publishWorld) promoted() error {
	err := w.site.store.Commit(w.receipt)
	pub, _, _ := w.site.store.Published()
	j, _ := w.site.store.Journal()
	ok := err == nil && pub != nil && pub.Manifest == w.plan.Manifest && j == nil && w.site.store.CheckNotBlocked() == nil
	return w.expect("A-SC018-004", ok, "commit %v, journal %+v", err, j)
}

func (w *publishWorld) rollbackAlternative() error {
	s, err := w.newSite("sc018-rollback")
	if err != nil {
		return err
	}
	parent, _, _ := s.host.ReadHead(context.Background())
	if err := w.prepareFiles(s, "a-v2.html", "b.html", "c.html"); err != nil {
		return err
	}
	fail := publish.Options{Smoke: func(context.Context, *search.Engine) error { return errSmoke }}
	if _, _, err := publish.Publish(context.Background(), s.store, s.host, w.plan, w.sink, fail); err == nil {
		return errors.New("smoke failure did not fail")
	}
	s.host.ops = nil
	rerr := publish.Rollback(context.Background(), s.store, s.host)
	head, _, _ := s.host.ReadHead(context.Background())
	j, _ := s.store.Journal()
	onlyHead := !slices.ContainsFunc(s.host.ops, func(o string) bool { return strings.HasPrefix(o, "put ") })
	ok := rerr == nil && bytes.Equal(head, parent) && j == nil && onlyHead

	// A rollback after another publisher moved the head is refused.
	s2, err := w.newSite("sc018-rollback-conflict")
	if err != nil {
		return err
	}
	if err := w.prepareFiles(s2, "a-v2.html", "b.html", "c.html"); err != nil {
		return err
	}
	if _, _, err := publish.Publish(context.Background(), s2.store, s2.host, w.plan, w.sink, fail); err == nil {
		return errors.New("smoke failure did not fail")
	}
	if err := s2.host.LocalHost.SwapHead(context.Background(), publish.Tag(w.plan.Head), []byte(`{"newer":true}`)); err != nil {
		return err
	}
	cerr := publish.Rollback(context.Background(), s2.store, s2.host)
	head2, _, _ := s2.host.ReadHead(context.Background())
	ok = ok && publish.CodeOf(cerr) == publish.CodeConflict && string(head2) == `{"newer":true}`
	return w.expect("A-SC018-005", ok, "rollback %v, ops %v; conflicting rollback %v head %q", rerr, s.host.ops, cerr, head2)
}

func initializePublishSteps(ctx *godog.ScenarioContext, root string) {
	w := &publishWorld{root: root}
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		dir, err := os.MkdirTemp("", "tsuri-publish-")
		w.tmp = dir
		return c, err
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, err error) (context.Context, error) {
		if w.tmp != "" {
			os.RemoveAll(w.tmp)
		}
		return c, nil
	})
	ctx.Step(`^a published fixture with stable document IDs and persisted lexical partitions$`, w.publishedFixture)
	ctx.Step(`^document "([^"]*)" contains "([^"]*)" but not "([^"]*)"$`, w.docContains)
	ctx.Step(`^an unrelated segment is not referenced by any old or new occurrence of document "([^"]*)"$`, w.unrelatedSegment)
	ctx.Step(`^I replace document "([^"]*)" so it contains "([^"]*)" but not "([^"]*)"$`, w.replaceDoc)
	ctx.Step(`^I prepare and publish the updated generation$`, w.prepareAndPublish)
	ctx.Step(`^document "([^"]*)" is absent from a search for "([^"]*)"$`, w.absent)
	ctx.Step(`^document "([^"]*)" is present in a search for "([^"]*)"$`, w.present)
	ctx.Step(`^existing document IDs are unchanged$`, w.idsUnchanged)
	ctx.Step(`^the unrelated segment retains its object key and is not uploaded$`, w.unrelatedReused)
	ctx.Step(`^the work report shows that only changed search records were analysed$`, w.onlyChangedAnalysed)

	ctx.Step(`^a successfully published generation and its private checkpoint$`, w.publishedCheckpoint)
	ctx.Step(`^a new source revision changes only presentation outside searchable content$`, w.presentationChange)
	ctx.Step(`^I prepare the same search records using the same profiles$`, w.prepareSame)
	ctx.Step(`^no search object or head write is planned$`, w.nothingPlanned)
	ctx.Step(`^the search manifest remains unchanged$`, w.manifestUnchanged)
	ctx.Step(`^a hosting application's verified source revision can advance separately$`, w.appAdvances)

	ctx.Step(`^a prepared candidate and an expected published parent head$`, w.preparedCandidate)
	ctx.Step(`^an immutable dependency upload fails$`, w.uploadFails)
	ctx.Step(`^neither the candidate manifest nor head is announced as published$`, w.notAnnounced)
	ctx.Step(`^the parent remains readable$`, w.parentReadable)
	ctx.Step(`^the candidate private checkpoint is not promoted$`, w.notPromoted)
	ctx.Step(`^I retry the same validated plan successfully$`, w.retrySucceeds)
	ctx.Step(`^dependencies are verified before the manifest is published$`, w.depsBeforeManifest)
	ctx.Step(`^the head is conditionally switched only after manifest verification$`, w.switchAfterManifest)

	ctx.Step(`^a verified candidate whose conditional head write returned an uncertain network result$`, w.uncertainCandidate)
	ctx.Step(`^I read back the current head$`, w.readBack)
	ctx.Step(`^an exact candidate match permits verification to continue$`, w.candidateMatch)
	ctx.Step(`^an unchanged parent permits the guarded write to be retried$`, w.parentRetry)
	ctx.Step(`^any other generation stops publication without unconditional overwrite$`, w.otherStops)
	ctx.Step(`^a dry-run or unverified receipt cannot promote private state$`, w.receiptsCannotPromote)

	ctx.Step(`^immutable candidate objects and a manifest were verified and the head was switched$`, w.headSwitched)
	ctx.Step(`^a subsequent smoke test fails$`, w.smokeFails)
	ctx.Step(`^a durable private journal records the visible candidate and retained parent$`, w.journalRecords)
	ctx.Step(`^subsequent publication is blocked rather than built from an assumed parent head$`, w.publicationBlocked)
	ctx.Step(`^the candidate's private state and receipts remain recoverable outside the public output$`, w.privateRecoverable)
	ctx.Step(`^verification-only recovery succeeds for the same visible candidate$`, w.recoverySucceeds)
	ctx.Step(`^its private checkpoint can be promoted$`, w.promoted)
	ctx.Step(`^a conditional rollback alternative must reconcile site state separately$`, w.rollbackAlternative)
}
