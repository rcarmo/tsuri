package format

import (
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func text(s string) error {
	if !utf8.ValidString(s) {
		return fail(CodeMalformed, "invalid UTF-8")
	}
	if s == "" || strings.ContainsRune(s, 0) {
		return fail(CodeInvalid, "empty or NUL text")
	}
	return nil
}

func order(previous, current string, first bool) error {
	if e := text(current); e != nil {
		return e
	}
	if !first {
		if current == previous {
			return fail(CodeDuplicate, "duplicate key")
		}
		if current < previous {
			return fail(CodeOrder, "unordered key")
		}
	}
	return nil
}

func stringsOrdered(ss []string, nonempty bool) error {
	if nonempty && len(ss) == 0 {
		return fail(CodeInvalid, "empty list")
	}
	for i, s := range ss {
		prev := ""
		if i > 0 {
			prev = ss[i-1]
		}
		if e := order(prev, s, i == 0); e != nil {
			return e
		}
	}
	return nil
}

func resultURL(s string) error {
	if e := text(s); e != nil {
		return e
	}
	for _, c := range s {
		if unicode.IsSpace(c) || unicode.IsControl(c) || c == '\\' {
			return fail(CodeInvalid, "unsafe URL")
		}
	}
	if strings.HasPrefix(s, "//") {
		return fail(CodeInvalid, "network-path URL")
	}
	u, e := url.Parse(s)
	if e != nil || u.User != nil {
		return fail(CodeInvalid, "invalid URL")
	}
	if u.Scheme != "" {
		if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
			return fail(CodeInvalid, "invalid absolute URL")
		}
	} else if u.Host != "" || u.Opaque != "" {
		return fail(CodeInvalid, "invalid relative URL")
	}
	return nil
}

func fragmentDescriptor(d Descriptor) error {
	if e := d.Validate(false); e != nil {
		return e
	}
	if d.Kind != KindFragment {
		return fail(CodeDescriptor, "expected fragment")
	}
	return nil
}

func deltaIDs(deltas []uint32) error {
	if len(deltas) == 0 {
		return fail(CodeInvalid, "empty document list")
	}
	var id uint64
	for i, d := range deltas {
		if i > 0 && d == 0 {
			return fail(CodeDuplicate, "duplicate document ID")
		}
		id += uint64(d)
		if id > math.MaxUint32 {
			return fail(CodeOverflow, "document ID sum")
		}
	}
	return nil
}

func validateSurfaces(key string, surfaces []string) error {
	for i, surface := range surfaces {
		prev := ""
		if i > 0 {
			prev = surfaces[i-1]
		}
		if e := order(prev, surface, i == 0); e != nil {
			return e
		}
		if surface == key {
			return fail(CodeDuplicate, "key repeated in explicit surface table")
		}
	}
	return nil
}

func postings(key string, surfaces []string, rows []Posting, requireAllSurfaces bool) error {
	if e := validateSurfaces(key, surfaces); e != nil {
		return e
	}
	ids := make([]uint32, len(rows))
	for i, p := range rows {
		ids[i] = p.DocDelta
	}
	if e := deltaIDs(ids); e != nil {
		return e
	}
	used := make([]bool, len(surfaces))
	maxSurf := uint64(len(surfaces))
	for _, p := range rows {
		if len(p.Runs) == 0 {
			return fail(CodeInvalid, "empty posting")
		}
		for i, r := range p.Runs {
			if r.Flags&^uint8(31) != 0 || r.Flags&3 == 3 || (r.Flags>>2)&3 == 3 {
				return fail(CodeInvalid, "invalid flags")
			}
			if uint64(r.Surface) > maxSurf {
				return fail(CodeInvalid, "surface out of range")
			}
			if r.Surface > 0 {
				used[r.Surface-1] = true
			}
			if len(r.Positions) == 0 {
				return fail(CodeInvalid, "empty run")
			}
			if i > 0 {
				a := p.Runs[i-1]
				if r.Weight == a.Weight && r.Flags == a.Flags && r.Surface == a.Surface {
					return fail(CodeDuplicate, "duplicate run")
				}
				if r.Weight < a.Weight || r.Weight == a.Weight && (r.Flags < a.Flags || r.Flags == a.Flags && r.Surface < a.Surface) {
					return fail(CodeOrder, "unordered runs")
				}
			}
			var position uint64
			for j, d := range r.Positions {
				if j > 0 && d == 0 {
					return fail(CodeDuplicate, "duplicate position")
				}
				position += uint64(d)
				if position > math.MaxUint32 {
					return fail(CodeOverflow, "position sum")
				}
			}
		}
	}
	if requireAllSurfaces {
		for _, present := range used {
			if !present {
				return fail(CodeInvalid, "unused surface dictionary entry")
			}
		}
	}
	return nil
}

