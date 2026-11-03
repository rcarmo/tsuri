//go:build bdd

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

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

// protocolHost faults only the selected operation; all other calls reach the real host.
type protocolHost struct {
	*observingHost
	failUpload bool
	swap       func(context.Context, string, []byte) error
}

func (h *protocolHost) Put(c context.Context, p string, b []byte) error {
	if h.failUpload && !strings.HasPrefix(p, "manifests/") {
		h.failUpload = false
		h.ops = append(h.ops, "put-fail "+p)
		return errors.New("injected dependency upload failure")
	}
	return h.observingHost.Put(c, p, b)
}
func (h *protocolHost) SwapHead(c context.Context, etag string, b []byte) error {
	if h.swap != nil {
		f := h.swap
		h.swap = nil
		h.ops = append(h.ops, "swap "+etag)
		return f(c, etag, b)
	}
	h.ops = append(h.ops, "swap "+etag)
	return h.LocalHost.SwapHead(c, etag, b)
}

type protocolWorld struct {
	root  string
	sites []*world
	w     *world
	h     *protocolHost
	o     protocolObservation
}

func (p *protocolWorld) prepare() error {
	w := &world{repo: p.root}
	p.sites = append(p.sites, w)
	p.w = w
	if e := w.initial(false); e != nil {
		return e
	}
	p.h = &protocolHost{observingHost: w.host}
	head, e := w.host.LocalHost.Head(context.Background())
	if e != nil {
		return e
	}
	ch, e := w.record("a", "a-v2.html", false)
	if e != nil {
		return e
	}
	w.plan, e = build.Prepare(context.Background(), w.store, build.ChangeSet{Changes: []build.Change{ch}}, build.Options{})
	if e != nil {
		return e
	}
	p.o = protocolObservation{parent: w.parent, parentHead: slices.Clone(head.Bytes), parentETag: head.ETag, candidateHead: slices.Clone(w.plan.Head), manifest: w.plan.ManifestObject.Descriptor}
	for _, obj := range w.plan.Public {
		p.o.public = append(p.o.public, obj.Descriptor)
	}
	w.host.ops = nil
	return p.observe()
}
func (p *protocolWorld) observe() error {
	c := context.Background()
	var e error
	p.o.root, e = p.w.store.Root(c)
	if e != nil {
		return e
	}
	candidate, e := p.w.store.Candidate(c)
	if e != nil {
		return e
	}
	// Commit removes candidate.json; keep the independently captured verified snapshot.
	if !p.o.committed || candidate != nil {
		p.o.candidate = candidate
	}
	p.o.journal, e = p.w.store.Journal(c)
	if e != nil {
		return e
	}
	head, e := p.h.LocalHost.Head(c)
	if e != nil {
		return e
	}
	p.o.head = slices.Clone(head.Bytes)
	p.o.ops = slices.Clone(p.h.ops)
	return nil
}
func (p *protocolWorld) check(id string) error {
	if e := p.observe(); e != nil {
		return e
	}
	return protocolCheck(id, p.o)
}
func (p *protocolWorld) run(smoke bool) {
	opts := publish.Options{Verify: publish.VerifyCandidate}
	if smoke {
		opts.Smoke = func(context.Context, publish.Candidate) error { return errProtocolSmoke }
	}
	p.o.receipt, p.o.err = publish.Publish(context.Background(), p.w.store, p.h, p.w.plan, opts)
}
func (p *protocolWorld) ready() error {
	return p.w.store.WithLock(context.Background(), func(tx *state.Locked) error { return tx.CheckReady() })
}
func (p *protocolWorld) failUpload() error { p.h.failUpload = true; p.run(false); return nil }
func (p *protocolWorld) notAnnounced() error {
	_, e := os.Stat(filepath.Join(p.w.store.OutputDir(), filepath.FromSlash(p.o.manifest.Path())))
	if e != nil && !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	p.o.manifestExists = e == nil
	return p.check("A-SC012-001")
}
func (p *protocolWorld) parentReadable() error {
	urls, e := resultURLs(p.h.observingHost, "obsolete")
	if e != nil {
		return e
	}
	o := p.o
	o.err = nil
	o.urls = urls
	return protocolCheck("A-SC012-002", o)
}
func (p *protocolWorld) notPromoted() error  { p.o.readyErr = p.ready(); return p.check("A-SC012-003") }
func (p *protocolWorld) retry() error        { p.h.ops = nil; p.run(false); return p.o.err }
func (p *protocolWorld) dependencies() error { return p.check("A-SC012-004") }
func (p *protocolWorld) switched() error     { return p.check("A-SC012-005") }
func (p *protocolWorld) commit(id string) error {
	if p.o.receipt == nil {
		return fmt.Errorf("%s missing receipt", id)
	}
	p.o.commitErr = p.w.store.WithLock(context.Background(), func(tx *state.Locked) error { return tx.Commit(*p.o.receipt) })
	p.o.committed = true
	p.o.readyErr = p.ready()
	return p.check(id)
}
func (p *protocolWorld) retryCommit() error { return p.commit("A-SC012-005") }

