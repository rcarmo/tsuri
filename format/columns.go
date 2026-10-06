package format

import "math"

// QueryStats holds query-only document lengths, without URLs or display data.
// Docs follow the same delta rules as the other profile columns.
type QueryStats struct {
	_          struct{} `cbor:",toarray"`
	Profile    string
	Docs       []uint32
	WordCounts []uint32
}

func (*QueryStats) Kind() Kind { return KindQueryStats }
func (v *QueryStats) Validate() error {
	return validateColumns(v.Profile, v.Docs, len(v.WordCounts))
}

// QueryValues holds query metadata for one profile. Docs are document deltas:
// the first is absolute and later entries are positive differences.
type QueryValues struct {
	_          struct{} `cbor:",toarray"`
	Profile    string
	Docs       []uint32
	URLs       []string
	WordCounts []uint32
}

// FragmentRefs holds fragment descriptors for one profile, with document deltas.
type FragmentRefs struct {
	_            struct{} `cbor:",toarray"`
	Profile      string
	Docs         []uint32
	Digests      []string
	StoredSizes  []uint32
	DecodedSizes []uint32
}

// SortValues holds one typed sort column for one profile, with document deltas.
// Values use the same representation as SortField.
type SortValues struct {
	_       struct{} `cbor:",toarray"`
	Profile string
	Field   string
	Type    uint8
	Docs    []uint32
	Values  []string
}

func (*QueryValues) Kind() Kind  { return KindQueryValues }
func (*FragmentRefs) Kind() Kind { return KindFragmentRefs }
func (*SortValues) Kind() Kind   { return KindSortValues }

// ColumnIDs expands validated document deltas into absolute IDs.
func ColumnIDs(deltas []uint32) []uint32 {
	ids := make([]uint32, len(deltas))
	var id uint32
	for i, d := range deltas {
		id += d
		ids[i] = id
	}
	return ids
}

func validateColumns(profile string, docs []uint32, lengths ...int) error {
	if profile == "" || len(docs) == 0 {
		return fail(CodeInvalid, "column table without profile or documents")
	}
	for _, n := range lengths {
		if n != len(docs) {
			return fail(CodeInvalid, "column length %d, documents %d", n, len(docs))
		}
	}
	var id uint64
	for i, d := range docs {
		if i > 0 && d == 0 {
			return fail(CodeOrder, "column table repeats a document")
		}
		id += uint64(d)
		if id > math.MaxUint32 {
			return fail(CodeOverflow, "column document IDs")
		}
	}
	return nil
}

// Validate implements Record.
func (v *QueryValues) Validate() error {
	if err := validateColumns(v.Profile, v.Docs, len(v.URLs), len(v.WordCounts)); err != nil {
		return err
	}
	for _, u := range v.URLs {
		if err := ValidateResultURL(u); err != nil {
			return err
		}
	}
	return nil
}

// Validate implements Record.
func (v *FragmentRefs) Validate() error {
	if err := validateColumns(v.Profile, v.Docs, len(v.Digests), len(v.StoredSizes), len(v.DecodedSizes)); err != nil {
		return err
	}
	for i, d := range v.Digests {
		if !isDigest(d) {
			return fail(CodeInvalid, "fragment column digest %d", i)
		}
		if v.StoredSizes[i] == 0 || v.StoredSizes[i] > MaxStoredSize || v.DecodedSizes[i] == 0 || v.DecodedSizes[i] > MaxDecodedSize {
			return fail(CodeSize, "fragment column sizes %d", i)
		}
	}
	return nil
}

// Validate implements Record.
func (v *SortValues) Validate() error {
	if err := validateColumns(v.Profile, v.Docs, len(v.Values)); err != nil {
		return err
	}
	var id uint32
	for i, value := range v.Values {
		id += v.Docs[i]
		if err := validateSorts(id, []SortField{{Field: v.Field, Type: v.Type, Value: value}}); err != nil {
			return err
		}
	}
	return nil
}

func directoryKind(k Kind) bool {
	switch k {
	case KindPostings, KindDirectory, KindDocValues, KindFilters, KindQueryValues, KindFragmentRefs, KindSortValues, KindPostingsRoot, KindQueryStats:
		return true
	}
	return false
}
