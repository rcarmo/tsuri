package build

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// ClientBundle declares verified browser client assets for head.json and Manifest.
type ClientBundle struct {
	Entry string
	Files []index.AssetFile
}

// Options configures candidate preparation.
type Options struct {
	IndexDir   string
	Config     state.Config
	Lineage    string
	Client     *ClientBundle
	DryRun     bool
	ScratchDir string
}

// Counters records preparation work.
type Counters struct {
	DocumentsAnalysed uint64
	DocumentsRead     uint64
	ChunksRecut       uint64
	BytesWritten      uint64
	ObjectsRead       map[string]uint64
	ObjectsWritten    map[string]uint64
}

// Plan describes a prepared candidate generation ready for local publication.
type Plan struct {
	Parent         *state.Snapshot
	Manifest       format.Manifest
	ManifestObject tree.Object
	Head           []byte
	Pointer        state.Pointer
	CandidateSnap  state.Snapshot
	ClientFiles    []index.AssetFile
	Counters       Counters
	Unchanged      bool
	DryRun         bool
}

type savedPlanMeta struct {
	Schema        string            `json:"schema"`
	ParentDigest  format.Digest     `json:"parent_digest"`
	CandidateSnap format.Digest     `json:"candidate_digest"`
	Manifest      format.Descriptor `json:"manifest"`
	Head          []byte            `json:"head"`
	ClientFiles   []index.AssetFile `json:"client_files"`
	Counters      Counters          `json:"counters"`
	Unchanged     bool              `json:"unchanged"`
}

const planMetaSchema = "tsuri-plan-3"

func hashBytes(b []byte) format.Digest {
	s := sha256.Sum256(b)
	return format.Digest(hex.EncodeToString(s[:]))
}

func newLineage() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func configuredFields(cfg state.Config) ([]string, map[string]uint8, error) {
	if err := cfg.Validate(); err != nil {
		return nil, nil, invalid("invalid profile configuration")
	}
	if len(cfg.Metadata) > 254 {
		return nil, nil, invalid("metadata field indices exceed uint8")
	}
	names := make([]string, 0, 2+len(cfg.Metadata))
	names = append(names, "body", "title")
	for _, m := range cfg.Metadata {
		names = append(names, "meta:"+m)
	}
	idx := make(map[string]uint8, len(names))
	for i, n := range names {
		idx[n] = uint8(i)
	}
	return names, idx, nil
}

func headBytes(manifest format.Descriptor, profiles []format.ProfileRef, clientRef *format.FileRef) ([]byte, error) {
	h := format.Head{
		Schema:      format.HeadSchema,
		FormatMajor: format.Major,
		Manifest:    format.FileRef{Path: manifest.Path(), Digest: manifest.Digest, Size: manifest.StoredSize},
		Profiles:    index.HeadProfiles(profiles),
		Client:      clientRef,
	}
	return format.EncodeHead(h)
}

func bundleAssets(bundle *ClientBundle) ([]format.Asset, *format.FileRef, error) {
	if bundle == nil || bundle.Entry == "" {
		return []format.Asset{}, nil, nil
	}
	files := slices.Clone(bundle.Files)
	slices.SortFunc(files, func(a, b index.AssetFile) int { return strings.Compare(a.Path, b.Path) })
	assets := make([]format.Asset, 0, len(files))
	var entryRef *format.FileRef
	for i, f := range files {
		if f.Path == "" || len(f.Bytes) == 0 || (i > 0 && files[i-1].Path == f.Path) {
			return nil, nil, invalid("invalid or duplicate client asset")
		}
		d := hashBytes(f.Bytes)
		assets = append(assets, format.Asset{Path: f.Path, Digest: d, Size: uint32(len(f.Bytes))})
		if f.Path == bundle.Entry {
			entryRef = &format.FileRef{Path: f.Path, Digest: d, Size: uint32(len(f.Bytes))}
		}
	}
	if entryRef == nil {
		return nil, nil, invalid("client entry missing from bundle files")
	}
	return assets, entryRef, nil
}

// Prepare normalises an in-memory ChangeSet and prepares a candidate generation.
func Prepare(ctx context.Context, store *state.Store, changes ChangeSet, options Options) (*Plan, error) {
	norm, err := Normalise(changes)
	if err != nil {
		return nil, err
	}
	at := 0
	return PrepareStream(ctx, store, norm.Complete, func() (Change, bool, error) {
		if at >= len(norm.Changes) {
			return Change{}, false, nil
		}
		c := norm.Changes[at]
		at++
		return c, true, nil
	}, options)
}

