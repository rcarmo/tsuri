// Package tree implements the shared content-defined collections in TSURI-006.
package tree

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
)

// RootLimit bounds an embedded root for every role except terms.
const RootLimit = 4096

// TermsRootLimit bounds an embedded terms root, so the manifest routes a
// term lookup straight to its leaf (docs/decisions/pagefind-application.md).
const DefaultTermsRootLimit = 128 << 10

var TermsRootLimit = DefaultTermsRootLimit

// InlineLimit bounds a posting body stored inside its leaf.
// Membership bodies use RootLimit.
// It is a format parameter; tests lower it to exercise chunked bodies.
const DefaultInlineLimit = 4 << 20

var InlineLimit = DefaultInlineLimit

// RootLimitFor returns the embedded-root limit of role.
func RootLimitFor(role format.Role) int {
	if role == format.RoleTerms {
		return TermsRootLimit
	}
	return RootLimit
}

type Bounds struct{ Target, Min, Max uint32 }
type Point struct {
	Key  format.Key
	Size uint32
}

// Keep the internal row encoder on the shared, typed format schema.
type schemaCodec struct{}

func (schemaCodec) Marshal(value any) ([]byte, error) { return format.MarshalValue(value) }

var canonical schemaCodec

func fail(code format.Code, message string, args ...any) error {
	return &format.Error{Code: code, Message: fmt.Sprintf(message, args...)}
}

// DefaultBounds sets the pre-compression target, minimum and maximum chunk size.
var DefaultBounds = Bounds{65536, 16384, 262144}

func Parameters(role format.Role, level uint8) (Bounds, error) {
	if role.LeafKind() == 0 || level >= format.MaxLevels {
		return Bounds{}, fail(format.CodeInvalid, "tree role or level")
	}
	// One bound for every role and level: fewer, larger objects minimise
	// client requests (docs/decisions/pagefind-application.md).
	return DefaultBounds, nil
}
func keyValid(role format.Role, k format.Key) bool {
	switch role {
	case format.RoleKeys:
		return k.Type == format.TextKeyType && k.Text != "" && utf8.ValidString(k.Text) && !strings.ContainsRune(k.Text, 0)
	case format.RoleTerms, format.RoleFilters:
		return k.Type == format.TextKeyType && utf8.ValidString(k.Text) && strings.Count(k.Text, "\x00") == 1 && !strings.HasPrefix(k.Text, "\x00") && !strings.HasSuffix(k.Text, "\x00")
	case format.RoleIntervals:
		return k.Type == format.DigestKeyType && k.Digest.Valid()
	default:
		return role.LeafKind() != 0 && k.Type == format.IDKeyType
	}
}
func Hash(role format.Role, level uint8, key format.Key) (uint32, error) {
	if _, e := Parameters(role, level); e != nil {
		return 0, e
	}
	if !keyValid(role, key) {
		return 0, fail(format.CodeInvalid, "key type or content differs from role")
	}
	raw, e := key.MarshalCBOR()
	if e != nil {
		return 0, e
	}
	h := sha256.New()
	_, _ = h.Write([]byte("tsuri-cdc-2"))
	_, _ = h.Write([]byte{byte(role), level})
	_, _ = h.Write(raw)
	return binary.BigEndian.Uint32(h.Sum(nil)[:4]), nil
}
func probabilisticCut(b Bounds, size uint64, itemSize, hash uint32) bool {
	if size < uint64(b.Min) {
		return false
	}
	if itemSize >= b.Target-b.Min {
		return true
	}
	threshold := ((uint64(1) << 32) * uint64(itemSize)) / uint64(b.Target-b.Min)
	return uint64(hash) < threshold
}

// Cuts returns exclusive end indexes. Sizes use absolute-ID item encodings,
// independently of the delta encodings chosen for emitted leaf payloads.
func Cuts(role format.Role, level uint8, items []Point) ([]int, error) {
	b, e := Parameters(role, level)
	if e != nil {
		return nil, e
	}
	var result []int
	var size uint64
	for i, item := range items {
		if item.Size == 0 {
			return nil, fail(format.CodeInvalid, "zero item size")
		}
		h, e := Hash(role, level, item.Key)
		if e != nil {
			return nil, e
		}
		if i > 0 {
			cmp := format.Compare(items[i-1].Key, item.Key)
			if cmp == 0 {
				return nil, fail(format.CodeDuplicate, "duplicate tree key")
			}
			if cmp > 0 {
				return nil, fail(format.CodeOrder, "unordered tree keys")
			}
		}
		size += uint64(item.Size)
		last := i == len(items)-1
		if last || size+uint64(items[i+1].Size) > uint64(b.Max) || probabilisticCut(b, size, item.Size, h) {
			result = append(result, i+1)
			size = 0
		}
	}
	return result, nil
}