func keyForRole(k Key, r Role) bool {
	switch r {
	case RoleTerms, RoleFilters:
		return k.Type == TextKeyType && k.Text != "" && utf8.ValidString(k.Text) && strings.Count(k.Text, "\x00") == 1 && !strings.HasPrefix(k.Text, "\x00") && !strings.HasSuffix(k.Text, "\x00")
	default:
		return r.LeafKind() != 0 && k.Type == IDKeyType
	}
}

func (r Root) Validate() error { return root(r, r.Role, true) }

func root(r Root, role Role, empty bool) error {
	if r.Role != role || role.LeafKind() == 0 {
		return fail(CodeInvalid, "wrong tree role")
	}
	if len(r.Entries) == 0 {
		if empty && r.Level == 0 {
			return nil
		}
		return fail(CodeInvalid, "empty node or nonzero empty root")
	}
	if r.Level == 0 || r.Level >= MaxLevels {
		return fail(CodeInvalid, "tree level")
	}
	for i, e := range r.Entries {
		if !keyForRole(e.Low, role) || !keyForRole(e.High, role) {
			return fail(CodeInvalid, "key type differs from role")
		}
		if Compare(e.Low, e.High) > 0 {
			return fail(CodeOrder, "reversed range")
		}
		if i > 0 && Compare(r.Entries[i-1].High, e.Low) >= 0 {
			return fail(CodeOrder, "overlapping ranges")
		}
		if e.Count == 0 {
			return fail(CodeInvalid, "zero child count")
		}
		if err := e.Child.Validate(false); err != nil {
			return err
		}
		kind := KindNode
		if r.Level == 1 {
			kind = role.LeafKind()
		}
		if e.Child.Kind != kind {
			return fail(CodeInvalid, "wrong child kind")
		}
	}
	return nil
}

func rootCount(r Root) uint64 {
	var count uint64
	for _, e := range r.Entries {
		count += uint64(e.Count)
	}
	return count
}

func filters(fs []Filter) error {
	for i, f := range fs {
		prev := ""
		if i > 0 {
			prev = fs[i-1].Field
		}
		if e := order(prev, f.Field, i == 0); e != nil {
			return e
		}
		if e := stringsOrdered(f.Values, true); e != nil {
			return e
		}
	}
	return nil
}

func sortValue(typ uint8, value string) error {
	if e := text(value); e != nil {
		return e
	}
	switch typ {
	case 0:
		v, e := strconv.ParseFloat(value, 64)
		if e != nil || math.IsInf(v, 0) || math.IsNaN(v) {
			return fail(CodeInvalid, "non-finite numeric sort")
		}
		if v == 0 {
			v = 0
		}
		if strconv.FormatFloat(v, 'g', -1, 64) != value {
			return fail(CodeInvalid, "non-canonical numeric sort")
		}
	case 1:
	default:
		return fail(CodeInvalid, "unknown sort type")
	}
	return nil
}

func fieldOrder(names []string) error {
	if len(names) < 2 || len(names) > 256 || names[0] != "body" || names[1] != "title" {
		return fail(CodeInvalid, "body and title fields required")
	}
	for i := 2; i < len(names); i++ {
		if !strings.HasPrefix(names[i], "meta:") {
			return fail(CodeInvalid, "metadata field prefix")
		}
		if e := text(strings.TrimPrefix(names[i], "meta:")); e != nil {
			return e
		}
		if i > 2 {
			if e := order(names[i-1], names[i], false); e != nil {
				return e
			}
		}
	}
	return nil
}

