// Package tree implements the shared content-defined collections in TSURI-006.
package tree

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
)

// RootLimit bounds an embedded root for every role except terms.
const RootLimit = 4096

// DefaultTermsRootLimit bounds an embedded terms root inside ProfileIndex.
const DefaultTermsRootLimit = 64 << 10

var TermsRootLimit = DefaultTermsRootLimit

// DefaultInlineLimit bounds a posting body stored inside its TermLeaf (24 KiB decoded).
const DefaultInlineLimit = 24 << 10

var InlineLimit = DefaultInlineLimit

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

// DefaultTermLeafBounds sizes RoleTerms level-0 leaves (20 KiB target, ~6-8 KiB gzip)
// so single-word and phrase queries transfer compact leaves while keeping 1 leaf fetch.
var DefaultTermLeafBounds = Bounds{Target: 20480, Min: 6144, Max: 65536}
var DefaultPageLeafBounds = Bounds{Target: 4096, Min: 1024, Max: 16384}
var DefaultNodeBounds = Bounds{Target: 16384, Min: 4096, Max: 65536}

// DefaultBounds sizes overflow chunks, filter/sort leaves and internal nodes (64 KiB target).
var DefaultBounds = Bounds{Target: 65536, Min: 16384, Max: 262144}

type schemaCodec struct{}

func (schemaCodec) Marshal(value any) ([]byte, error) { return format.MarshalValue(value) }

var canonical schemaCodec

func fail(code format.Code, message string, args ...any) error {
	return &format.Error{Code: code, Message: fmt.Sprintf(message, args...)}
}

func Parameters(role format.Role, level uint8) (Bounds, error) {
	if role.LeafKind() == 0 || level >= format.MaxLevels {
		return Bounds{}, fail(format.CodeInvalid, "tree role or level")
	}
	if level > 0 {
		return DefaultNodeBounds, nil
	}
	if role == format.RoleTerms {
		return DefaultTermLeafBounds, nil
	}
	if role == format.RolePages {
		return DefaultPageLeafBounds, nil
	}
	return DefaultBounds, nil
}

func keyValid(role format.Role, k format.Key) bool {
	switch role {
	case format.RoleTerms, format.RoleFilters:
		return k.Type == format.TextKeyType && utf8.ValidString(k.Text) && strings.Count(k.Text, "\x00") == 1 && !strings.HasPrefix(k.Text, "\x00") && !strings.HasSuffix(k.Text, "\x00")
	default:
		return role.LeafKind() != 0 && k.Type == format.IDKeyType
	}
}

func putCBORHead(dst []byte, major byte, n uint64) int {
	if n < 24 {
		dst[0] = major<<5 | byte(n)
		return 1
	}
	switch {
	case n <= math.MaxUint8:
		dst[0], dst[1] = major<<5|24, byte(n)
		return 2
	case n <= math.MaxUint16:
		dst[0] = major<<5 | 25
		binary.BigEndian.PutUint16(dst[1:3], uint16(n))
		return 3
	case n <= math.MaxUint32:
		dst[0] = major<<5 | 26
		binary.BigEndian.PutUint32(dst[1:5], uint32(n))
		return 5
	default:
		dst[0] = major<<5 | 27
		binary.BigEndian.PutUint64(dst[1:9], n)
		return 9
	}
}

func hexNibble(c byte) byte {
	if c <= '9' {
		return c - '0'
	}
	return c - 'a' + 10
}

// Hash computes the CDC boundary hash without heap allocations for ordinary keys.
func Hash(role format.Role, level uint8, key format.Key) (uint32, error) {
	if _, e := Parameters(role, level); e != nil {
		return 0, e
	}
	if !keyValid(role, key) {
		return 0, fail(format.CodeInvalid, "key type or content differs from role")
	}
	const prefix = "tsuri-cdc-3"
	var stack [256]byte
	var buf []byte
	need := len(prefix) + 2 + 9
	if key.Type == format.TextKeyType {
		need += len(key.Text)
	} else if key.Type == format.DigestKeyType {
		need += 32
	}
	if need <= len(stack) {
		buf = stack[:need]
	} else {
		buf = make([]byte, need)
	}
	at := copy(buf, prefix)
	buf[at], buf[at+1] = byte(role), level
	at += 2
	switch key.Type {
	case format.TextKeyType:
		at += putCBORHead(buf[at:], 3, uint64(len(key.Text)))
		at += copy(buf[at:], key.Text)
	case format.IDKeyType:
		at += putCBORHead(buf[at:], 0, uint64(key.ID))
	case format.DigestKeyType:
		at += putCBORHead(buf[at:], 2, 32)
		for i := 0; i < 64; i += 2 {
			buf[at] = hexNibble(key.Digest[i])<<4 | hexNibble(key.Digest[i+1])
			at++
		}
	default:
		return 0, fail(format.CodeInvalid, "invalid key")
	}
	sum := sha256.Sum256(buf[:at])
	return binary.BigEndian.Uint32(sum[:4]), nil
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

// Cuts returns exclusive end indexes.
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
