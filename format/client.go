package format

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"
)

// Client asset names (TSURI-012.1), in path order, and the entry.
var ClientNames = []string{"core.wasm", "tsuri.js", "wasm_exec.js", "worker.js"}

const (
	ClientEntry = "tsuri.js"
	// ClientSnapshotLifetime bounds browser snapshots before lazy fetches.
	ClientSnapshotLifetime = 10 * time.Minute
	// MaxClientAssetSize bounds one client asset.
	MaxClientAssetSize = 16 << 20
)

// ClientFile is one browser client asset (TSURI-012.1).
type ClientFile struct {
	Name string
	Data []byte
}

// ClientBuildID returns the build ID of assets with the given digests by
// name: the first 16 hex digits of the SHA-256 of the sorted lines
// "<name> <sha256>\n".
func ClientBuildID(digests map[string]string) string {
	var b strings.Builder
	for _, n := range ClientNames {
		b.WriteString(n + " " + digests[n] + "\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])[:16]
}

// ClientRefs returns the manifest references of files, which must be
// exactly the client assets.
func ClientRefs(files []ClientFile) ([]FileRef, error) {
	digests := map[string]string{}
	sizes := map[string]int{}
	for _, f := range files {
		if _, dup := digests[f.Name]; dup {
			return nil, fail(CodeDuplicate, "client asset %q", f.Name)
		}
		if len(f.Data) == 0 || len(f.Data) > MaxClientAssetSize {
			return nil, fail(CodeSize, "client asset %q of %d bytes", f.Name, len(f.Data))
		}
		sum := sha256.Sum256(f.Data)
		digests[f.Name], sizes[f.Name] = hex.EncodeToString(sum[:]), len(f.Data)
	}
	if len(digests) != len(ClientNames) {
		return nil, fail(CodeInvalid, "client has %d assets, want %v", len(digests), ClientNames)
	}
	id := ClientBuildID(digests)
	refs := make([]FileRef, 0, len(ClientNames))
	for _, n := range ClientNames {
		d, ok := digests[n]
		if !ok {
			return nil, fail(CodeInvalid, "client lacks %q", n)
		}
		refs = append(refs, FileRef{Path: "client/" + id + "/" + n, Digest: d, Size: uint32(sizes[n])})
	}
	return refs, nil
}

// clientPath splits a client asset path into build ID and name.
func clientPath(p string) (id, name string, ok bool) {
	rest, found := strings.CutPrefix(p, "client/")
	if !found {
		return "", "", false
	}
	id, name, found = strings.Cut(rest, "/")
	if !found || len(id) != 16 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", "", false
	}
	i := sort.SearchStrings(ClientNames, name)
	return id, name, i < len(ClientNames) && ClientNames[i] == name
}

// IsClientPath reports whether p is a client asset path.
func IsClientPath(p string) bool {
	_, _, ok := clientPath(p)
	return ok
}

func checkClientRef(r FileRef) error {
	if !IsClientPath(r.Path) || !isDigest(r.Digest) || r.Size == 0 || r.Size > MaxClientAssetSize {
		return fail(CodeDescriptor, "client reference %+v", r)
	}
	return nil
}

// CheckClient checks a manifest's client list: every asset once, in path
// order, under the build ID of their digests.
func CheckClient(refs []FileRef) error {
	if len(refs) != len(ClientNames) {
		return fail(CodeInvalid, "manifest client has %d assets, want %d", len(refs), len(ClientNames))
	}
	digests := map[string]string{}
	var id string
	for i, r := range refs {
		if err := checkClientRef(r); err != nil {
			return err
		}
		rid, name, _ := clientPath(r.Path)
		if name != ClientNames[i] || (i > 0 && rid != id) {
			return fail(CodeOrder, "manifest client asset %s", r.Path)
		}
		id, digests[name] = rid, r.Digest
	}
	if ClientBuildID(digests) != id {
		return fail(CodeDigest, "client build ID %s does not match its assets", id)
	}
	return nil
}

// ClientEntryRef returns the entry of a manifest client list.
func ClientEntryRef(refs []FileRef) (FileRef, bool) {
	for _, r := range refs {
		if _, name, ok := clientPath(r.Path); ok && name == ClientEntry {
			return r, true
		}
	}
	return FileRef{}, false
}

// CheckHeadClient fails unless the head names the entry of the manifest's
// client, or neither has a client.
func CheckHeadClient(h Head, m *Manifest) error {
	entry, ok := ClientEntryRef(m.Client)
	switch {
	case h.Client == nil && !ok:
		return nil
	case h.Client == nil || !ok || *h.Client != entry:
		return fail(CodeDescriptor, "head client %+v does not name the manifest's client entry", h.Client)
	}
	return nil
}