func validate(r Record) error {
	if nilRecord(r) {
		return fail(CodeInvalid, "nil record")
	}
	r = recordValue(r)
	if !r.(binaryValue).validStrings() {
		return fail(CodeMalformed, "invalid UTF-8")
	}
	switch v := r.(type) {
	case Manifest:
		if e := text(v.Lineage); e != nil {
			return e
		}
		if v.Analyser != Analyser {
			return fail(CodeAnalyser, "unknown analyser")
		}
		if v.Ranking != Ranking {
			return fail(CodeInvalid, "unknown ranking")
		}
		for i, a := range v.Assets {
			prev := ""
			if i > 0 {
				prev = v.Assets[i-1].Path
			}
			if e := order(prev, a.Path, i == 0); e != nil {
				return e
			}
			if path.Clean(a.Path) != a.Path || path.IsAbs(a.Path) || strings.HasPrefix(a.Path, "../") || a.Path == "." || strings.ContainsAny(a.Path, "\\?#") {
				return fail(CodeInvalid, "asset path")
			}
			if !a.Digest.Valid() {
				return fail(CodeDescriptor, "asset digest")
			}
			if a.Size == 0 {
				return fail(CodeInvalid, "empty asset")
			}
		}
		for i, p := range v.Profiles {
			prev := ""
			if i > 0 {
				prev = v.Profiles[i-1].Name
			}
			if e := order(prev, p.Name, i == 0); e != nil {
				return e
			}
			if p.Documents == 0 {
				return fail(CodeInvalid, "empty profile in manifest")
			}
			if e := p.Index.Validate(false); e != nil {
				return e
			}
			if p.Index.Kind != KindProfileIndex || p.Index.StoredSize > MaxManifestStoredSize {
				return fail(CodeDescriptor, "expected profile index descriptor within 1 MiB")
			}
		}
		return nil
	case ProfileIndex:
		if v.Analyser != Analyser {
			return fail(CodeAnalyser, "unknown analyser")
		}
		if v.Ranking != Ranking {
			return fail(CodeInvalid, "unknown ranking")
		}
		if e := text(v.Name); e != nil {
			return e
		}
		names := make([]string, len(v.Fields))
		for i, f := range v.Fields {
			names[i] = f.Name
			if f.Documents > v.Documents {
				return fail(CodeInvalid, "field document count exceeds profile")
			}
		}
		if e := fieldOrder(names); e != nil {
			return e
		}
		if e := root(v.Terms, RoleTerms, true); e != nil {
			return e
		}
		if e := root(v.Filters, RoleFilters, true); e != nil {
			return e
		}
		if e := root(v.Pages, RolePages, true); e != nil {
			return e
		}
		if rootCount(v.Pages) != uint64(v.Documents) {
			return fail(CodeInvalid, "pages root count differs from Documents")
		}
		if len(v.DocDeltas) != int(v.Documents) || len(v.URLRanks) != int(v.Documents) || len(v.FieldWords) != int(v.Documents)*len(v.Fields) {
			return fail(CodeInvalid, "profile column lengths differ from Documents/Fields")
		}
		var docID uint64
		seenRanks := make([]bool, len(v.DocDeltas))
		fieldDocs := make([]uint32, len(v.Fields))
		fieldWords := make([]uint64, len(v.Fields))
		fc := len(v.Fields)
		for i, delta := range v.DocDeltas {
			if i > 0 && delta == 0 {
				return fail(CodeDuplicate, "duplicate page document ID")
			}
			docID += uint64(delta)
			if docID > math.MaxUint32 {
				return fail(CodeOverflow, "page document ID sum")
			}
			rank := v.URLRanks[i]
			if uint64(rank) >= uint64(len(v.DocDeltas)) || seenRanks[rank] {
				return fail(CodeInvalid, "invalid or duplicate page URLRank")
			}
			seenRanks[rank] = true
			for fi := 0; fi < fc; fi++ {
				w := v.FieldWords[i*fc+fi]
				if fi < 2 || w > 0 {
					fieldDocs[fi]++
				}
				fieldWords[fi] += uint64(w)
			}
		}
		for fi, f := range v.Fields {
			if f.TotalWords != fieldWords[fi] || (fi < 2 && f.Documents != fieldDocs[fi]) || (fi >= 2 && (f.Documents < fieldDocs[fi] || f.Documents > v.Documents)) {
				return fail(CodeInvalid, "profile field totals differ from page word counts")
			}
		}
		for i, s := range v.Sorts {
			prev := ""
			if i > 0 {
				prev = v.Sorts[i-1].Field
			}
			if e := order(prev, s.Field, i == 0); e != nil {
				return e
			}
			if s.Type > 1 {
				return fail(CodeInvalid, "sort type")
			}
			if e := root(s.Root, RoleSorts, true); e != nil {
				return e
			}
		}
		return nil
	case Node:
		return root(Root(v), v.Role, false)
	case TermLeaf:
		if v.Analyser != Analyser {
			return fail(CodeAnalyser, "unknown analyser")
		}
		if e := text(v.Profile); e != nil {
			return e
		}
		if len(v.Terms) == 0 {
			return fail(CodeInvalid, "empty term leaf")
		}
		for i, t := range v.Terms {
			if e := text(t.Key); e != nil {
				return e
			}
			if i > 0 {
				if e := orderComposite(v.Terms[i-1].TreeKey().Text, t.TreeKey().Text, false); e != nil {
					return e
				}
			}
			if t.DF == 0 {
				return fail(CodeInvalid, "empty term")
			}
			if t.Body.Chunked {
				if len(t.Body.Postings) != 0 {
					return fail(CodeInvalid, "inactive postings")
				}
				if len(t.Surfaces) != 0 {
					return fail(CodeInvalid, "chunked term must omit leaf surfaces")
				}
				if e := root(t.Body.Root, RolePostings, false); e != nil {
					return e
				}
				if rootCount(t.Body.Root) != uint64(t.DF) {
					return fail(CodeInvalid, "DF differs from tree")
				}
				if len(t.Body.SummaryDocs) != int(t.DF) || len(t.Body.SummaryPrimary) != int(t.DF) || len(t.Body.SummaryVariant) != int(t.DF) {
					return fail(CodeInvalid, "chunked summary length differs from DF")
				}
				var sumDoc uint64
				for si, sd := range t.Body.SummaryDocs {
					if si > 0 && sd == 0 {
						return fail(CodeDuplicate, "duplicate summary document ID")
					}
					sumDoc += uint64(sd)
					if sumDoc > math.MaxUint32 {
						return fail(CodeOverflow, "summary document ID sum")
					}
					if t.Body.SummaryPrimary[si] == 0 && t.Body.SummaryVariant[si] == 0 {
						return fail(CodeInvalid, "zero summary weight for matching document")
					}
				}
			} else {
				if !zeroRoot(t.Body.Root) || len(t.Body.SummaryDocs) != 0 || len(t.Body.SummaryPrimary) != 0 || len(t.Body.SummaryVariant) != 0 {
					return fail(CodeInvalid, "inactive posting root or summary")
				}
				if e := postings(t.Key, t.Surfaces, t.Body.Postings, true); e != nil {
					return e
				}
				if len(t.Body.Postings) != int(t.DF) {
					return fail(CodeInvalid, "DF differs from postings")
				}
			}
		}
		return nil
	case PostingChunk:
		if v.Analyser != Analyser {
			return fail(CodeAnalyser, "unknown analyser")
		}
		if e := text(v.Profile); e != nil {
			return e
		}
		if e := text(v.Key); e != nil {
			return e
		}
		return postings(v.Key, v.Surfaces, v.Postings, true)
	case FilterLeaf:
		if e := text(v.Profile); e != nil {
			return e
		}
		if len(v.Memberships) == 0 {
			return fail(CodeInvalid, "empty filter leaf")
		}
		var prev string
		for i, m := range v.Memberships {
			if e := text(m.Field); e != nil {
				return e
			}
			if e := text(m.Value); e != nil {
				return e
			}
			if e := orderComposite(prev, m.Field+"\x00"+m.Value, i == 0); e != nil {
				return e
			}
			prev = m.Field + "\x00" + m.Value
			if m.Count == 0 {
				return fail(CodeInvalid, "zero membership count")
			}
			if m.Body.Chunked {
				if len(m.Body.Docs) != 0 {
					return fail(CodeInvalid, "inactive members")
				}
				if e := root(m.Body.Root, RoleMembers, false); e != nil {
					return e
				}
				if rootCount(m.Body.Root) != uint64(m.Count) {
					return fail(CodeInvalid, "membership tree count")
				}
			} else {
				if !zeroRoot(m.Body.Root) {
					return fail(CodeInvalid, "inactive member root")
				}
				if e := deltaIDs(m.Body.Docs); e != nil {
					return e
				}
				if len(m.Body.Docs) != int(m.Count) {
					return fail(CodeInvalid, "membership count")
				}
			}
		}
		return nil
	case MemberChunk:
		for _, s := range []string{v.Profile, v.Field, v.Value} {
			if e := text(s); e != nil {
				return e
			}
		}
		return deltaIDs(v.Docs)
	case SortLeaf:
		if e := text(v.Profile); e != nil {
			return e
		}
		if e := text(v.Field); e != nil {
			return e
		}
		if v.Type > 1 {
			return fail(CodeInvalid, "sort type")
		}
		ds := make([]uint32, len(v.Rows))
		for i, row := range v.Rows {
			ds[i] = row.DocDelta
			if e := sortValue(v.Type, row.Value); e != nil {
				return e
			}
		}
		return deltaIDs(ds)
	case PageLeaf:
		if e := text(v.Profile); e != nil {
			return e
		}
		if len(v.Pages) == 0 {
			return fail(CodeInvalid, "empty page leaf")
		}
		var docID uint64
		for i, p := range v.Pages {
			if i > 0 && p.DocDelta == 0 {
				return fail(CodeDuplicate, "duplicate page leaf document ID")
			}
			docID += uint64(p.DocDelta)
			if docID > math.MaxUint32 {
				return fail(CodeOverflow, "page leaf document ID sum")
			}
			if e := fragmentDescriptor(p.Fragment()); e != nil {
				return e
			}
		}
		return nil
	case Fragment:
		if e := resultURL(v.URL); e != nil {
			return e
		}
		var end uint32
		for i, s := range v.Spans {
			if s.Start >= s.End || uint64(s.End) > uint64(len(v.Text)) || i > 0 && s.Start < end || !boundary(v.Text, s.Start) || !boundary(v.Text, s.End) {
				return fail(CodeInvalidSpan, "text span")
			}
			end = s.End
		}
		ids := map[string]bool{}
		for _, a := range v.Anchors {
			if e := text(a.ID); e != nil {
				return e
			}
			if e := text(a.Element); e != nil {
				return e
			}
			if ids[a.ID] {
				return fail(CodeDuplicate, "anchor")
			}
			ids[a.ID] = true
			if a.Start > a.End || uint64(a.End) > uint64(len(v.Spans)) {
				return fail(CodeInvalidSpan, "anchor")
			}
		}
		for i, m := range v.Meta {
			prev := ""
			if i > 0 {
				prev = v.Meta[i-1].Key
			}
			if e := order(prev, m.Key, i == 0); e != nil {
				return e
			}
			if e := text(m.Value); e != nil {
				return e
			}
		}
		return filters(v.Filters)
	}
	return fail(CodeInvalid, "unknown record type")
}

