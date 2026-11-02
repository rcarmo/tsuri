package publish

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

const gcPlanSchema = "tsuri-gc-plan-2"

type GCOptions struct {
	Now              time.Time
	Retention        time.Duration
	SnapshotLifetime time.Duration
	CacheGrace       time.Duration
	Retain           []format.Digest
}
type GCPolicy struct {
	Now              string          `json:"now"`
	Retention        int64           `json:"retention"`
	SnapshotLifetime int64           `json:"snapshot_lifetime"`
	CacheGrace       int64           `json:"cache_grace"`
	Retain           []format.Digest `json:"retain"`
}
type GCPlan struct {
	Schema       string          `json:"schema"`
	Pointer      format.Digest   `json:"pointer"`
	Candidate    format.Digest   `json:"candidate"`
	Policy       GCPolicy        `json:"policy"`
	Cutoff       string          `json:"cutoff"`
	Retained     []uint64        `json:"retained"`
	Expired      []uint64        `json:"expired"`
	HostPaths    []string        `json:"host_paths"`
	PrivatePaths []string        `json:"private_paths"`
	Intervals    []format.Digest `json:"intervals"`
}

func policy(o GCOptions) (GCPolicy, string, error) {
	invalid := func() (GCPolicy, string, error) {
		return GCPolicy{}, "", protocolError("invalid_retention", "invalid GC time, retention, lifetime, grace or pin", nil)
	}
	if o.Now.IsZero() || o.Retention <= 0 || o.SnapshotLifetime < 0 || o.CacheGrace < 0 || int64(o.SnapshotLifetime) > math.MaxInt64-int64(o.CacheGrace) || o.Retention <= o.SnapshotLifetime+o.CacheGrace {
		return invalid()
	}
	now := o.Now.UTC().Format(time.RFC3339Nano)
	if _, e := time.Parse(time.RFC3339Nano, now); e != nil {
		return invalid()
	}
	pins := append([]format.Digest{}, o.Retain...)
	slices.Sort(pins)
	pins = slices.Compact(pins)
	for _, pin := range pins {
		if !pin.Valid() {
			return invalid()
		}
	}
	cutoff := o.Now.Add(-o.Retention).UTC().Format(time.RFC3339Nano)
	if _, e := time.Parse(time.RFC3339Nano, cutoff); e != nil {
		return invalid()
	}
	return GCPolicy{Now: now, Retention: int64(o.Retention), SnapshotLifetime: int64(o.SnapshotLifetime), CacheGrace: int64(o.CacheGrace), Retain: pins}, cutoff, nil
}
func options(p GCPolicy) (GCOptions, error) {
	now, e := time.Parse(time.RFC3339Nano, p.Now)
	if e != nil {
		return GCOptions{}, e
	}
	return GCOptions{Now: now, Retention: time.Duration(p.Retention), SnapshotLifetime: time.Duration(p.SnapshotLifetime), CacheGrace: time.Duration(p.CacheGrace), Retain: p.Retain}, nil
}

type gcSource struct {
	Root, Candidate *state.Snapshot
	Journal         *state.Journal
	Intent          *state.GCIntent
}

