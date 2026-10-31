// Package publish executes a prepared plan against a static host with
// head-last conditional publication, a private journal and receipts.
package publish

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/dirlock"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

// Failure codes.
const (
	CodeBlocked     format.Code = "blocked"
	CodeConflict    format.Code = "conflict"
	CodeUpload      format.Code = "upload"
	CodeInvalidPlan format.Code = "invalid_plan"
	CodeVerify      format.Code = "verification"
	CodeNoRecovery  format.Code = "nothing_to_recover"
)

// Error is a publication failure.
type Error struct {
	Code format.Code
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("tsuri publish: %s: %v", e.Code, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the code of a publish, state or search error.
func CodeOf(err error) format.Code {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	if c := state.CodeOf(err); c != "" {
		return c
	}
	return search.CodeOf(err)
}

func fail(code format.Code, err error) error { return &Error{Code: code, Err: err} }

// ErrPrecondition is returned by Host.SwapHead when the current head does
// not carry the expected tag.
var ErrPrecondition = errors.New("head precondition failed")

// Host is a static host. Any SwapHead error other than ErrPrecondition is
// treated as uncertain. SwapHead must be linearisable: once it has
// returned and a later ReadHead shows the old head, the swap never takes
// effect.
type Host interface {
	Put(ctx context.Context, path string, body []byte, contentType, cacheControl string) error
	Get(ctx context.Context, path string, limit int64) ([]byte, error)
	// ReadHead returns the head and its tag; a missing head has tag "".
	ReadHead(ctx context.Context) (body []byte, tag string, err error)
	// SwapHead replaces the head only when its tag is ifTag. A nil body
	// removes the head.
	SwapHead(ctx context.Context, ifTag string, body []byte) error
}

// Tag returns the tag of head bytes, "" for none.
func Tag(head []byte) string { return state.HeadTag(head) }

// fetcher adapts a Host to search.Fetcher.
type fetcher struct{ host Host }

func (f fetcher) Fetch(ctx context.Context, p string, limit int64) ([]byte, error) {
	return f.host.Get(ctx, p, limit)
}

// Fetcher returns a search.Fetcher reading from host.
func Fetcher(host Host) search.Fetcher { return fetcher{host: host} }

// LocalHost publishes into a directory. Its head swap holds a lock shared
// by every LocalHost in the process for the same resolved directory, and an
// exclusive advisory lock on the directory where the platform supports it.
type LocalHost struct {
	Dir string
}

func (h *LocalHost) root(p string, create bool) (*os.Root, error) {
	if !fs.ValidPath(p) || p == "." {
		return nil, fmt.Errorf("invalid path %q", p)
	}
	if create {
		if err := dirlock.MkdirAll(h.Dir, 0o755); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(h.Dir)
}

func writeAtomic(full string, body []byte) error {
	if err := dirlock.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(full), ".tsuri-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		return err
	}
	return dirlock.SyncDir(filepath.Dir(full))
}

// OutputDir returns the public output directory.
func (h *LocalHost) OutputDir() string { return h.Dir }

// resolve returns p made absolute with symbolic links evaluated. Missing
// trailing components are appended to their deepest existing ancestor.
func resolve(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur, rest := abs, ""
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(r, rest), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// inside reports whether dir, after resolving symbolic links, is out or
// below it. It fails closed.
func inside(dir, out string) bool {
	d, err1 := resolve(dir)
	o, err2 := resolve(out)
	if err1 != nil || err2 != nil {
		return true
	}
	rel, err := filepath.Rel(o, d)
	return err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Put implements Host. An identical existing file is left untouched.
func (h *LocalHost) Put(_ context.Context, p string, body []byte, _, _ string) error {
	if p == "head.json" {
		return errors.New("the head is written only by SwapHead")
	}
	root, err := h.root(p, true)
	if err != nil {
		return err
	}
	defer root.Close()
	old, err := root.ReadFile(p)
	if err == nil && bytes.Equal(old, body) {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeRootAtomic(root, p, body)
}

// Get implements Host.
func (h *LocalHost) Get(_ context.Context, p string, limit int64) ([]byte, error) {
	root, err := h.root(p, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readRootLimited(root, p, limit)
}

// ReadHead implements Host.
func (h *LocalHost) ReadHead(ctx context.Context) ([]byte, string, error) {
	b, err := h.Get(ctx, "head.json", format.MaxHeadSize)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return b, Tag(b), nil
}

// SwapHead implements Host.
func (h *LocalHost) SwapHead(ctx context.Context, ifTag string, body []byte) error {
	unlock, err := dirlock.Lock(h.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	root, err := h.root("head.json", false)
	if err != nil {
		return err
	}
	defer root.Close()
	old, err := readRootLimited(root, "head.json", format.MaxHeadSize)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if Tag(old) != ifTag {
		return ErrPrecondition
	}
	if body == nil {
		if err := root.Remove("head.json"); err != nil {
			return err
		}
		return syncRootDir(root, ".")
	}
	return writeRootAtomic(root, "head.json", body)
}

func validPublicPath(p string) bool {
	if p != path.Clean(p) || !fs.ValidPath(p) {
		return false
	}
	if format.IsClientPath(p) {
		return true
	}
	for _, prefix := range []string{"objects/", "fragments/", "manifests/"} {
		if strings.HasPrefix(p, prefix) && !strings.Contains(p[len(prefix):], "/") {
			return true
		}
	}
	return false
}

// CheckPlan validates a plan against its staged bytes and the trusted
// parent inventory.
func CheckPlan(plan *build.Plan, src build.ObjectSource, parent map[string]uint32) error {
	bad := func(format string, args ...any) error { return fail(CodeInvalidPlan, fmt.Errorf(format, args...)) }
	if plan.Unchanged {
		return bad("an unchanged plan has nothing to publish")
	}
	uploads := map[string][]byte{}
	for i, u := range plan.Uploads {
		if !validPublicPath(u.Path) {
			return bad("upload path %q", u.Path)
		}
		if _, dup := uploads[u.Path]; dup {
			return bad("upload %s listed twice", u.Path)
		}
		b, err := src.Get(u.Path)
		if err != nil {
			return bad("staged %s: %v", u.Path, err)
		}
		sum := sha256.Sum256(b)
		digest := hex.EncodeToString(sum[:])
		if uint32(len(b)) != u.Size || digest != u.SHA256 || (!format.IsClientPath(u.Path) && !strings.Contains(u.Path, digest)) {
			return bad("staged %s does not match its size, SHA-256 or name", u.Path)
		}
		if ct, cc := build.Metadata(u.Path); ct != u.ContentType || cc != u.CacheControl {
			return bad("upload %s metadata", u.Path)
		}
		if _, ok := parent[u.Path]; ok {
			return bad("upload %s is already in the parent inventory", u.Path)
		}
		if i == len(plan.Uploads)-1 && u.Path != plan.Manifest.Path {
			return bad("the manifest is not the last upload")
		}
		uploads[u.Path] = b
	}
	for _, p := range plan.Reused {
		if _, ok := parent[p]; !ok {
			return bad("reused %s is not in the parent inventory", p)
		}
	}
	for _, p := range plan.Obsolete {
		if _, ok := uploads[p]; ok {
			return bad("%s is both uploaded and obsolete", p)
		}
	}
	h, err := format.DecodeHead(plan.Head)
	if err != nil || h.Manifest != plan.Manifest {
		return bad("candidate head does not name the candidate manifest: %v", err)
	}
	if Tag(plan.ParentHead) == Tag(plan.Head) {
		return bad("candidate head equals the parent head")
	}
	// Every object reachable from the manifest is uploaded or reused.
	m, err := format.DecodeManifest(plan.Manifest, uploads[plan.Manifest.Path])
	if err != nil {
		return bad("manifest: %v", err)
	}
	if m.Lineage != plan.Lineage || m.Revision != plan.Revision {
		return bad("manifest is %s revision %d, plan %s revision %d", m.Lineage, m.Revision, plan.Lineage, plan.Revision)
	}
	if err := checkCandidate(plan, m, uploads, parent); err != nil {
		return err
	}
	if err := format.CheckHeadClient(h, m); err != nil {
		return bad("candidate head: %v", err)
	}
	reached := 0
	// Client assets are named by build, not digest: match them to the
	// manifest's references.
	for _, r := range m.Client {
		b, uploaded := uploads[r.Path]
		if !uploaded {
			if size, ok := parent[r.Path]; !ok || size != r.Size {
				return bad("client %s is neither uploaded nor in the parent inventory", r.Path)
			}
			continue
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != r.Digest || uint32(len(b)) != r.Size {
			return bad("client %s does not match the manifest", r.Path)
		}
		reached++
	}
	visited := map[string]format.Descriptor{}
	var walk func(d format.Descriptor) error
	walk = func(d format.Descriptor) error {
		p := d.Path()
		if old, ok := visited[p]; ok {
			if old != d {
				return bad("conflicting dependency descriptor %s", p)
			}
			return nil
		}
		visited[p] = d
		if plan.Candidate == nil || plan.Candidate.Inventory[p] != d.StoredSize {
			return bad("reachable dependency %s absent or wrongly sized in candidate inventory", p)
		}
		if d.Kind == format.KindPostingsRoot && !format.HasHotPostings(m.Schema) {
			return bad("hot postings wrapper requires an explicit hot manifest")
		}
		b, uploaded := uploads[p]
		if !uploaded {
			if _, ok := parent[p]; !ok {
				return bad("%s is neither uploaded nor in the parent inventory", p)
			}
			return nil // the parent's closure is complete
		}
		reached++
		r, err := format.DecodeRecord(d, b)
		if err != nil {
			return bad("%s: %v", p, err)
		}
		switch r := r.(type) {
		case *format.PostingsRoot:
			if err := walk(r.Blocks.Descriptor()); err != nil {
				return err
			}
		case *format.Directory:
			for _, e := range r.Entries {
				if err := walk(e.Descriptor()); err != nil {
					return err
				}
			}
		case *format.FragmentRefs:
			for i := range r.Docs {
				if err := walk(format.Descriptor{Kind: format.KindFragment, Digest: r.Digests[i], StoredSize: r.StoredSizes[i], DecodedSize: r.DecodedSizes[i]}); err != nil {
					return err
				}
			}
		case *format.DocValues:
			for _, v := range r.Docs {
				if err := walk(format.Descriptor{Kind: format.KindFragment, Digest: v.Fragment, StoredSize: v.FragStored, DecodedSize: v.FragSize}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if !format.IsColumnManifest(m.Schema) {
		if err := walk(m.Documents); err != nil {
			return err
		}
	}
	for _, l := range m.Languages {
		for _, field := range l.Fields {
			for _, d := range []format.Descriptor{field.Postings, field.QueryStats} {
				if d != (format.Descriptor{}) {
					if err := walk(d); err != nil {
						return err
					}
				}
			}
		}
		if l.QueryStats != nil {
			if err := walk(*l.QueryStats); err != nil {
				return err
			}
		}
		if l.QueryValues != nil {
			for _, d := range []format.Descriptor{*l.QueryValues, *l.FragmentRefs} {
				if err := walk(d); err != nil {
					return err
				}
			}
			for _, d := range l.SortValues {
				if err := walk(d); err != nil {
					return err
				}
			}
		}
		if l.Postings != (format.Descriptor{}) {
			if err := walk(l.Postings); err != nil {
				return err
			}
		}
		if l.Filters != nil {
			if err := walk(*l.Filters); err != nil {
				return err
			}
		}
	}
	if reached != len(uploads)-1 {
		return bad("%d uploads are not reachable from the manifest", len(uploads)-1-reached)
	}
	return nil
}

// checkCandidate checks that the private candidate state describes the
// public generation of the plan.
func checkCandidate(plan *build.Plan, m *format.Manifest, uploads map[string][]byte, parent map[string]uint32) error {
	bad := func(format string, args ...any) error { return fail(CodeInvalidPlan, fmt.Errorf(format, args...)) }
	c := plan.Candidate
	if c == nil {
		return bad("plan has no candidate state")
	}
	if format.HasHotPostings(m.Schema) != (c.Options.PostingsLayout == state.HotPostingsLayout) {
		return bad("candidate postings layout does not match manifest schema")
	}
	if (m.Schema == format.QueryManifestSchema || m.Schema == format.FieldManifestSchema) != (c.QueryStats != nil) {
		return bad("candidate query stats layout does not match manifest schema")
	}
	if err := c.Validate(); err != nil {
		return bad("candidate state: %v", err)
	}
	if (m.Schema == format.FieldManifestSchema) != (c.FieldTrees != nil && c.FieldTrees.Published) {
		return bad("candidate field layout does not match manifest schema")
	}
	if c.Lineage != plan.Lineage || c.Revision != plan.Revision || c.Manifest != plan.Manifest || !bytes.Equal(c.Head, plan.Head) {
		return bad("candidate state is %s revision %d, plan %s revision %d", c.Lineage, c.Revision, plan.Lineage, plan.Revision)
	}
	want := map[string]uint32{}
	for p, b := range uploads {
		want[p] = uint32(len(b))
	}
	for _, p := range plan.Reused {
		want[p] = parent[p]
	}
	if len(want) != len(c.Inventory) {
		return bad("candidate inventory has %d paths, the plan %d", len(c.Inventory), len(want))
	}
	for p, size := range c.Inventory {
		if w, ok := want[p]; !ok || w != size {
			return bad("candidate inventory path %s is neither uploaded nor reused at that size", p)
		}
	}
	if !slices.Equal(c.Client, m.Client) {
		return bad("candidate state client does not match the manifest")
	}
	validation, err := build.CheckWithColumns(c)
	if err != nil {
		return bad("candidate state: %v", err)
	}
	docsRoot, postings, filters := validation.Documents, validation.Postings, validation.Filters
	if docsRoot != m.Documents {
		return bad("candidate documents root does not match the manifest")
	}
	columns := format.IsColumnManifest(m.Schema)
	if columns != (c.QueryValues != nil) {
		return bad("candidate metadata layout does not match the manifest schema")
	}
	query, refs, sorts := validation.QueryValues, validation.FragmentRefs, validation.SortValues
	if columns && (len(query) != len(m.Languages) || len(refs) != len(m.Languages)) {
		return bad("candidate column profiles do not match the manifest")
	}
	if !columns && len(postings) != len(m.Languages) {
		return bad("candidate has %d profiles, the manifest %d", len(postings), len(m.Languages))
	}
	for profile := range postings {
		if _, ok := m.Language(profile); !ok {
			return bad("candidate postings profile %s is absent from the manifest", profile)
		}
	}
	for profile := range sorts {
		if _, ok := m.Language(profile); !ok {
			return bad("candidate sorts profile %s is absent from the manifest", profile)
		}
	}
	nfilters := 0
	for _, l := range m.Languages {
		if !reflect.DeepEqual(validation.Fields[l.Profile], l.Fields) {
			return bad("candidate field roots for %s differ", l.Profile)
		}
		if root, ok := postings[l.Profile]; (!columns && !ok) || root != l.Postings {
			return bad("candidate postings root for %s does not match the manifest", l.Profile)
		}
		if m.Schema == format.QueryManifestSchema || m.Schema == format.FieldManifestSchema {
			if l.QueryStats == nil || validation.QueryStats[l.Profile] != *l.QueryStats {
				return bad("candidate query stats root for %s does not match manifest", l.Profile)
			}
		}
		if columns {
			if l.QueryValues == nil || l.FragmentRefs == nil || query[l.Profile] != *l.QueryValues || refs[l.Profile] != *l.FragmentRefs {
				return bad("candidate column roots for %s do not match the manifest", l.Profile)
			}
			if len(sorts[l.Profile]) != len(l.SortValues) {
				return bad("candidate sort roots for %s do not match the manifest", l.Profile)
			}
			for field, root := range sorts[l.Profile] {
				if got, ok := l.SortValues[field]; !ok || got != root {
					return bad("candidate sort root for %s/%s does not match the manifest", l.Profile, field)
				}
			}
		}
		root, ok := filters[l.Profile]
		if ok != (l.Filters != nil) || (ok && root != *l.Filters) {
			return bad("candidate filter root for %s does not match the manifest", l.Profile)
		}
		if ok {
			nfilters++
		}
	}
	if nfilters != len(filters) {
		return bad("candidate has %d filter trees, the manifest %d", len(filters), nfilters)
	}
	types, err := build.SortTypes(c.Docs)
	if err != nil {
		return bad("candidate sorts: %v", err)
	}
	if len(types) != len(m.Sorts) {
		return bad("candidate has %d sort fields, the manifest %d", len(types), len(m.Sorts))
	}
	for f, t := range types {
		if m.Sorts[f] != t {
			return bad("candidate sort field %q is a %s, the manifest says %q", f, t, m.Sorts[f])
		}
	}
	type counts struct {
		docs  uint32
		words uint64
	}
	byProfile := map[string]counts{}
	for _, d := range c.Docs {
		x := byProfile[d.Analysis.Profile]
		x.docs++
		x.words += uint64(d.Analysis.WordCount)
		byProfile[d.Analysis.Profile] = x
	}
	if columns && len(byProfile) != len(m.Languages) {
		return bad("candidate live profiles do not match the manifest")
	}
	for _, l := range m.Languages {
		if x := byProfile[l.Profile]; x.docs != l.Documents || x.words != l.TotalWords {
			return bad("profile %s: manifest has %d documents and %d words, candidate state %d and %d", l.Profile, l.Documents, l.TotalWords, x.docs, x.words)
		}
	}
	return nil
}

// checkAnalyses re-analyses every candidate document that differs from
// the published one and requires the stored analysis to match.
func checkAnalyses(c, pub *state.State) error {
	for id, d := range c.Docs {
		got, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if pub != nil {
			if old, ok := pub.Docs[id]; ok {
				if was, err := json.Marshal(old); err == nil && bytes.Equal(was, got) {
					continue
				}
			}
		}
		want, err := json.Marshal(analysis.AnalyseDocument(d.Extraction))
		if err != nil {
			return err
		}
		have, err := json.Marshal(d.Analysis)
		if err != nil {
			return err
		}
		if !bytes.Equal(want, have) {
			return fail(CodeInvalidPlan, fmt.Errorf("candidate document %d analysis does not match its extraction", id))
		}
	}
	return nil
}

// checkLineage checks that the plan follows the published generation.
func checkLineage(plan *build.Plan, pub *state.State, ok bool) error {
	if !ok {
		if plan.Revision != 1 {
			return fail(CodeInvalidPlan, fmt.Errorf("a first publication has revision %d", plan.Revision))
		}
		return nil
	}
	if pub.Lineage != plan.Lineage || pub.Revision == math.MaxUint64 || plan.Revision != pub.Revision+1 {
		return fail(CodeInvalidPlan, fmt.Errorf("plan %s revision %d does not follow published %s revision %d", plan.Lineage, plan.Revision, pub.Lineage, pub.Revision))
	}
	// The ID registry only grows: no key is dropped or remapped, and the
	// allocation cursor never moves back.
	c := plan.Candidate
	if c == nil {
		return fail(CodeInvalidPlan, errors.New("plan has no candidate state"))
	}
	for k, id := range pub.IDs {
		if got, ok := c.IDs[k]; !ok || got != id {
			return fail(CodeInvalidPlan, fmt.Errorf("candidate drops or remaps source key %q", k))
		}
	}
	if c.NextID < pub.NextID || (pub.Exhausted && !c.Exhausted) || c.Options != pub.Options {
		return fail(CodeInvalidPlan, errors.New("candidate ID allocation or options move back from the published state"))
	}
	return nil
}

// checkPrivate refuses a private store equal to or inside a local host's
// public output, after resolving symbolic links.
func checkPrivate(store state.DirStore, host Host) error {
	if lh, isLocal := host.(interface{ OutputDir() string }); isLocal {
		if inside(store.Dir, lh.OutputDir()) {
			return fail(CodeInvalidPlan, fmt.Errorf("private state %s is inside the public output %s", store.Dir, lh.OutputDir()))
		}
	}
	return nil
}

// Options control Publish and Recover.
type Options struct {
	// Now returns the time a publication is verified; nil uses the
	// system clock (TSURI-008.4).
	Now    func() time.Time
	DryRun bool
	// Smoke runs after the head switch against the published head.
	Smoke func(ctx context.Context, e *search.Engine) error
}

// Report lists the phases a publication went through.
type Report struct {
	Phases   []string `json:"phases"`
	Uploaded []string `json:"uploaded"`
	Retries  int      `json:"head_retries"`
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

// Publish publishes plan to host. On success the journal is verified and
// the caller commits the receipt with store.Commit.
func Publish(ctx context.Context, store state.DirStore, host Host, plan *build.Plan, src build.ObjectSource, opt Options) (state.Receipt, *Report, error) {
	rep := &Report{}
	var none state.Receipt
	if err := checkPrivate(store, host); err != nil {
		return none, rep, err
	}
	// A dry run only reads; a publication holds the store lock throughout.
	if !opt.DryRun {
		unlock, err := store.Lock()
		if err != nil {
			return none, rep, err
		}
		defer unlock()
		if _, err := store.Settle(); err != nil {
			return none, rep, err
		}
	}
	j, err := store.Journal()
	if err != nil {
		return none, rep, err
	}
	if j.Blocking() {
		return none, rep, fail(CodeBlocked, fmt.Errorf("revision %d is %s", j.Revision, j.Phase))
	}
	pub, ok, err := store.Published()
	if err != nil {
		return none, rep, err
	}
	parentInv := map[string]uint32{}
	var parentRef format.FileRef
	var parentHead []byte
	if ok {
		parentInv, parentRef, parentHead = pub.Inventory, pub.Manifest, pub.Head
	}
	if plan.Parent != parentRef || !bytes.Equal(plan.ParentHead, parentHead) {
		return none, rep, fail(CodeInvalidPlan, fmt.Errorf("plan parent %s is not the published %s", plan.Parent.Digest, parentRef.Digest))
	}
	if err := checkLineage(plan, pub, ok); err != nil {
		return none, rep, err
	}
	if err := CheckPlan(plan, src, parentInv); err != nil {
		return none, rep, err
	}
	if err := checkAnalyses(plan.Candidate, pub); err != nil {
		return none, rep, err
	}
	rep.Phases = append(rep.Phases, "checked")
	receipt := state.Receipt{Lineage: plan.Lineage, Revision: plan.Revision, Parent: plan.Parent, Candidate: plan.Manifest}
	if opt.DryRun {
		receipt.DryRun = true
		for _, u := range plan.Uploads {
			rep.Uploaded = append(rep.Uploaded, u.Path)
		}
		rep.Phases = append(rep.Phases, "dry-run: upload objects", "dry-run: upload manifest", "dry-run: switch head", "dry-run: verify")
		return receipt, rep, nil
	}
	if err := store.SaveCandidate(plan.Candidate); err != nil {
		return none, rep, err
	}
	j = &state.Journal{Phase: state.PhasePrepared, Lineage: plan.Lineage, Revision: plan.Revision,
		Parent: plan.Parent, ParentTag: Tag(plan.ParentHead), Candidate: plan.Manifest, CandTag: Tag(plan.Head)}
	if err := store.SaveJournal(j); err != nil {
		return none, rep, err
	}
	rep.Phases = append(rep.Phases, state.PhasePrepared)

	// The head must still be the parent before anything is uploaded.
	_, tag, err := host.ReadHead(ctx)
	if err != nil {
		return none, rep, fail(CodeUpload, fmt.Errorf("read head: %w", err))
	}
	if tag != j.ParentTag {
		return none, rep, conflict(store, j, fmt.Errorf("remote head %s is not the parent %s", tag, j.ParentTag))
	}
	for _, u := range plan.Uploads {
		b, err := src.Get(u.Path)
		if err != nil {
			return none, rep, fail(CodeUpload, err)
		}
		if err := host.Put(ctx, u.Path, b, u.ContentType, u.CacheControl); err != nil {
			return none, rep, fail(CodeUpload, fmt.Errorf("%s: %w", u.Path, err))
		}
		back, err := host.Get(ctx, u.Path, int64(u.Size))
		if err != nil || !bytes.Equal(back, b) {
			return none, rep, fail(CodeUpload, fmt.Errorf("%s does not read back: %v", u.Path, err))
		}
		rep.Uploaded = append(rep.Uploaded, u.Path)
	}
	if _, err := search.VerifyManifest(ctx, Fetcher(host), plan.Manifest); err != nil {
		return none, rep, fail(CodeUpload, fmt.Errorf("closure at the host: %w", err))
	}
	j.Phase = state.PhaseObjectsVerified
	if err := store.SaveJournal(j); err != nil {
		return none, rep, err
	}
	rep.Phases = append(rep.Phases, state.PhaseObjectsVerified)

	// Record the swap intent durably: from here the head may change, so
	// the journal blocks until the outcome is known.
	j.Phase = state.PhaseSwapPending
	if err := store.SaveJournal(j); err != nil {
		return none, rep, err
	}
	rep.Phases = append(rep.Phases, state.PhaseSwapPending)
	if err := swap(ctx, store, host, j, plan.Head, rep); err != nil {
		return none, rep, err
	}
	j.Phase = state.PhaseHeadVisible
	if err := store.SaveJournal(j); err != nil {
		return none, rep, err
	}
	rep.Phases = append(rep.Phases, state.PhaseHeadVisible)
	return verify(ctx, store, host, j, opt, rep)
}

func conflict(store state.DirStore, j *state.Journal, err error) error {
	j.Phase = state.PhaseConflict
	j.VerifiedAt = nil
	j.Note = err.Error()
	if serr := store.SaveJournal(j); serr != nil {
		return serr
	}
	return fail(CodeConflict, err)
}

// swap switches the head conditionally and reconciles uncertain results.
func swap(ctx context.Context, store state.DirStore, host Host, j *state.Journal, head []byte, rep *Report) error {
	for attempt := 0; ; attempt++ {
		err := host.SwapHead(ctx, j.ParentTag, head)
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrPrecondition) {
			return conflict(store, j, err)
		}
		// Uncertain: read the head back.
		_, tag, rerr := host.ReadHead(ctx)
		switch {
		case rerr != nil:
			return fail(CodeUpload, fmt.Errorf("uncertain head write (%v) and read-back failed: %w", err, rerr))
		case tag == j.CandTag:
			return nil
		case tag == j.ParentTag && attempt < 3:
			rep.Retries++
			continue
		case tag == j.ParentTag:
			return fail(CodeUpload, fmt.Errorf("head write still uncertain after %d attempts: %w", attempt+1, err))
		default:
			return conflict(store, j, fmt.Errorf("head %s is neither parent nor candidate after an uncertain write", tag))
		}
	}
}

// verify checks the visible head and its closure and runs the smoke check.
func verify(ctx context.Context, store state.DirStore, host Host, j *state.Journal, opt Options, rep *Report) (state.Receipt, *Report, error) {
	var none state.Receipt
	_, tag, err := host.ReadHead(ctx)
	if err != nil {
		return none, rep, fail(CodeVerify, err)
	}
	if tag != j.CandTag {
		return none, rep, conflict(store, j, fmt.Errorf("head %s is not the candidate %s", tag, j.CandTag))
	}
	if _, err := search.VerifyManifest(ctx, Fetcher(host), j.Candidate); err != nil {
		return none, rep, fail(CodeVerify, err)
	}
	if opt.Smoke != nil {
		e, err := search.OpenManifest(ctx, Fetcher(host), j.Candidate)
		if err != nil {
			return none, rep, fail(CodeVerify, err)
		}
		if err := opt.Smoke(ctx, e); err != nil {
			return none, rep, fail(CodeVerify, fmt.Errorf("smoke: %w", err))
		}
	}
	// Include the caller's clock callback in the verification interval. The
	// head may change afterwards; this confirms visibility at this boundary.
	t := opt.now()
	_, tag, err = host.ReadHead(ctx)
	if err != nil {
		return none, rep, fail(CodeVerify, err)
	}
	if tag != j.CandTag {
		return none, rep, conflict(store, j, fmt.Errorf("head %s is not the candidate %s after verification", tag, j.CandTag))
	}
	j.Phase = state.PhaseVerified
	j.VerifiedAt = &t
	if err := store.SaveJournal(j); err != nil {
		return none, rep, err
	}
	rep.Phases = append(rep.Phases, state.PhaseVerified)
	return state.Receipt{Lineage: j.Lineage, Revision: j.Revision, Parent: j.Parent, Candidate: j.Candidate, Verified: true, VerifiedAt: *j.VerifiedAt}, rep, nil
}

// Recover finishes a publication whose head is visible but unverified.
// When the head still shows the parent, the journal is cleared so the
// stored candidate can be prepared and published again.
func Recover(ctx context.Context, store state.DirStore, host Host, opt Options) (state.Receipt, *Report, error) {
	rep := &Report{}
	if err := checkPrivate(store, host); err != nil {
		return state.Receipt{}, rep, err
	}
	unlock, err := store.Lock()
	if err != nil {
		return state.Receipt{}, rep, err
	}
	defer unlock()
	j, err := store.Journal()
	if err != nil {
		return state.Receipt{}, rep, err
	}
	if j == nil {
		return state.Receipt{}, rep, fail(CodeNoRecovery, errors.New("no publication in progress"))
	}
	settled, err := store.Settle()
	if err != nil {
		return state.Receipt{}, rep, err
	}
	if settled {
		rep.Phases = append(rep.Phases, "recover: already committed")
		return state.Receipt{Lineage: j.Lineage, Revision: j.Revision, Parent: j.Parent, Candidate: j.Candidate, Verified: true, VerifiedAt: *j.VerifiedAt}, rep, nil
	}
	c, err := store.Candidate()
	if err != nil {
		return state.Receipt{}, rep, fail(CodeNoRecovery, fmt.Errorf("candidate state is lost; reconcile the remote head and rebuild: %w", err))
	}
	if c.Manifest != j.Candidate || c.Lineage != j.Lineage || c.Revision != j.Revision || Tag(c.Head) != j.CandTag {
		return state.Receipt{}, rep, fail(CodeNoRecovery, errors.New("stored candidate state is not the journal's candidate; reconcile the remote head and rebuild"))
	}
	_, tag, err := host.ReadHead(ctx)
	if err != nil {
		return state.Receipt{}, rep, fail(CodeVerify, err)
	}
	switch tag {
	case j.CandTag:
		rep.Phases = append(rep.Phases, "recover: candidate visible")
		return verify(ctx, store, host, j, opt, rep)
	case j.ParentTag:
		if err := store.ClearJournal(); err != nil {
			return state.Receipt{}, rep, err
		}
		return state.Receipt{}, rep, fail(CodeNoRecovery, errors.New("the head is still the parent; prepare and publish again"))
	default:
		return state.Receipt{}, rep, conflict(store, j, fmt.Errorf("head %s is neither parent nor candidate", tag))
	}
}

// Rollback conditionally restores the parent head while the head is still
// the journal's candidate, then clears the journal. It does not restore
// site pages.
func Rollback(ctx context.Context, store state.DirStore, host Host) error {
	if err := checkPrivate(store, host); err != nil {
		return err
	}
	unlock, err := store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	j, err := store.Journal()
	if err != nil {
		return err
	}
	if j == nil {
		return fail(CodeNoRecovery, errors.New("no publication in progress"))
	}
	settled, err := store.Settle()
	if err != nil {
		return err
	}
	if settled {
		return fail(CodeNoRecovery, errors.New("the publication was already committed; publish a new revision instead"))
	}
	_, tag, err := host.ReadHead(ctx)
	if err != nil {
		return fail(CodeUpload, err)
	}
	if tag == j.ParentTag {
		// The candidate never became visible. A commit interrupted after
		// recording the candidate in the history is undone there too.
		if err := store.ReconcileHistory(); err != nil {
			return err
		}
		return store.ClearJournal()
	}
	pub, ok, err := store.Published()
	if err != nil {
		return err
	}
	var parentHead []byte // nil removes the head of a first publication
	if ok {
		parentHead = pub.Head
	}
	if Tag(parentHead) != j.ParentTag {
		return fail(CodeConflict, errors.New("the retained parent head is unavailable"))
	}
	if err := host.SwapHead(ctx, j.CandTag, parentHead); err != nil {
		if errors.Is(err, ErrPrecondition) {
			return conflict(store, j, errors.New("the head is no longer the candidate"))
		}
		return fail(CodeUpload, err)
	}
	if err := store.ReconcileHistory(); err != nil {
		return err
	}
	return store.ClearJournal()
}