func zeroRoot(r Root) bool { return r.Role == 0 && r.Level == 0 && len(r.Entries) == 0 }

func boundary(s string, n uint32) bool {
	return uint64(n) <= uint64(len(s)) && (int(n) == len(s) || utf8.RuneStart(s[n]))
}

func orderComposite(a, b string, first bool) error {
	if first {
		return nil
	}
	if a == b {
		return fail(CodeDuplicate, "membership")
	}
	if b < a {
		return fail(CodeOrder, "membership")
	}
	return nil
}

// CheckContext checks an already validated, immutable decoded record against
// its current reference. Cached records require this check on every reuse.
func CheckContext(r Record, ctx Context) error {
	if nilRecord(r) {
		return fail(CodeInvalid, "missing decoded record")
	}
	var analyser, profile, field, key, value string
	switch v := r.(type) {
	case *Manifest:
		analyser = v.Analyser
	case *ProfileIndex:
		analyser, profile = v.Analyser, v.Name
	case *TermLeaf:
		analyser, profile = v.Analyser, v.Profile
	case *PostingChunk:
		analyser, profile, field, key = v.Analyser, v.Profile, strconv.Itoa(int(v.Field)), v.Key
	case *FilterLeaf:
		profile = v.Profile
	case *MemberChunk:
		profile, field, value = v.Profile, v.Field, v.Value
	case *SortLeaf:
		profile, field = v.Profile, v.Field
	case *PageLeaf:
		profile = v.Profile
	case *Node, *Fragment:
	default:
		return fail(CodeInvalid, "context check requires a decoded record")
	}
	if key != "" && ctx.Key != "" && key != ctx.Key || value != "" && ctx.Value != "" && value != ctx.Value {
		return fail(CodeInvalid, "parent key or value differs")
	}
	for _, pair := range [][2]string{{ctx.Analyser, analyser}, {ctx.Profile, profile}, {ctx.Field, field}} {
		if pair[0] != "" && pair[1] != "" && pair[1] != pair[0] {
			return fail(CodeAnalyser, "reader context differs")
		}
	}
	return nil
}