func readGCSource(ctx context.Context, s *state.Store) (result gcSource, err error) {
	if result.Root, err = s.Root(ctx); err != nil {
		return
	}
	if result.Candidate, err = s.Candidate(ctx); err != nil {
		return
	}
	if result.Journal, err = s.Journal(ctx); err != nil {
		return
	}
	result.Intent, err = s.GC(ctx)
	return
}
func pointerDigest(s *state.Snapshot) format.Digest {
	if s == nil {
		return ""
	}
	return s.Digest
}
func scanIntervals(ctx context.Context, fetch tree.Fetch, p *state.Snapshot) ([]format.IntervalRow, map[format.Digest]bool, error) {
	rows := []format.IntervalRow{}
	book := map[format.Digest]bool{}
	if p == nil {
		return rows, book, nil
	}
	c := privateTree(format.RoleIntervals)
	root := p.Pointer.Intervals.Native()
	delta, e := tree.Diff(ctx, fetch, c, format.Root{Role: format.RoleIntervals}, root)
	if e != nil {
		return nil, nil, e
	}
	for _, d := range delta.Added {
		book[d.Digest] = true
	}
	e = tree.Walk(ctx, fetch, c, root, nil, func(item tree.Item) (bool, error) {
		value, err := c.Value(item)
		if err != nil {
			return false, err
		}
		row := value.(format.IntervalRow)
		if book[row.Digest] {
			return false, protocolError(state.CodeCorruptState, "interval bookkeeping is an interval member", nil)
		}
		for _, interval := range row.Intervals {
			if interval.Added > p.Pointer.Revision || interval.Released > p.Pointer.Revision {
				return false, protocolError(state.CodeCorruptState, "interval exceeds its pointer revision", nil)
			}
		}
		rows = append(rows, row)
		return true, nil
	})
	return rows, book, e
}
func containsRevision(row format.IntervalRow, revision uint64) bool {
	for _, interval := range row.Intervals {
		if interval.Added <= revision && (interval.Released == 0 || revision < interval.Released) {
			return true
		}
	}
	return false
}
func gcManifest(ctx context.Context, s *state.Store, d format.Descriptor, lineage string, revision uint64) (*format.Manifest, error) {
	raw, e := s.Fetch(ctx, d)
	if e != nil {
		return nil, e
	}
	record, e := format.DecodeRecord(raw, d, format.Context{})
	if e != nil {
		return nil, e
	}
	m, ok := record.(*format.Manifest)
	if !ok || m.Lineage != lineage || m.Revision != revision {
		return nil, protocolError(state.CodeCorruptState, "retained manifest identity differs", nil)
	}
	return m, nil
}
func makeGC(ctx context.Context, s *state.Store, o GCOptions, source gcSource) (*GCPlan, error) {
	policy, cutoff, e := policy(o)
	if e != nil {
		return nil, e
	}
	if source.Intent != nil && source.Intent.Phase == "active" {
		return nil, protocolError(state.CodeBlocked, "GC intent requires its validated plan", nil)
	}
	p := &GCPlan{Schema: gcPlanSchema, Pointer: pointerDigest(source.Root), Candidate: pointerDigest(source.Candidate), Policy: policy, Cutoff: cutoff, Retained: []uint64{}, Expired: []uint64{}, HostPaths: []string{}, PrivatePaths: []string{}, Intervals: []format.Digest{}}
	cutoffTime, _ := time.Parse(time.RFC3339Nano, cutoff)
	manifests := map[format.Digest]bool{}
	protected := map[format.Digest]bool{}
	liveAssets := map[string]bool{}
	expiredAssets := map[string]bool{}
	assetIdentities := map[string]format.Asset{}
	assets := func(m *format.Manifest, keep bool) error {
		if len(m.Assets) > 0 && o.SnapshotLifetime < format.ClientSnapshotLifetime {
			return protocolError("invalid_retention", "browser snapshot lifetime is below ten minutes", nil)
		}
		for _, asset := range m.Assets {
			if old, ok := assetIdentities[asset.Path]; ok && old != asset {
				return protocolError(state.CodeCorruptState, "retained asset path changes immutable bytes", nil)
			}
			assetIdentities[asset.Path] = asset
			if keep {
				liveAssets[asset.Path] = true
			} else {
				expiredAssets[asset.Path] = true
			}
		}
		return nil
	}
	if source.Root != nil {
		for _, generation := range source.Root.Pointer.Retained {
			m, e := gcManifest(ctx, s, generation.Manifest, source.Root.Pointer.Lineage, generation.Revision)
			if e != nil {
				return nil, e
			}
			manifests[generation.Manifest.Digest] = true
			ended, _ := time.Parse(time.RFC3339Nano, generation.SupersededAt)
			keep := generation.Revision == source.Root.Pointer.Revision || generation.SupersededAt == "" || ended.After(cutoffTime) || slices.Contains(policy.Retain, generation.Manifest.Digest) || (source.Journal != nil && source.Journal.ParentManifest == generation.Manifest.Digest)
			if keep {
				p.Retained = append(p.Retained, generation.Revision)
				protected[generation.Manifest.Digest] = true
			} else {
				p.Expired = append(p.Expired, generation.Revision)
			}
			if e = assets(m, keep); e != nil {
				return nil, e
			}
		}
	}
	rows, book, e := scanIntervals(ctx, s.Fetch, source.Root)
	if e != nil {
		return nil, e
	}
	for digest := range book {
		protected[digest] = true
	}
	candidateRows, candidateBook, e := scanIntervals(ctx, s.Fetch, source.Candidate)
	if e != nil {
		return nil, e
	}
	for digest := range candidateBook {
		protected[digest] = true
	}
	if source.Candidate != nil {
		candidate := source.Candidate.Pointer
		m, e := gcManifest(ctx, s, candidate.Manifest, candidate.Lineage, candidate.Revision)
		if e != nil {
			return nil, e
		}
		protected[candidate.Manifest.Digest] = true
		if e = assets(m, true); e != nil {
			return nil, e
		}
		for _, row := range candidateRows {
			if containsRevision(row, candidate.Revision) {
				protected[row.Digest] = true
			}
		}
	}
	for _, row := range rows {
		for _, revision := range p.Retained {
			if containsRevision(row, revision) {
				protected[row.Digest] = true
				break
			}
		}
	}
	host := map[string]bool{}
	private := map[format.Digest]bool{}
	for _, row := range rows {
		if protected[row.Digest] {
			continue
		}
		p.Intervals = append(p.Intervals, row.Digest)
		private[row.Digest] = true
		prefix := "objects/"
		if manifests[row.Digest] {
			prefix = "manifests/"
		}
		host[prefix+string(row.Digest)+".cbor.gz"] = true
	}
	for name := range expiredAssets {
		if !liveAssets[name] {
			host[name] = true
		}
	}
	// Target bookkeeping is deterministic and may already exist after an
	// interrupted installation before the intent. Do not reclassify it as an
	// unrelated orphan when reproducing the same plan.
	_, targetObjects, e := gcTarget(ctx, s.Fetch, source.Root, p)
	if e != nil {
		return nil, e
	}
	future := map[format.Digest]bool{}
	for _, object := range targetObjects {
		protected[object.Descriptor.Digest] = true
		future[object.Descriptor.Digest] = true
	}
	inventory, e := s.Inventory(ctx)
	if e != nil {
		return nil, e
	}
	present := map[format.Digest]bool{}
	for _, digest := range inventory {
		present[digest] = true
		if !protected[digest] {
			private[digest] = true
		}
	}
	for digest := range protected {
		if !present[digest] && !future[digest] {
			return nil, protocolError(state.CodeCorruptState, "protected private object is missing", nil)
		}
	}
	for digest := range private {
		p.PrivatePaths = append(p.PrivatePaths, "objects/"+string(digest)+".cbor.gz")
	}
	for name := range host {
		p.HostPaths = append(p.HostPaths, name)
	}
	slices.Sort(p.PrivatePaths)
	slices.Sort(p.HostPaths)
	slices.Sort(p.Intervals)
	return p, nil
}