// PrepareStream streams input documents one at a time, skipping unchanged fingerprints
// immediately without retaining their HTML or Extraction in memory.
func PrepareStream(ctx context.Context, store *state.Store, complete bool, next func() (Change, bool, error), options Options) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store == nil || next == nil {
		return nil, invalid("missing store or input stream")
	}
	if options.IndexDir != "" {
		absIdx, err := filepath.Abs(options.IndexDir)
		if err != nil || filepath.Clean(absIdx) != store.IndexDir() {
			// Also check symlink-resolved equality via state.Open
			checkStore, e := state.Open(store.Dir(), options.IndexDir)
			if e != nil || checkStore.IndexDir() != store.IndexDir() {
				return nil, invalid("options.IndexDir differs from store.IndexDir")
			}
		}
	}
	if err := options.Config.Validate(); err != nil {
		return nil, invalid("invalid configuration")
	}
	if len(options.Config.Metadata) > 254 || (options.Lineage != "" && (!text(options.Lineage) || strings.ContainsRune(options.Lineage, 0))) {
		return nil, invalid("invalid configuration or lineage")
	}
	options.Config.Metadata = slices.Clone(options.Config.Metadata)

	scratchRoot := options.ScratchDir
	ownScratch := false
	if scratchRoot == "" {
		var err error
		scratchRoot, err = os.MkdirTemp("", "tsuri-build-*")
		if err != nil {
			return nil, err
		}
		ownScratch = true
	} else if err := os.MkdirAll(scratchRoot, 0o700); err != nil {
		return nil, err
	}
	defer func() {
		if ownScratch {
			_ = os.RemoveAll(scratchRoot)
		}
	}()

	var result *Plan
	err := store.WithLock(ctx, func(tx *state.Locked) error {
		var e error
		result, e = prepareLocked(ctx, store, tx, complete, next, options, scratchRoot)
		return e
	})
	return result, err
}

func loadParentManifest(ctx context.Context, store *state.Store, parent *state.Snapshot) (*format.Manifest, []byte, error) {
	if parent == nil {
		return nil, nil, nil
	}
	mRaw, err := store.FetchPublic(ctx, parent.Pointer.Manifest)
	if err != nil {
		return nil, nil, err
	}
	rec, err := format.DecodeRecord(mRaw, parent.Pointer.Manifest, format.Context{})
	if err != nil {
		return nil, nil, &state.Error{Code: state.CodeCorruptState, Message: "corrupt parent manifest", Cause: err}
	}
	m, ok := rec.(*format.Manifest)
	if !ok {
		return nil, nil, &state.Error{Code: state.CodeCorruptState, Message: "invalid parent manifest kind"}
	}
	var headRaw []byte
	if b, e := os.ReadFile(filepath.Join(store.IndexDir(), "head.json")); e == nil {
		headRaw = b
	}
	return m, headRaw, nil
}