func (p *protocolWorld) uncertainGiven() error { return p.prepare() }
func (p *protocolWorld) reconcile() error      { return p.uncertain("applied") }
func (p *protocolWorld) foreignHead() ([]byte, error) {
	h, e := format.DecodeHead(p.w.plan.Head)
	if e != nil {
		return nil, e
	}
	d := format.Digest(strings.Repeat("f", 64))
	h.Manifest.Digest = d
	h.Manifest.Path = "manifests/" + string(d) + ".cbor.gz"
	return format.EncodeHead(*h)
}
func (p *protocolWorld) uncertain(mode string) error {
	if mode != "applied" {
		if e := p.prepare(); e != nil {
			return e
		}
	}
	foreign, e := p.foreignHead()
	if e != nil {
		return e
	}
	p.h.swap = func(c context.Context, tag string, b []byte) error {
		switch mode {
		case "applied":
			if e := p.h.LocalHost.SwapHead(c, tag, b); e != nil {
				return e
			}
		case "foreign":
			if e := p.h.LocalHost.SwapHead(c, tag, foreign); e != nil {
				return e
			}
		}
		return errors.Join(publish.ErrUncertain, errors.New("connection reset after request"))
	}
	p.run(false)
	if e := p.observe(); e != nil {
		return e
	}
	if mode == "foreign" {
		p.o.candidateHead = foreign
		_, p.o.prepareErr = build.Prepare(context.Background(), p.w.store, build.ChangeSet{}, build.Options{})
	}
	return nil
}
func (p *protocolWorld) candidateMatch() error { return p.check("A-SC013-001") }
func (p *protocolWorld) parentRetry() error {
	if e := p.uncertain("parent"); e != nil {
		return e
	}
	return p.check("A-SC013-002")
}
func (p *protocolWorld) foreignStops() error {
	if e := p.uncertain("foreign"); e != nil {
		return e
	}
	return p.check("A-SC013-003")
}
func (p *protocolWorld) receiptsRejected() error {
	if e := p.prepare(); e != nil {
		return e
	}
	before, e := filesAt(p.w.store.Dir())
	if e != nil {
		return e
	}
	r := state.Receipt{Lineage: p.w.plan.Pointer.Lineage, Revision: p.w.plan.Pointer.Revision, ParentManifest: p.o.parent.Pointer.Manifest.Digest, Manifest: p.w.plan.Pointer.Manifest.Digest, HeadTag: p.w.plan.Pointer.HeadTag, DryRun: true}
	p.o.dryErr = p.w.store.WithLock(context.Background(), func(tx *state.Locked) error { return tx.Commit(r) })
	r.DryRun = false
	p.o.unverifiedErr = p.w.store.WithLock(context.Background(), func(tx *state.Locked) error { return tx.Commit(r) })
	after, e := filesAt(p.w.store.Dir())
	if e != nil {
		return e
	}
	p.o.privateUnchanged = reflect.DeepEqual(before, after)
	return p.check("A-SC013-004")
}
func (p *protocolWorld) smokeFails() error { p.run(true); return nil }
func (p *protocolWorld) reopen() error {
	s, e := state.Open(p.w.store.Dir(), p.w.store.OutputDir())
	if e != nil {
		return e
	}
	p.w.store = s
	return nil
}
func (p *protocolWorld) journalRecords() error {
	if e := p.reopen(); e != nil {
		return e
	}
	return p.check("A-SC018-001")
}
func (p *protocolWorld) blocked() error {
	_, p.o.prepareErr = build.Prepare(context.Background(), p.w.store, build.ChangeSet{}, build.Options{})
	_, p.o.publishErr = publish.Publish(context.Background(), p.w.store, p.h, p.w.plan, publish.Options{Verify: publish.VerifyCandidate})
	return p.check("A-SC018-002")
}
func (p *protocolWorld) privateRecoverable() error {
	if e := p.observe(); e != nil {
		return e
	}
	rel, e := filepath.Rel(p.w.store.OutputDir(), p.w.store.Dir())
	if e != nil {
		return e
	}
	p.o.privateOutside = rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
	files, e := filesAt(p.w.store.OutputDir())
	if e != nil {
		return e
	}
	p.o.publicOnly = true
	for name := range files {
		if name != "head.json" && !strings.HasPrefix(name, "objects/") && !strings.HasPrefix(name, "manifests/") && !strings.HasPrefix(name, "client/") {
			p.o.publicOnly = false
		}
	}
	p.o.privateIntact = true
	for _, obj := range append(slices.Clone(p.w.plan.Public), p.w.plan.Private...) {
		raw, e := p.w.store.Fetch(context.Background(), obj.Descriptor)
		if e != nil {
			return e
		}
		if !bytes.Equal(raw, obj.Stored) {
			p.o.privateIntact = false
		}
	}
	for _, obj := range p.w.plan.Private {
		if _, ok := files[obj.Descriptor.Path()]; ok {
			p.o.publicOnly = false
		}
	}
	return p.check("A-SC018-003")
}
func (p *protocolWorld) recover() error {
	if e := p.reopen(); e != nil {
		return e
	}
	// Recovery is exercised without any in-memory preparation plan.
	p.w.plan = nil
	p.o.receipt, p.o.err = publish.Recover(context.Background(), p.w.store, p.h, publish.Options{Verify: publish.VerifyCandidate})
	return p.check("A-SC018-004")
}
func (p *protocolWorld) promoted() error { return p.commit("A-SC018-004") }
func (p *protocolWorld) rollback() error {
	for _, foreign := range []bool{false, true} {
		if e := p.prepare(); e != nil {
			return e
		}
		p.run(true)
		if state.CodeOf(p.o.err) != "verification" || !errors.Is(p.o.err, errProtocolSmoke) {
			return fmt.Errorf("A-SC018-005 rollback setup: %v", p.o.err)
		}
		private, e := filesAt(p.w.store.Dir())
		if e != nil {
			return e
		}
		// Only the hosted head is changed to simulate a concurrent publisher.
		if foreign {
			raw, e := p.foreignHead()
			if e != nil {
				return e
			}
			head, e := p.h.LocalHost.Head(context.Background())
			if e != nil {
				return e
			}
			if e = p.h.LocalHost.SwapHead(context.Background(), head.ETag, raw); e != nil {
				return e
			}
			p.o.candidateHead = raw
		}
		visible, e := p.h.LocalHost.Head(context.Background())
		if e != nil {
			return e
		}
		p.o.parentETag = visible.ETag
		p.h.ops = nil
		p.o.err = publish.Rollback(context.Background(), p.w.store, p.h)
		p.o.foreign = foreign
		if e := p.observe(); e != nil {
			return e
		}
		after, e := filesAt(p.w.store.Dir())
		if e != nil {
			return e
		}
		// Rollback may remove/replace the journal, never immutable private objects.
		delete(private, "journal.json")
		delete(after, "journal.json")
		p.o.privateIntact = reflect.DeepEqual(private, after)
		if !foreign {
			p.o.urls, e = resultURLs(p.h.observingHost, "obsolete")
			if e != nil {
				return e
			}
		}
		if e := protocolCheck("A-SC018-005", p.o); e != nil {
			return e
		}
	}
	return nil
}