// PlanGC reads interval membership, manifest assets and the private inventory.
// It neither settles nor creates a store, and performs no host I/O.
func PlanGC(ctx context.Context, s *state.Store, o GCOptions) (plan *GCPlan, err error) {
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, invalid("GC planning requires a store")
	}
	source, e := readGCSource(ctx, s)
	if e != nil {
		return nil, e
	}
	plan, err = makeGC(ctx, s, o, source)
	after, e := readGCSource(ctx, s)
	if e != nil {
		return nil, e
	}
	if !sameJSON(source, after) {
		return nil, protocolError(state.CodeConflict, "GC planning source changed", nil)
	}
	if err != nil {
		return nil, err
	}
	return plan, nil
}
func gcTarget(ctx context.Context, fetch tree.Fetch, source *state.Snapshot, p *GCPlan) (*state.Pointer, []tree.Object, error) {
	if source == nil {
		return nil, nil, nil
	}
	next := source.Pointer
	next.Retained = []state.Generation{}
	for _, generation := range source.Pointer.Retained {
		if slices.Contains(p.Retained, generation.Revision) {
			next.Retained = append(next.Retained, generation)
		}
	}
	changes := make([]tree.Mutation, len(p.Intervals))
	for i, digest := range p.Intervals {
		changes[i] = tree.Mutation{Key: format.DigestKey(digest)}
	}
	result, e := tree.Edit(ctx, fetch, privateTree(format.RoleIntervals), next.Intervals.Native(), changes)
	if e != nil {
		return nil, nil, e
	}
	next.Intervals = state.Root(result.Root)
	if e = next.Validate(true); e != nil {
		return nil, nil, e
	}
	return &next, result.Objects, nil
}
func targetDigest(pointer *state.Pointer) (format.Digest, error) {
	if pointer == nil {
		return "", nil
	}
	raw, e := state.EncodePointer(*pointer)
	if e != nil {
		return "", e
	}
	return hash(raw), nil
}
func planDigest(p *GCPlan) (format.Digest, error) {
	raw, e := json.Marshal(p)
	if e != nil {
		return "", e
	}
	return hash(raw), nil
}
func gcBlocked(j *state.Journal) bool {
	return j != nil && j.Phase != state.PhasePrepared && j.Phase != state.PhaseObjectsVerified
}

