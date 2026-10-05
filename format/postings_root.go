package format

// PostingsDirectory is the array-encoded descriptor of a hot key's block tree.
// Its directory uses document-ID ranges, not retrieval-key ranges.
type PostingsDirectory struct {
	_           struct{} `cbor:",toarray"`
	Kind        Kind
	Digest      string
	StoredSize  uint32
	DecodedSize uint32
}

// Descriptor returns the target's public object identity.
func (d PostingsDirectory) Descriptor() Descriptor {
	return Descriptor{Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
}

// PostingsRoot identifies one logical key across disjoint document blocks.
// DF is checked against the complete block closure by contextual validation.
type PostingsRoot struct {
	_        struct{} `cbor:",toarray"`
	Analyser string
	Profile  string
	Key      string
	DF       uint32
	Blocks   PostingsDirectory
}

// Kind implements Record.
func (*PostingsRoot) Kind() Kind { return KindPostingsRoot }

// Validate implements Record. Exact DF needs complete closure validation.
func (r *PostingsRoot) Validate() error {
	if r.Analyser == "" || r.Profile == "" || r.Key == "" {
		return fail(CodeInvalid, "postings root without analyser version, profile or key")
	}
	if r.DF == 0 {
		return fail(CodeInvalid, "postings root without documents")
	}
	return checkDescriptor(r.Blocks.Descriptor(), KindDirectory)
}

// RequireAnalyser checks the same identity as ordinary postings leaves.
func (r *PostingsRoot) RequireAnalyser(version, profile string) error {
	if r.Analyser != version || r.Profile != profile {
		return fail(CodeAnalyser, "postings from %s/%s, reader uses %s/%s", r.Analyser, r.Profile, version, profile)
	}
	return nil
}

func (c *typedCursor) readPostingsRoot() (r PostingsRoot) {
	c.array(5)
	if c.err != nil {
		return
	}
	r.Analyser = c.text()
	r.Profile = c.text()
	r.Key = c.text()
	r.DF = uint32(c.unsigned(32))
	c.array(4)
	if c.err != nil {
		return
	}
	r.Blocks.Kind = Kind(c.unsigned(8))
	r.Blocks.Digest = c.text()
	r.Blocks.StoredSize = uint32(c.unsigned(32))
	r.Blocks.DecodedSize = uint32(c.unsigned(32))
	return
}
