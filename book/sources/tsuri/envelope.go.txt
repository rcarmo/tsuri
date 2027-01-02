package format

import "unicode/utf8"

// envelopeIdentity examines only the array header and the four identity
// fields. In particular, it neither traverses nor allocates the payload.
// Non-shortest arguments are left for the canonicality check after typing.
func envelopeIdentity(raw []byte, expected Kind) error {
	offset := 0
	argument := func(expectedMajor byte) (uint64, error) {
		if offset >= len(raw) {
			return 0, fail(CodeTruncated, "short envelope")
		}
		initial := raw[offset]
		offset++
		if initial>>5 != expectedMajor || initial&31 >= 28 {
			return 0, fail(CodeMalformed, "envelope field type")
		}
		ai := initial & 31
		if ai < 24 {
			return uint64(ai), nil
		}
		width := 1 << uint(ai-24)
		if width > len(raw)-offset {
			return 0, fail(CodeTruncated, "short envelope argument")
		}
		var n uint64
		for i := 0; i < width; i++ {
			n = n<<8 | uint64(raw[offset])
			offset++
		}
		return n, nil
	}
	n, e := argument(4)
	if e != nil {
		return e
	}
	if n > 1<<20 {
		return fail(CodeSize, "envelope array limit")
	}
	if n != 5 {
		return fail(CodeMalformed, "envelope must have five elements")
	}
	n, e = argument(3)
	if e != nil {
		return e
	}
	if n > uint64(len(raw)-offset) {
		return fail(CodeTruncated, "short magic")
	}
	magic := raw[offset : offset+int(n)]
	offset += int(n)
	if !utf8.Valid(magic) || string(magic) != Magic {
		return fail(CodeMalformed, "wrong magic")
	}
	major, e := argument(0)
	if e != nil {
		return e
	}
	if major != Major {
		return fail(CodeUnsupportedMajor, "major %d", major)
	}
	if _, e = argument(0); e != nil {
		return e
	} // minor is validated after the payload
	kind, e := argument(0)
	if e != nil {
		return e
	}
	if kind > 255 {
		return fail(CodeOverflow, "envelope kind")
	}
	if Kind(kind) != expected {
		return fail(CodeKind, "envelope kind differs")
	}
	return nil
}