func prepareLocked(ctx context.Context, store *state.Store, tx *state.Locked, complete bool, next func() (Change, bool, error), options Options, scratchDir string) (*Plan, error) {
	parent, err := tx.Root()
	if err != nil {
		return nil, err
	}
	oldManifest, parentHead, err := loadParentManifest(ctx, store, parent)
	if err != nil {
		return nil, err
	}

	lineage := options.Lineage
	if parent != nil {
		if lineage != "" && lineage != parent.Pointer.Lineage {
			return nil, invalid("lineage differs from published parent")
		}
		lineage = parent.Pointer.Lineage
	} else if lineage == "" {
		lineage, err = newLineage()
		if err != nil {
			return nil, err
		}
	}

	configChanged := parent != nil && (parent.Pointer.Config.FormatMinor != options.Config.FormatMinor || !slices.Equal(parent.Pointer.Config.Metadata, options.Config.Metadata))
	if configChanged && !complete {
		return nil, &state.Error{Code: state.CodeConfigChangeRequiresComplete, Message: "configuration change requires complete input"}
	}

	oldRecords, err := tx.ReadRecordsLight()
	if err != nil {
		return nil, err
	}
	oldByKey := make(map[string]*state.CachedDoc, len(oldRecords))
	for i := range oldRecords {
		oldByKey[oldRecords[i].SourceKey] = &oldRecords[i]
	}

	registry, err := tx.ReadIDs()
	if err != nil {
		return nil, err
	}

	// Assets & client bundle
	var assets []format.Asset
	var clientRef *format.FileRef
	var newClientFiles []index.AssetFile
	if oldManifest != nil {
		assets = slices.Clone(oldManifest.Assets)
		if parentHead != nil {
			if decodedHead, e := format.DecodeHead(parentHead); e == nil {
				clientRef = decodedHead.Client
			}
		}
	}
	if options.Client != nil {
		var e error
		assets, clientRef, e = bundleAssets(options.Client)
		if e != nil {
			return nil, e
		}
		declared := map[string]format.Asset{}
		if oldManifest != nil {
			for _, a := range oldManifest.Assets {
				declared[a.Path] = a
			}
		}
		for _, a := range assets {
			if prior, ok := declared[a.Path]; ok && prior != a {
				return nil, invalid("published asset path has different bytes")
			}
		}
		for _, f := range options.Client.Files {
			if _, exists := declared[f.Path]; !exists {
				newClientFiles = append(newClientFiles, f)
			}
		}
	}

	// Stream inputs: apply last-wins and immediately drop unchanged fingerprints!
	type docSortType struct {
		field string
		kind  uint8
	}
	type keyDisposition struct {
		removed   bool
		unchanged bool
		spoolIdx  int
		url       string
		fp        format.Digest
		sorts     []docSortType
	}
	dispositions := make(map[string]keyDisposition)
	docSpool := newPendingDocSpool(scratchDir)
	defer docSpool.close()

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c, ok, err := next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		if (c.Upsert == nil) == (c.Remove == "") {
			return nil, invalid("change must contain exactly one upsert or removal")
		}
		if c.Upsert == nil {
			key := c.Remove
			if key == "" || !text(key) || strings.ContainsRune(key, 0) {
				return nil, invalid("invalid source key")
			}
			dispositions[key] = keyDisposition{removed: true}
			continue
		}
		doc := *c.Upsert
		fp, err := Fingerprint(options.Config, doc)
		if err != nil {
			return nil, err
		}
		key := doc.SourceKey
		if old := oldByKey[key]; !configChanged && old != nil && old.Fingerprint == fp && old.URL == doc.URL {
			dispositions[key] = keyDisposition{unchanged: true, url: doc.URL, fp: fp}
			continue
		}
		ownedDoc, err := normaliseDocument(doc)
		if err != nil {
			return nil, err
		}
		var docSorts []docSortType
		if ownedDoc.Extraction.Fields != nil && len(ownedDoc.Extraction.Fields.Sorts) > 0 {
			docSorts = make([]docSortType, 0, len(ownedDoc.Extraction.Fields.Sorts))
			for _, fld := range ordered(ownedDoc.Extraction.Fields.Sorts) {
				sv := ownedDoc.Extraction.Fields.Sorts[fld]
				var kind uint8
				switch sv.Type {
				case analysis.SortNumber:
					kind = 0
				case analysis.SortString:
					kind = 1
				default:
					return nil, invalid("unknown sort type")
				}
				docSorts = append(docSorts, docSortType{field: fld, kind: kind})
			}
		}
		idx, err := docSpool.add(scratchDir, ownedDoc)
		if err != nil {
			return nil, err
		}
		dispositions[key] = keyDisposition{spoolIdx: idx, url: ownedDoc.URL, fp: fp, sorts: docSorts}
	}
	if err := docSpool.seal(); err != nil {
		return nil, err
	}

	// Determine final live, changed and removed sets.
	removedIDs := map[string]uint32{}
	liveIDs := map[string]uint32{}
	var incomingKeys []string
	changedKeys := map[string]keyDisposition{}
	survivingOld := make([]state.CachedDoc, 0, len(oldRecords))
	urlOwners := make(map[string]string, len(oldRecords)+len(dispositions))
	var docsRead uint64

	for _, old := range oldRecords {
		disp, mentioned := dispositions[old.SourceKey]
		if mentioned {
			docsRead++
			if disp.removed {
				removedIDs[old.SourceKey] = old.DocID
				continue
			}
			if disp.unchanged {
				liveIDs[old.SourceKey] = old.DocID
				survivingOld = append(survivingOld, old)
				if prevHolder, clash := urlOwners[old.URL]; clash && prevHolder != old.SourceKey {
					return nil, invalid("duplicate live URL")
				}
				urlOwners[old.URL] = old.SourceKey
				continue
			}
			// Modified existing document
			liveIDs[old.SourceKey] = old.DocID
			incomingKeys = append(incomingKeys, old.SourceKey)
			changedKeys[old.SourceKey] = disp
			continue
		}
		if complete {
			removedIDs[old.SourceKey] = old.DocID
			continue
		}
		// Unmentioned live document in sparse update
		liveIDs[old.SourceKey] = old.DocID
		survivingOld = append(survivingOld, old)
		if prevHolder, clash := urlOwners[old.URL]; clash && prevHolder != old.SourceKey {
			return nil, invalid("duplicate live URL")
		}
		urlOwners[old.URL] = old.SourceKey
	}

	for _, key := range ordered(dispositions) {
		disp := dispositions[key]
		if disp.removed || disp.unchanged {
			continue
		}
		if prevHolder, clash := urlOwners[disp.url]; clash && prevHolder != key {
			return nil, invalid("URL belongs to another live document")
		}
		urlOwners[disp.url] = key
		if _, wasOld := oldByKey[key]; !wasOld {
			incomingKeys = append(incomingKeys, key)
			changedKeys[key] = disp
		}
	}

	metadataChanged := false
	if oldManifest != nil {
		candHead, e := headBytes(parent.Pointer.Manifest, oldManifest.Profiles, clientRef)
		if e != nil {
			return nil, e
		}
		metadataChanged = !slices.Equal(oldManifest.Assets, assets) || (parentHead != nil && !bytes.Equal(candHead, parentHead))
	}

	counters := Counters{
		DocumentsRead:  docsRead,
		ObjectsRead:    map[string]uint64{},
		ObjectsWritten: map[string]uint64{},
	}

	if parent != nil && len(changedKeys) == 0 && len(removedIDs) == 0 && !configChanged && !metadataChanged {
		return &Plan{
			Parent:    parent,
			Manifest:  *oldManifest,
			Head:      slices.Clone(parentHead),
			Pointer:   parent.Pointer,
			Counters:  counters,
			Unchanged: true,
			DryRun:    options.DryRun,
		}, nil
	}

	if len(oldRecords) > 0 {
		fullOld, fe := tx.ReadRecordsSelective(func(k string) bool {
			if _, rm := removedIDs[k]; rm {
				return true
			}
			_, ch := changedKeys[k]
			return ch
		})
		if fe != nil {
			return nil, fe
		}
		oldRecords = fullOld
		oldByKey = make(map[string]*state.CachedDoc, len(oldRecords))
		survivingOld = survivingOld[:0]
		for i := range oldRecords {
			d := &oldRecords[i]
			oldByKey[d.SourceKey] = d
			if _, ok := liveIDs[d.SourceKey]; ok {
				if _, changed := changedKeys[d.SourceKey]; !changed {
					survivingOld = append(survivingOld, *d)
				}
			}
		}
	}

	var parentRev uint64
	var retainedRevs []uint64
	if parent != nil {
		parentRev = parent.Pointer.Revision
		for _, g := range parent.Pointer.Retained {
			retainedRevs = append(retainedRevs, g.Revision)
		}
	}
	revision, err := state.NextRevision(parentRev)
	if err != nil {
		return nil, err
	}
	nextRegistry, err := registry.Release(revision, removedIDs)
	if err != nil {
		return nil, err
	}
	nextRegistry, assigned, err := nextRegistry.Allocate(incomingKeys, liveIDs, retainedRevs)
	if err != nil {
		return nil, err
	}

	// Pre-validate sort field types before staging any files so sort_type_conflict leaves storage untouched.
	earlySortTypes := map[string]uint8{}
	for _, d := range survivingOld {
		for _, sr := range d.Sorts {
			if prev, ok := earlySortTypes[sr.Field]; ok && prev != sr.Type {
				return nil, index.ErrSortTypeConflict
			}
			earlySortTypes[sr.Field] = sr.Type
		}
	}
	for _, key := range ordered(changedKeys) {
		for _, st := range changedKeys[key].sorts {
			if prev, ok := earlySortTypes[st.field]; ok && prev != st.kind {
				return nil, index.ErrSortTypeConflict
			}
			earlySortTypes[st.field] = st.kind
		}
	}

	var stageDir string
	if !options.DryRun {
		stageDir, err = tx.ResetStaging()
		if err != nil {
			return nil, err
		}
	}

	hasPublic := func(d format.Descriptor) bool {
		st, e := os.Stat(filepath.Join(store.IndexDir(), filepath.FromSlash(d.Path())))
		return e == nil && st.Mode().IsRegular() && st.Size() == int64(d.StoredSize)
	}

	var sinkMu sync.Mutex
	stagedSeen := map[format.Digest]bool{}
	sink := func(o tree.Object) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		role := roleLabel(o.Descriptor.Kind)
		hasPub := hasPublic(o.Descriptor)
		sinkMu.Lock()
		if o.Descriptor.Kind != format.KindFragment && o.Descriptor.Kind != format.KindManifest && o.Descriptor.Kind != format.KindProfileIndex {
			counters.ChunksRecut++
		}
		if hasPub || stagedSeen[o.Descriptor.Digest] {
			sinkMu.Unlock()
			return nil
		}
		stagedSeen[o.Descriptor.Digest] = true
		counters.ObjectsWritten[role]++
		counters.BytesWritten += uint64(len(o.Stored))
		sinkMu.Unlock()
		if options.DryRun {
			return nil
		}
		target := filepath.Join(stageDir, filepath.FromSlash(o.Descriptor.Path()))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, o.Stored, 0o600)
	}

	fieldNames, fieldIdx, err := configuredFields(options.Config)
	if err != nil {
		return nil, err
	}

	useIncrementalMerge := parent != nil && !configChanged

	// Touched IDs and dirty term updates for incremental merge
	touchedByProfile := map[string]map[uint32]bool{}
	dirtyMap := map[string]map[string]*dirtyTermUpdate{} // profile -> TermKey.Text -> *dirtyTermUpdate
	touchDoc := func(prof string, id uint32) {
		if touchedByProfile[prof] == nil {
			touchedByProfile[prof] = map[uint32]bool{}
		}
		touchedByProfile[prof][id] = true
	}
	getDirtyTerm := func(prof, key string, fld uint8) *dirtyTermUpdate {
		if dirtyMap[prof] == nil {
			dirtyMap[prof] = map[string]*dirtyTermUpdate{}
		}
		tk := format.TermKey(key, fld).Text
		u := dirtyMap[prof][tk]
		if u == nil {
			u = &dirtyTermUpdate{key: key, field: fld, additions: map[uint32]format.DocPosting{}}
			dirtyMap[prof][tk] = u
		}
		return u
	}

	if useIncrementalMerge {
		// Removed documents dirty all of their old keys.
		for key := range removedIDs {
			old := oldByKey[key]
			touchDoc(old.Profile, old.DocID)
			for _, fk := range old.FieldKeys {
				if fi, ok := fieldIdx[fk.Field]; ok {
					for _, termKey := range fk.Keys {
						_ = getDirtyTerm(old.Profile, termKey, fi)
					}
				}
			}
		}
		// Modified documents whose profile CHANGED dirty all old keys in their old profile.
		// Same-profile modified documents diff exact per-key Posting hashes after analysis!
	}

	profOccFiles := map[string]*os.File{}
	profOccZlib := map[string]*flate.Writer{}
	profOccWriters := map[string]*bufio.Writer{}
	defer func() {
		for prof, f := range profOccFiles {
			_ = f.Close()
			_ = os.Remove(f.Name())
			delete(profOccFiles, prof)
		}
	}()

	fkPacker := state.NewFieldKeyPacker()
	changedRecords := make([]state.CachedDoc, 0, len(changedKeys))
	spoolIdxWanted := make(map[int]string, len(changedKeys))
	for key, disp := range changedKeys {
		spoolIdxWanted[disp.spoolIdx] = key
	}

	type docTask struct {
		seq int
		key string
		doc Document
	}
	type fieldPostings struct {
		index    uint8
		postings map[string]format.DocPosting
		keys     []string
	}
	type docAnalysed struct {
		seq      int
		key      string
		docID    uint32
		profName string
		da       index.DocumentAnalysis
		fws      []format.FieldWords
		fps      []fieldPostings
		fks      []format.FieldKeys
		occBytes []byte
		err      error
	}

	workers := min(max(runtime.GOMAXPROCS(0), 1), 4)
	subCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()
	tasks := make(chan docTask, workers*2)
	doneCh := make(chan docAnalysed, workers*2)
	var wwg sync.WaitGroup
	for range workers {
		wwg.Add(1)
		go func() {
			defer wwg.Done()
			var keysScratch []string
			for task := range tasks {
				if e := subCtx.Err(); e != nil {
					doneCh <- docAnalysed{seq: task.seq, err: e}
					continue
				}
				docID := assigned[task.key]
				profName := analysis.ProfileFor(task.doc.Extraction.Language).Name
				da, e := index.AnalyseDocument(subCtx, profName, options.Config.Metadata, index.Document{
					ID:         docID,
					URL:        task.doc.URL,
					Title:      task.doc.Title,
					Extraction: task.doc.Extraction,
				})
				if e != nil {
					doneCh <- docAnalysed{seq: task.seq, err: e}
					continue
				}
				fws := make([]format.FieldWords, 0, len(da.Fields))
				var fps []fieldPostings
				if useIncrementalMerge {
					fps = make([]fieldPostings, 0, len(da.Fields))
				}
				fks := make([]format.FieldKeys, 0, len(da.Fields))
				var occBytes []byte
				if !useIncrementalMerge && len(task.doc.Extraction.Tokens) > 0 {
					occBytes = make([]byte, 0, len(task.doc.Extraction.Tokens)*16)
				}
				var fieldErr error
				for i := range da.Fields {
					f := &da.Fields[i]
					fi, ok := fieldIdx[f.Name]
					if !ok {
						fieldErr = invalid("analysed field outside selection")
						break
					}
					fws = append(fws, format.FieldWords{Field: fi, Words: f.Analysis.WordCount})
					if useIncrementalMerge {
						postingsByKey, keys, pe := index.AssembleDocumentPostings(docID, f.Analysis)
						if pe != nil {
							fieldErr = pe
							break
						}
						fks = append(fks, format.FieldKeys{Field: f.Name, Keys: keys})
						fps = append(fps, fieldPostings{index: fi, postings: postingsByKey, keys: keys})
					} else {
						keysScratch = keysScratch[:0]
						for _, term := range f.Analysis.Terms {
							keysScratch = append(keysScratch, term.Key)
						}
						slices.Sort(keysScratch)
						keysScratch = slices.Compact(keysScratch)
						fks = append(fks, format.FieldKeys{Field: f.Name, Keys: slices.Clone(keysScratch)})
						occBytes = appendFieldOccurrencesBinary(occBytes, docID, fi, f.Analysis)
					}
					f.Analysis.Terms = nil
				}
				da.Fields = nil
				doneCh <- docAnalysed{
					seq:      task.seq,
					key:      task.key,
					docID:    docID,
					profName: profName,
					da:       da,
					fws:      fws,
					fps:      fps,
					fks:      fks,
					occBytes: occBytes,
					err:      fieldErr,
				}
			}
		}()
	}

	var consumeErr error
	consumeDone := make(chan struct{})
	go func() {
		defer close(consumeDone)
		pendingRes := map[int]docAnalysed{}
		expect := 0
		for res := range doneCh {
			if consumeErr != nil {
				continue
			}
			if res.err != nil {
				consumeErr = res.err
				cancelWorkers()
				continue
			}
			pendingRes[res.seq] = res
			for {
				cur, ok := pendingRes[expect]
				if !ok {
					break
				}
				delete(pendingRes, expect)
				expect++
				counters.DocumentsAnalysed++
				if e := sink(cur.da.Fragment); e != nil {
					consumeErr = e
					cancelWorkers()
					break
				}
				if useIncrementalMerge {
					touchDoc(cur.profName, cur.docID)
					if old := oldByKey[cur.key]; old != nil {
						touchDoc(old.Profile, old.DocID)
						for _, fk := range old.FieldKeys {
							if fi, ok := fieldIdx[fk.Field]; ok {
								for _, tk := range fk.Keys {
									_ = getDirtyTerm(old.Profile, tk, fi)
								}
							}
						}
					}
					for _, fp := range cur.fps {
						for _, k := range fp.keys {
							u := getDirtyTerm(cur.profName, k, fp.index)
							u.additions[cur.docID] = fp.postings[k]
						}
					}
				} else if len(cur.occBytes) > 0 {
					bw := profOccWriters[cur.profName]
					if bw == nil {
						tf, te := os.CreateTemp(scratchDir, "prof-occ-"+cur.profName+"-*")
						if te != nil {
							consumeErr = te
							cancelWorkers()
							break
						}
						zw, ze := flate.NewWriter(tf, flate.BestSpeed)
						if ze != nil {
							_ = tf.Close()
							_ = os.Remove(tf.Name())
							consumeErr = ze
							cancelWorkers()
							break
						}
						profOccFiles[cur.profName] = tf
						profOccZlib[cur.profName] = zw
						bw = bufio.NewWriterSize(zw, 256<<10)
						profOccWriters[cur.profName] = bw
					}
					if _, we := bw.Write(cur.occBytes); we != nil {
						consumeErr = we
						cancelWorkers()
						break
					}
				}
				disp := changedKeys[cur.key]
				rec := state.CachedDoc{
					SourceKey:   cur.key,
					DocID:       cur.docID,
					URL:         disp.url,
					Profile:     cur.profName,
					Fingerprint: disp.fp,
					Fragment:    cur.da.Contribution.Fragment,
					FieldWords:  cur.fws,
					Filters:     cur.da.Contribution.Filters,
					Sorts:       cur.da.Contribution.Sorts,
				}
				if pe := fkPacker.Pack(&rec, cur.fks); pe != nil {
					consumeErr = pe
					cancelWorkers()
					break
				}
				changedRecords = append(changedRecords, rec)
			}
		}
	}()

	taskSeq := 0
	iterErr := docSpool.iter(func(idx int, doc Document) error {
		key, wanted := spoolIdxWanted[idx]
		if !wanted {
			return nil
		}
		mySeq := taskSeq
		taskSeq++
		select {
		case <-subCtx.Done():
			return subCtx.Err()
		case tasks <- docTask{seq: mySeq, key: key, doc: doc}:
			return nil
		}
	})
	if iterErr != nil {
		cancelWorkers()
	}
	close(tasks)
	wwg.Wait()
	close(doneCh)
	<-consumeDone
	docSpool.close()
	if iterErr != nil && consumeErr == nil {
		return nil, iterErr
	}
	if consumeErr != nil {
		return nil, consumeErr
	}

	for prof, bw := range profOccWriters {
		if err := bw.Flush(); err != nil {
			return nil, err
		}
		if err := profOccZlib[prof].Close(); err != nil {
			return nil, err
		}
	}
	clear(profOccWriters)
	clear(profOccZlib)
	fkPacker.Finish()

	oldRecords = nil
	oldByKey = nil
	dispositions = nil
	urlOwners = nil
	spoolIdxWanted = nil
	assigned = nil

	allLive := append(survivingOld, changedRecords...)
	survivingOld = nil
	changedRecords = nil
	slices.SortFunc(allLive, func(a, b state.CachedDoc) int { return strings.Compare(a.SourceKey, b.SourceKey) })

	// Stream candidate records.bin to scratch now so FieldKeys/packedFK/vocab can be
	// released before external term sorting and profile collection assembly.
	var scratchRecordsPath string
	if !options.DryRun {
		rf, re := os.CreateTemp(scratchDir, "cand-records-*")
		if re != nil {
			return nil, re
		}
		scratchRecordsPath = rf.Name()
		defer func() { _ = os.Remove(scratchRecordsPath) }()
		encErr := state.EncodeRecordsTo(rf, allLive)
		closeErr := rf.Close()
		if encErr != nil {
			return nil, encErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	for i := range allLive {
		allLive[i].DropFieldKeys()
	}
	fkPacker = nil

	// Group live documents by profile and sort each profile's docs by DocID!
	byProfile := map[string][]state.CachedDoc{}
	for _, doc := range allLive {
		byProfile[doc.Profile] = append(byProfile[doc.Profile], doc)
	}
	allLive = nil
	activeProfiles := ordered(byProfile)
	for _, p := range activeProfiles {
		docs := byProfile[p]
		slices.SortFunc(docs, func(a, b state.CachedDoc) int {
			if a.DocID < b.DocID {
				return -1
			}
			if a.DocID > b.DocID {
				return 1
			}
			return 0
		})
	}

	parentProfiles := map[string]format.ProfileIndex{}
	if oldManifest != nil {
		for _, pref := range oldManifest.Profiles {
			if pRaw, pe := store.FetchPublic(ctx, pref.Index); pe == nil {
				if pRec, de := format.DecodeRecord(pRaw, pref.Index, format.Context{Profile: pref.Name}); de == nil {
					parentProfiles[pref.Name] = *pRec.(*format.ProfileIndex)
				}
			}
		}
	}

	var termRoots map[string]format.Root
	if useIncrementalMerge {
		dirtyLists := make(map[string][]*dirtyTermUpdate, len(dirtyMap))
		for prof, m := range dirtyMap {
			list := make([]*dirtyTermUpdate, 0, len(m))
			for _, u := range m {
				list = append(list, u)
			}
			dirtyLists[prof] = list
		}
		dirtyMap = nil
		termRoots, err = mergeParentProfileTerms(
			ctx,
			activeProfiles,
			parentProfiles,
			touchedByProfile,
			dirtyLists,
			store.FetchPublic,
			hasPublic,
			sink,
		)
		dirtyLists = nil
		if err != nil {
			return nil, err
		}
	} else {
		termRoots = make(map[string]format.Root, len(activeProfiles))
		for _, prof := range activeProfiles {
			f := profOccFiles[prof]
			if f == nil {
				termRoots[prof] = format.Root{Role: format.RoleTerms}
				continue
			}
			if _, e := f.Seek(0, io.SeekStart); e != nil {
				return nil, e
			}
			zr := flate.NewReader(f)
			dec := newFieldOccurrencesReader(bufio.NewReaderSize(zr, 256<<10))
			root, e := index.BuildTermsSorted(ctx, prof, scratchDir, 65536, dec.next, sink)
			_ = zr.Close()
			_ = f.Close()
			_ = os.Remove(f.Name())
			delete(profOccFiles, prof)
			if e != nil {
				return nil, e
			}
			termRoots[prof] = root
		}
	}

	// Build ProfileIndex (Pages, Fields, Filters, Sorts, Terms) for each active profile.
	globalSortTypes := map[string]uint8{}
	manifestProfiles := make([]format.ProfileRef, 0, len(activeProfiles))
	for _, profName := range activeProfiles {
		docs := byProfile[profName]
		delete(byProfile, profName)
		pref, e := buildProfileCollections(ctx, profName, fieldNames, docs, termRoots[profName], parentProfiles[profName], touchedByProfile[profName], store.FetchPublic, hasPublic, sink, globalSortTypes)
		if e != nil {
			return nil, e
		}
		manifestProfiles = append(manifestProfiles, pref)
	}

	manifest := format.Manifest{
		Lineage:  lineage,
		Revision: revision,
		Analyser: format.Analyser,
		Ranking:  format.Ranking,
		Assets:   assets,
		Profiles: manifestProfiles,
	}
	manifestStored, manifestDesc, err := format.Encode(manifest)
	if err != nil {
		return nil, err
	}
	if manifestDesc.StoredSize > format.MaxManifestStoredSize {
		return nil, invalid("stored manifest exceeds 1 MiB")
	}
	manifestObj := tree.Object{Descriptor: manifestDesc, Stored: manifestStored}
	counters.ObjectsWritten["manifest"]++
	counters.BytesWritten += uint64(len(manifestStored))

	headRaw, err := headBytes(manifestDesc, manifestProfiles, clientRef)
	if err != nil {
		return nil, err
	}
	headTag := hashBytes(headRaw)
	nowUTC := time.Now().UTC().Format(time.RFC3339Nano)

	var retained []state.Generation
	if parent != nil {
		retained = slices.Clone(parent.Pointer.Retained)
	}
	retained = append(retained, state.Generation{
		Revision:    revision,
		Manifest:    manifestDesc,
		PublishedAt: nowUTC,
	})

	ptr := state.Pointer{
		Schema:   state.PointerSchema,
		Lineage:  lineage,
		Revision: revision,
		Analyser: format.Analyser,
		Config:   options.Config,
		Manifest: manifestDesc,
		HeadTag:  headTag,
		Retained: retained,
	}
	if err := ptr.Validate(true); err != nil {
		return nil, err
	}

	plan := &Plan{
		Parent:         parent,
		Manifest:       manifest,
		ManifestObject: manifestObj,
		Head:           headRaw,
		Pointer:        ptr,
		ClientFiles:    newClientFiles,
		Counters:       counters,
		DryRun:         options.DryRun,
	}

	if !options.DryRun {
		if err := os.MkdirAll(filepath.Join(stageDir, "manifests"), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(stageDir, filepath.FromSlash(manifestDesc.Path())), manifestStored, 0o600); err != nil {
			return nil, err
		}
		if err := tx.WriteCandidateIDs(nextRegistry); err != nil {
			return nil, err
		}
		rf, err := os.Open(scratchRecordsPath)
		if err != nil {
			return nil, err
		}
		wErr := tx.WriteCandidateRecordsFrom(rf)
		_ = rf.Close()
		_ = os.Remove(scratchRecordsPath)
		if wErr != nil {
			return nil, wErr
		}
		candSnap, err := tx.WriteCandidate(ptr)
		if err != nil {
			return nil, err
		}
		plan.CandidateSnap = candSnap
		parentDigest := format.Digest("")
		if parent != nil {
			parentDigest = parent.Digest
		}
		meta := savedPlanMeta{
			Schema:        planMetaSchema,
			ParentDigest:  parentDigest,
			CandidateSnap: candSnap.Digest,
			Manifest:      manifestDesc,
			Head:          headRaw,
			ClientFiles:   newClientFiles,
			Counters:      counters,
		}
		metaBytes, err := json.Marshal(meta)
		if err != nil {
			return nil, err
		}
		if err := tx.WritePlan(metaBytes); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

// LoadSavedPlan reopens the prepared candidate saved by a separate `tsuri prepare` run.
func LoadSavedPlan(ctx context.Context, store *state.Store) (*Plan, []byte, error) {
	raw, err := store.ReadPlan(ctx)
	if err != nil || raw == nil {
		return nil, nil, err
	}
	var meta savedPlanMeta
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Schema != planMetaSchema {
		return nil, nil, invalid("invalid saved preparation plan")
	}
	parent, err := store.Root(ctx)
	if err != nil {
		return nil, nil, err
	}
	parentDigest := format.Digest("")
	if parent != nil {
		parentDigest = parent.Digest
	}
	if meta.ParentDigest != parentDigest {
		return nil, nil, &state.Error{Code: state.CodeConflict, Message: "saved plan parent differs from published root"}
	}
	if meta.Unchanged {
		return &Plan{Parent: parent, Unchanged: true, Counters: meta.Counters}, raw, nil
	}
	cand, err := store.Candidate(ctx)
	if err != nil {
		return nil, nil, err
	}
	if cand == nil || cand.Digest != meta.CandidateSnap {
		return nil, nil, &state.Error{Code: state.CodeConflict, Message: "saved plan differs from candidate snapshot"}
	}
	manifestPath := filepath.Join(store.Dir(), "staging", filepath.FromSlash(meta.Manifest.Path()))
	manifestStored, err := os.ReadFile(manifestPath)
	if err != nil {
		// Might already be in IndexDir if resuming after objects-written!
		manifestStored, err = store.FetchPublic(ctx, meta.Manifest)
		if err != nil {
			return nil, nil, &state.Error{Code: state.CodeCorruptState, Message: "saved plan manifest missing", Cause: err}
		}
	}
	rec, err := format.DecodeRecord(manifestStored, meta.Manifest, format.Context{})
	if err != nil {
		return nil, nil, err
	}
	return &Plan{
		Parent:         parent,
		Manifest:       *rec.(*format.Manifest),
		ManifestObject: tree.Object{Descriptor: meta.Manifest, Stored: manifestStored},
		Head:           meta.Head,
		Pointer:        cand.Pointer,
		CandidateSnap:  *cand,
		ClientFiles:    meta.ClientFiles,
		Counters:       meta.Counters,
	}, raw, nil
}

func buildProfileCollections(
	ctx context.Context,
	profName string,
	fieldNames []string,
	docs []state.CachedDoc,
	termsRoot format.Root,
	parent format.ProfileIndex,
	touchedIDs map[uint32]bool,
	fetchPublic tree.Fetch,
	hasPublic func(format.Descriptor) bool,
	sink func(tree.Object) error,
	globalSortTypes map[string]uint8,
) (format.ProfileRef, error) {
	pageInputs := make([]index.PageInput, len(docs))
	filterDocs := make([]index.FilterDocument, 0, len(docs))
	sortRows := map[string][]format.SortRow{}
	for i, d := range docs {
		words := make([]uint32, len(fieldNames))
		present := make([]bool, len(fieldNames))
		for _, fw := range d.FieldWords {
			if int(fw.Field) < len(words) {
				words[fw.Field] = fw.Words
				present[fw.Field] = true
			}
		}
		pageInputs[i] = index.PageInput{
			ID:       d.DocID,
			URL:      d.URL,
			Fragment: d.Fragment,
			Words:    words,
			Present:  present,
		}
		if len(d.Filters) > 0 {
			fm := make(map[string][]string, len(d.Filters))
			for _, f := range d.Filters {
				fm[f.Field] = f.Values
			}
			filterDocs = append(filterDocs, index.FilterDocument{ID: d.DocID, Filters: fm})
		}
		for _, sr := range d.Sorts {
			if prevType, exists := globalSortTypes[sr.Field]; exists && prevType != sr.Type {
				return format.ProfileRef{}, index.ErrSortTypeConflict
			}
			globalSortTypes[sr.Field] = sr.Type
			sortRows[sr.Field] = append(sortRows[sr.Field], format.SortRow{DocDelta: d.DocID, Value: sr.Value})
		}
	}

	var pagesReuse *tree.ReusePolicy
	if parent.Name == profName && hasPublic != nil && len(parent.Pages.Entries) > 0 {
		var dirtyIDs []uint32
		for id := range touchedIDs {
			dirtyIDs = append(dirtyIDs, id)
		}
		slices.Sort(dirtyIDs)
		if entries, e := tree.LevelOneEntries(ctx, fetchPublic, index.PagesCollection(profName), parent.Pages); e == nil && len(entries) > 0 {
			pagesReuse = &tree.ReusePolicy{
				ParentEntries: entries,
				DirtyRange: func(low, high format.Key) bool {
					i, _ := slices.BinarySearch(dirtyIDs, low.ID)
					return i < len(dirtyIDs) && dirtyIDs[i] <= high.ID
				},
				ObjectExists: hasPublic,
			}
		}
	}
	pagesLayout, err := index.BuildPagesLayout(ctx, profName, fieldNames, pageInputs, pagesReuse, sink)
	if err != nil {
		return format.ProfileRef{}, err
	}

	fltRes, err := index.BuildFilters(ctx, profName, filterDocs)
	if err != nil {
		return format.ProfileRef{}, err
	}
	for _, o := range fltRes.Objects {
		if err := sink(o); err != nil {
			return format.ProfileRef{}, err
		}
	}

	var sortRoots []format.SortRoot
	for _, field := range ordered(sortRows) {
		kind := globalSortTypes[field]
		sc := tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: profName, Field: field}, SortType: kind}
		rows := sortRows[field]
		rIdx := 0
		srRoot, e := tree.BuildStream(ctx, sc, func() (tree.Item, bool, error) {
			if rIdx >= len(rows) {
				return tree.Item{}, false, nil
			}
			it, ie := sc.TrustedItem(rows[rIdx])
			rIdx++
			return it, ie == nil, ie
		}, sink)
		if e != nil {
			return format.ProfileRef{}, e
		}
		sortRoots = append(sortRoots, format.SortRoot{Field: field, Type: kind, Root: srRoot})
	}
	if sortRoots == nil {
		sortRoots = []format.SortRoot{}
	}

	pi := format.ProfileIndex{
		Analyser:   format.Analyser,
		Ranking:    format.Ranking,
		Name:       profName,
		Documents:  uint32(len(docs)),
		Fields:     pagesLayout.Fields,
		Terms:      termsRoot,
		Filters:    fltRes.Root,
		Pages:      pagesLayout.Root,
		Sorts:      sortRoots,
		DocDeltas:  pagesLayout.DocDeltas,
		URLRanks:   pagesLayout.URLRanks,
		FieldWords: pagesLayout.FieldWords,
	}
	piStored, piDesc, err := format.Encode(pi)
	if err != nil {
		return format.ProfileRef{}, err
	}
	if err := sink(tree.Object{Descriptor: piDesc, Stored: piStored}); err != nil {
		return format.ProfileRef{}, err
	}
	return format.ProfileRef{Name: profName, Documents: pi.Documents, Index: piDesc}, nil
}

func roleLabel(k format.Kind) string {
	switch k {
	case format.KindManifest:
		return "manifest"
	case format.KindProfileIndex:
		return "profile_index"
	case format.KindNode:
		return "node"
	case format.KindTermLeaf:
		return "terms"
	case format.KindPostingChunk:
		return "postings"
	case format.KindFilterLeaf:
		return "filters"
	case format.KindMemberChunk:
		return "members"
	case format.KindSortLeaf:
		return "sorts"
	case format.KindFragment:
		return "fragments"
	case format.KindPageLeaf:
		return "pages"
	default:
		return fmt.Sprintf("kind_%d", k)
	}
}
