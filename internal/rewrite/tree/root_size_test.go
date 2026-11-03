package tree

import (
	"encoding/binary"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func sizingRoot() format.Root {
	return format.Root{Role: format.RoleTerms, Level: 1, Entries: []format.Entry{{Low: format.TextKey("alpha"), High: format.TextKey("omega"), Child: format.Descriptor{Kind: format.KindTermLeaf, Digest: format.Digest(strings.Repeat("a", 64)), StoredSize: 256, DecodedSize: 65536}, Count: 65536, Aggregate: []uint64{23, 24, 255, 256, 65535, 65536, 1 << 32, ^uint64(0)}}}}
}
func compareRootSize(t testing.TB, root format.Root) {
	t.Helper()
	raw, wantErr := canonical.Marshal(root)
	got, err := rootSize(root)
	if (err == nil) != (wantErr == nil) || err == nil && got != len(raw) {
		t.Fatalf("root sizing: %d/%v, encoded %d/%v; root %+v", got, err, len(raw), wantErr, root)
	}
}
func TestRootSizeMatchesCanonical(t *testing.T) {
	compareRootSize(t, format.Root{})
	compareRootSize(t, format.Root{Entries: []format.Entry{}})
	root := sizingRoot()
	for _, n := range []int{0, 1, 23, 24, 255, 256, 65535, 65536} {
		for _, text := range []string{strings.Repeat("x", n), strings.Repeat("á", n), string([]byte{0xff, 0xfe})} {
			root.Entries[0].Low = format.TextKey(text)
			root.Entries[0].High = format.TextKey(text)
			compareRootSize(t, root)
		}
	}
	for _, id := range []uint32{0, 23, 24, 255, 256, 65535, 65536, ^uint32(0)} {
		root.Entries[0].Low = format.IDKey(id)
		root.Entries[0].High = format.IDKey(id)
		root.Entries[0].Count = id
		root.Entries[0].Child.StoredSize = id
		root.Entries[0].Child.DecodedSize = id
		compareRootSize(t, root)
	}
	root = sizingRoot()
	for _, digest := range []format.Digest{root.Entries[0].Child.Digest, "", format.Digest(strings.Repeat("A", 64)), format.Digest(strings.Repeat("g", 64))} {
		root.Entries[0].Low = format.DigestKey(digest)
		compareRootSize(t, root)
		root.Entries[0].Low = format.TextKey("a")
		root.Entries[0].Child.Digest = digest
		compareRootSize(t, root)
	}
	root = sizingRoot()
	root.Entries[0].Low = format.Key{}
	compareRootSize(t, root)
	root = sizingRoot()
	root.Role = 255
	root.Level = 255
	compareRootSize(t, root)
	root.Entries[0].Aggregate = nil
	compareRootSize(t, root)
	root.Entries[0].Aggregate = []uint64{}
	compareRootSize(t, root)
	// Both sides of the routing budget retain the actual encoded byte count.
	root = sizingRoot()
	for len(root.Entries) < 32 {
		root.Entries = append(root.Entries, root.Entries[0])
		compareRootSize(t, root)
	}
}
func TestRootSizeAllocationCeiling(t *testing.T) {
	root := sizingRoot()
	if n := testing.AllocsPerRun(20, func() {
		if _, err := rootSize(root); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("root sizing allocates %.0f times", n)
	}
}
func FuzzRootSizeMatchesCanonical(f *testing.F) {
	for _, seed := range [][]byte{{}, []byte("alpha"), {0xff, 0x18, 0xfe, 0x19, 0, 0, 0, 0}} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		root := sizingRoot()
		root.Entries = nil
		for start := 0; start < len(data); start += 8 {
			end := min(len(data), start+8)
			var raw [8]byte
			copy(raw[:], data[start:end])
			v := binary.LittleEndian.Uint64(raw[:])
			entry := sizingRoot().Entries[0]
			entry.Count = uint32(v)
			entry.Child.StoredSize = uint32(v >> 16)
			entry.Child.DecodedSize = uint32(v >> 32)
			entry.Aggregate = []uint64{v}
			switch raw[0] % 4 {
			case 0:
				entry.Low = format.IDKey(uint32(v))
			case 1:
				entry.Low = format.TextKey(string(data[start:end]))
			case 2:
				entry.Low = format.DigestKey(entry.Child.Digest)
			case 3:
				entry.Low = format.Key{Type: 255}
			}
			entry.High = entry.Low
			root.Entries = append(root.Entries, entry)
		}
		compareRootSize(t, root)
	})
}