// CollectGarbage validates a fresh plan before persisting its retry identity.
// Retries require that exact validated plan and unchanged pointer/candidate.
func CollectGarbage(ctx context.Context, s *state.Store, h Host, p *GCPlan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || h == nil || p == nil {
		return invalid("collection requires store, host and plan")
	}
	deleter, ok := h.(Deleter)
	if !ok {
		return protocolError("delete", "host has no deletion capability", nil)
	}
	owned := *p
	owned.Policy.Retain = slices.Clone(p.Policy.Retain)
	owned.Retained = slices.Clone(p.Retained)
	owned.Expired = slices.Clone(p.Expired)
	owned.HostPaths = slices.Clone(p.HostPaths)
	owned.PrivatePaths = slices.Clone(p.PrivatePaths)
	owned.Intervals = slices.Clone(p.Intervals)
	p = &owned
	return s.WithLock(ctx, func(tx *state.Locked) error {
		source, e := readGCSource(ctx, s)
		if e != nil {
			return e
		}
		if gcBlocked(source.Journal) {
			return protocolError(state.CodeBlocked, "publication requires recovery or commit before GC", nil)
		}
		digest, e := planDigest(p)
		if e != nil {
			return e
		}
		retry := source.Intent != nil && source.Intent.Phase == "active"
		if source.Intent != nil && source.Intent.Plan == digest && source.Intent.Phase == "complete" && pointerDigest(source.Root) == source.Intent.Target && pointerDigest(source.Candidate) == source.Intent.Candidate {
			return nil
		}
		if retry {
			if source.Intent.Plan != digest || pointerDigest(source.Root) != source.Intent.Source || pointerDigest(source.Candidate) != source.Intent.Candidate {
				return protocolError(state.CodeConflict, "GC retry identity differs", nil)
			}
		} else {
			o, e := options(p.Policy)
			if e != nil {
				return protocolError(state.CodeConflict, "GC policy is invalid", e)
			}
			expected, e := makeGC(ctx, s, o, source)
			if e != nil {
				return protocolError(state.CodeConflict, "GC plan cannot be reproduced", e)
			}
			if !sameJSON(p, expected) {
				return protocolError(state.CodeConflict, "GC snapshots policy or worklists differ", nil)
			}
		}
		next, objects, e := gcTarget(ctx, tx.Fetch, source.Root, p)
		if e != nil {
			return e
		}
		target, e := targetDigest(next)
		if e != nil {
			return e
		}
		intent := state.GCIntent{Schema: state.GCSchema, Plan: digest, Source: p.Pointer, Target: target, Candidate: p.Candidate, Phase: "active"}
		if retry && intent != *source.Intent {
			return protocolError(state.CodeConflict, "GC retry target differs", nil)
		}
		if !retry && len(p.HostPaths)+len(p.PrivatePaths) == 0 && target == p.Pointer {
			return nil
		}
		for _, object := range objects {
			if e = tx.PutObject(object.Stored, object.Descriptor); e != nil {
				return e
			}
		}
		if source.Journal != nil {
			if e = tx.ClearJournal(); e != nil {
				return e
			}
		}
		if e = tx.BeginGC(intent); e != nil {
			return e
		}
		for _, name := range p.HostPaths {
			if e = ctx.Err(); e != nil {
				return e
			}
			if e = deleter.Delete(ctx, name); e != nil {
				return protocolError("delete", "host object deletion failed", e)
			}
		}
		for _, name := range p.PrivatePaths {
			digest := format.Digest(strings.TrimSuffix(strings.TrimPrefix(name, "objects/"), ".cbor.gz"))
			if e = tx.DeleteObject(digest); e != nil {
				return protocolError("delete", "private object deletion failed", e)
			}
		}
		return tx.FinishGC(next)
	})
}