func InitialiseProtocol(ctx *godog.ScenarioContext, root string) {
	p := &protocolWorld{root: root}
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		for _, w := range p.sites {
			if w.host != nil {
				w.host.Close()
			}
			if w.tmp != "" {
				os.RemoveAll(w.tmp)
			}
		}
		return c, nil
	})
	ctx.Step(`^a prepared candidate and an expected published parent head$`, p.prepare)
	ctx.Step(`^an immutable dependency upload fails$`, p.failUpload)
	ctx.Step(`^neither the candidate manifest nor head is announced as published$`, p.notAnnounced)
	ctx.Step(`^the parent remains readable$`, p.parentReadable)
	ctx.Step(`^the candidate private checkpoint is not promoted$`, p.notPromoted)
	ctx.Step(`^I retry the same validated plan successfully$`, p.retry)
	ctx.Step(`^dependencies are verified before the manifest is published$`, p.dependencies)
	ctx.Step(`^the head is conditionally switched only after manifest verification$`, p.switched)
	ctx.Step(`^the retried publication promotes private state only after separate commit$`, p.retryCommit)
	ctx.Step(`^a verified candidate whose conditional head write returned an uncertain network result$`, p.uncertainGiven)
	ctx.Step(`^publication reconciles the uncertain result by reading back the current head$`, p.reconcile)
	ctx.Step(`^an exact candidate match permits verification to continue$`, p.candidateMatch)
	ctx.Step(`^an unchanged parent permits the guarded write to be retried$`, p.parentRetry)
	ctx.Step(`^any other generation stops publication without unconditional overwrite$`, p.foreignStops)
	ctx.Step(`^a dry-run or unverified receipt cannot promote private state$`, p.receiptsRejected)
	ctx.Step(`^immutable candidate objects and a manifest were verified and the head was switched$`, p.prepare)
	ctx.Step(`^a subsequent smoke test fails$`, p.smokeFails)
	ctx.Step(`^a durable private journal records the visible candidate and retained parent$`, p.journalRecords)
	ctx.Step(`^subsequent publication is blocked rather than built from an assumed parent head$`, p.blocked)
	ctx.Step(`^the candidate's private state and receipts remain recoverable outside the public output$`, p.privateRecoverable)
	ctx.Step(`^verification-only recovery succeeds for the same visible candidate after reopening the store$`, p.recover)
	ctx.Step(`^its private checkpoint can be promoted$`, p.promoted)
	ctx.Step(`^a conditional rollback alternative must reconcile site state separately$`, p.rollback)
}
