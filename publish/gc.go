package publish

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/internal/publicfs"
	"gitea.local/rcarmo/tsuri/state"
)

const DefaultKeepGenerations = 2

// GCOptions configures N-generation retained-manifest garbage collection.
type GCOptions struct {
	KeepGenerations int
	Retain          []format.Digest
	Apply           bool
	Fault           func(string) error
}

// GCPlan reports retained and expired generations and unreferenced public paths.
type GCPlan struct {
	Retained          []uint64 `json:"retained"`
	Expired           []uint64 `json:"expired"`
	UnreferencedPaths []string `json:"unreferenced_paths"`
	ReclaimedBytes    int64    `json:"reclaimed_bytes"`
	Applied           bool     `json:"applied"`
}

// GC walks the last KeepGenerations retained manifests (default 2) plus any
// pinned digests, identifies unreferenced files in store.IndexDir(), and when
// Apply is true removes them, trims Retained in root.json and prunes expired
// source keys from ids.bin.
func GC(ctx context.Context, store *state.Store, opts GCOptions) (*GCPlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, invalid("missing store")
	}
	keep := opts.KeepGenerations
	if keep == 0 {
		keep = DefaultKeepGenerations
	}
	if keep < 1 {
		return nil, invalid("keep generations must be at least 1")
	}
	pinned := map[format.Digest]bool{}
	for _, d := range opts.Retain {
		if !d.Valid() {
			return nil, invalid("invalid retained manifest digest")
		}
		pinned[d] = true
	}

	var out *GCPlan
	err := store.WithLock(ctx, func(tx *state.Locked) error {
		j, err := tx.Journal()
		if err != nil {
			return err
		}
		if j != nil {
			return &state.Error{Code: state.CodeBlocked, Message: "cannot run GC while a candidate publication is pending"}
		}
		snap, err := tx.Root()
		if err != nil {
			return err
		}
		if snap == nil {
			out = &GCPlan{Retained: []uint64{}, Expired: []uint64{}, UnreferencedPaths: []string{}, Applied: opts.Apply}
			return nil
		}

		writer, err := publicfs.Open(ctx, store.IndexDir(), opts.Fault)
		if err != nil {
			return err
		}
		defer writer.Close()
		unlockPub, err := writer.Lock(ctx)
		if err != nil {
			return err
		}
		defer unlockPub()

		gens := snap.Pointer.Retained
		cutoffIdx := max(0, len(gens)-keep)
		var keptGens []state.Generation
		var retainedRevs, expiredRevs []uint64
		reachable := map[string]bool{"head.json": true}

		for i, g := range gens {
			if i >= cutoffIdx || pinned[g.Manifest.Digest] || g.Revision == snap.Pointer.Revision {
				keptGens = append(keptGens, g)
				retainedRevs = append(retainedRevs, g.Revision)
				reachable[g.Manifest.Path()] = true
				mRaw, fe := store.FetchPublic(ctx, g.Manifest)
				if fe != nil {
					return fe
				}
				rec, de := format.DecodeRecord(mRaw, g.Manifest, format.Context{})
				if de != nil {
					return de
				}
				m := rec.(*format.Manifest)
				for _, asset := range m.Assets {
					reachable[asset.Path] = true
				}
				queue, re := index.PublicReferences(m)
				if re != nil {
					return re
				}
				for len(queue) > 0 {
					ref := queue[len(queue)-1]
					queue = queue[:len(queue)-1]
					p := ref.Path()
					if reachable[p] {
						continue
					}
					reachable[p] = true
					switch ref.Kind {
					case format.KindProfileIndex, format.KindNode, format.KindTermLeaf, format.KindFilterLeaf, format.KindPageLeaf:
						cRaw, ce := store.FetchPublic(ctx, ref)
						if ce != nil {
							return ce
						}
						cRec, cde := format.DecodeRecord(cRaw, ref, format.Context{})
						if cde != nil {
							return cde
						}
						children, cre := index.PublicReferences(cRec)
						if cre != nil {
							return cre
						}
						queue = append(queue, children...)
					}
				}
			} else {
				expiredRevs = append(expiredRevs, g.Revision)
			}
		}

		var unref []string
		var reclaimed int64
		for _, sub := range []string{"objects", "manifests", "client"} {
			subDir := filepath.Join(store.IndexDir(), sub)
			walkErr := filepath.WalkDir(subDir, func(p string, d fs.DirEntry, wErr error) error {
				if wErr != nil {
					if os.IsNotExist(wErr) {
						return nil
					}
					return wErr
				}
				if d.IsDir() {
					return nil
				}
				rel, re := filepath.Rel(store.IndexDir(), p)
				if re != nil {
					return re
				}
				rel = filepath.ToSlash(rel)
				if strings.HasPrefix(d.Name(), ".tsuri-output-") {
					return nil
				}
				if !reachable[rel] {
					st, se := d.Info()
					if se != nil {
						return se
					}
					unref = append(unref, rel)
					reclaimed += st.Size()
				}
				return nil
			})
			if walkErr != nil {
				return walkErr
			}
		}
		sort.Strings(unref)
		if retainedRevs == nil {
			retainedRevs = []uint64{}
		}
		if expiredRevs == nil {
			expiredRevs = []uint64{}
		}
		if unref == nil {
			unref = []string{}
		}

		if opts.Apply {
			for _, rel := range unref {
				if err := writer.Delete(rel); err != nil {
					return err
				}
			}
			nextPtr := snap.Pointer
			nextPtr.Retained = slices.Clone(keptGens)
			if err := tx.WriteRoot(nextPtr); err != nil {
				return err
			}
			reg, err := tx.ReadIDs()
			if err != nil {
				return err
			}
			if err := tx.WriteIDs(reg.PruneExpiredKeys(retainedRevs)); err != nil {
				return err
			}
		}

		out = &GCPlan{
			Retained:          retainedRevs,
			Expired:           expiredRevs,
			UnreferencedPaths: unref,
			ReclaimedBytes:    reclaimed,
			Applied:           opts.Apply,
		}
		return nil
	})
	return out, err
}
