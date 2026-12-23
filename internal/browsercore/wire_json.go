package browsercore

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rcarmo/tsuri/analysis"
	"github.com/rcarmo/tsuri/internal/jsonwire"
	"github.com/rcarmo/tsuri/search"
)

func parseStringArray(raw []byte) ([]string, error) {
	p := jsonwire.NewParser(raw)
	if p.TryNull() {
		if err := p.EOF(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	out := []string{}
	if err := p.ReadArray(func() error {
		s, e := p.ReadString()
		if e != nil {
			return e
		}
		out = append(out, s)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := p.EOF(); err != nil {
		return nil, err
	}
	return out, nil
}

func readOptStrings(p *jsonwire.Parser) ([]string, error) {
	if p.TryNull() {
		return nil, nil
	}
	out := []string{}
	err := p.ReadArray(func() error {
		s, e := p.ReadString()
		if e != nil {
			return e
		}
		out = append(out, s)
		return nil
	})
	return out, err
}

func readOptUint32s(p *jsonwire.Parser) ([]uint32, error) {
	if p.TryNull() {
		return nil, nil
	}
	out := []uint32{}
	err := p.ReadArray(func() error {
		v, e := p.ReadUint32()
		if e != nil {
			return e
		}
		out = append(out, v)
		return nil
	})
	return out, err
}

func readOptFloats(p *jsonwire.Parser) ([]float64, error) {
	if p.TryNull() {
		return nil, nil
	}
	out := []float64{}
	err := p.ReadArray(func() error {
		v, e := p.ReadFloat64()
		if e != nil {
			return e
		}
		out = append(out, v)
		return nil
	})
	return out, err
}

func parseReactorFailure(raw []byte) (reactorFailure, error) {
	var out reactorFailure
	p := jsonwire.NewParser(raw)
	if err := p.ReadObject(func(key string) error {
		switch {
		case strings.EqualFold(key, "code"):
			v, e := p.ReadString()
			out.Code = v
			return e
		case strings.EqualFold(key, "message"):
			v, e := p.ReadString()
			out.Message = v
			return e
		default:
			return p.SkipValue()
		}
	}); err != nil {
		return out, err
	}
	return out, p.EOF()
}

func parseSearchOptions(raw []byte) (searchOptions, error) {
	var o searchOptions
	p := jsonwire.NewParser(raw)
	if err := p.ReadObject(func(key string) error {
		switch {
		case strings.EqualFold(key, "profile"):
			if p.TryNull() {
				return nil
			}
			v, e := p.ReadString()
			o.Profile = v
			return e
		case strings.EqualFold(key, "profiles"):
			v, e := readOptStrings(p)
			o.Profiles = v
			return e
		case strings.EqualFold(key, "prefix"):
			if p.TryNull() {
				return nil
			}
			v, e := p.ReadString()
			o.Prefix = v
			return e
		case strings.EqualFold(key, "facets"):
			if p.TryNull() {
				return nil
			}
			v, e := p.ReadBool()
			o.Facets = v
			return e
		case strings.EqualFold(key, "sort"):
			if p.TryNull() {
				o.Sort = nil
				return nil
			}
			var srt search.Sort
			if e := p.ReadObject(func(sk string) error {
				switch {
				case strings.EqualFold(sk, "field"):
					v, err := p.ReadString()
					srt.Field = v
					return err
				case strings.EqualFold(sk, "descending"):
					v, err := p.ReadBool()
					srt.Descending = v
					return err
				default:
					return p.SkipValue()
				}
			}); e != nil {
				return e
			}
			o.Sort = &srt
			return nil
		case strings.EqualFold(key, "page"):
			if p.TryNull() {
				o.Page = nil
				return nil
			}
			var pg search.Page
			if e := p.ReadObject(func(pk string) error {
				switch {
				case strings.EqualFold(pk, "offset"):
					v, err := p.ReadInt()
					pg.Offset = v
					return err
				case strings.EqualFold(pk, "limit"):
					v, err := p.ReadInt()
					pg.Limit = v
					return err
				default:
					return p.SkipValue()
				}
			}); e != nil {
				return e
			}
			o.Page = &pg
			return nil
		case strings.EqualFold(key, "filters"):
			if p.TryNull() {
				o.Filters = nil
				return nil
			}
			flts := []search.Filter{}
			if e := p.ReadArray(func() error {
				var f search.Filter
				if fe := p.ReadObject(func(fk string) error {
					switch {
					case strings.EqualFold(fk, "field"):
						v, err := p.ReadString()
						f.Field = v
						return err
					case strings.EqualFold(fk, "any"):
						v, err := readOptStrings(p)
						f.Any = v
						return err
					case strings.EqualFold(fk, "all"):
						v, err := readOptStrings(p)
						f.All = v
						return err
					case strings.EqualFold(fk, "none"):
						v, err := readOptStrings(p)
						f.None = v
						return err
					default:
						return p.SkipValue()
					}
				}); fe != nil {
					return fe
				}
				flts = append(flts, f)
				return nil
			}); e != nil {
				return e
			}
			o.Filters = flts
			return nil
		default:
			return p.SkipValue()
		}
	}); err != nil {
		return o, err
	}
	return o, p.EOF()
}

func parseResultReference(raw []byte) (search.ResultReference, error) {
	var ref search.ResultReference
	p := jsonwire.NewParser(raw)
	if err := p.ReadObject(func(key string) error {
		switch {
		case strings.EqualFold(key, "d"):
			v, e := p.ReadUint32()
			ref.DocID = v
			return e
		case strings.EqualFold(key, "l"):
			v, e := p.ReadString()
			ref.Profile = v
			return e
		case strings.EqualFold(key, "g"):
			v, e := p.ReadString()
			ref.Generation = v
			return e
		case strings.EqualFold(key, "n"):
			v, e := p.ReadUint32()
			ref.WordCount = v
			return e
		case strings.EqualFold(key, "p"):
			v, e := readOptUint32s(p)
			ref.Positions = v
			return e
		case strings.EqualFold(key, "w"):
			v, e := readOptFloats(p)
			ref.Weights = v
			return e
		case strings.EqualFold(key, "f"):
			if p.TryNull() {
				ref.Locations = nil
				return nil
			}
			locs := []search.FieldLocation{}
			if e := p.ReadArray(func() error {
				var loc search.FieldLocation
				if le := p.ReadObject(func(lk string) error {
					switch {
					case strings.EqualFold(lk, "field"):
						v, err := p.ReadString()
						loc.Field = v
						return err
					case strings.EqualFold(lk, "wordCount"):
						v, err := p.ReadUint32()
						loc.WordCount = v
						return err
					case strings.EqualFold(lk, "positions"):
						v, err := readOptUint32s(p)
						loc.Positions = v
						return err
					case strings.EqualFold(lk, "weights"):
						v, err := readOptFloats(p)
						loc.Weights = v
						return err
					default:
						return p.SkipValue()
					}
				}); le != nil {
					return le
				}
				locs = append(locs, loc)
				return nil
			}); e != nil {
				return e
			}
			ref.Locations = locs
			return nil
		default:
			return p.SkipValue()
		}
	}); err != nil {
		return ref, err
	}
	return ref, p.EOF()
}

func parseExtraction(raw []byte) (analysis.Extraction, error) {
	var ex analysis.Extraction
	p := jsonwire.NewParser(raw)
	if err := p.ReadObject(func(key string) error {
		switch {
		case strings.EqualFold(key, "source_key"):
			v, e := p.ReadString()
			ex.SourceKey = v
			return e
		case strings.EqualFold(key, "profile"):
			v, e := p.ReadString()
			ex.Profile = v
			return e
		case strings.EqualFold(key, "language"):
			v, e := p.ReadString()
			ex.Language = v
			return e
		case strings.EqualFold(key, "display_text"):
			v, e := p.ReadString()
			ex.DisplayText = v
			return e
		case strings.EqualFold(key, "tokens"):
			if p.TryNull() {
				return nil
			}
			toks := []analysis.Token{}
			if e := p.ReadArray(func() error {
				var t analysis.Token
				if te := p.ReadObject(func(tk string) error {
					switch {
					case strings.EqualFold(tk, "text"):
						v, err := p.ReadString()
						t.Text = v
						return err
					case strings.EqualFold(tk, "start"):
						v, err := p.ReadUint32()
						t.Start = v
						return err
					case strings.EqualFold(tk, "end"):
						v, err := p.ReadUint32()
						t.End = v
						return err
					case strings.EqualFold(tk, "position"):
						v, err := p.ReadUint32()
						t.Position = v
						return err
					case strings.EqualFold(tk, "weight"):
						v, err := p.ReadUint8()
						t.Weight = v
						return err
					case strings.EqualFold(tk, "origin"):
						v, err := p.ReadString()
						t.Origin = v
						return err
					default:
						return p.SkipValue()
					}
				}); te != nil {
					return te
				}
				toks = append(toks, t)
				return nil
			}); e != nil {
				return e
			}
			ex.Tokens = toks
			return nil
		case strings.EqualFold(key, "anchors"):
			if p.TryNull() {
				return nil
			}
			ancs := []analysis.Anchor{}
			if e := p.ReadArray(func() error {
				var a analysis.Anchor
				if ae := p.ReadObject(func(ak string) error {
					switch {
					case strings.EqualFold(ak, "id"):
						v, err := p.ReadString()
						a.ID = v
						return err
					case strings.EqualFold(ak, "element"):
						v, err := p.ReadString()
						a.Element = v
						return err
					case strings.EqualFold(ak, "text"):
						v, err := p.ReadString()
						a.Text = v
						return err
					case strings.EqualFold(ak, "start_position"):
						v, err := p.ReadUint32()
						a.StartPosition = v
						return err
					case strings.EqualFold(ak, "end_position"):
						v, err := p.ReadUint32()
						a.EndPosition = v
						return err
					default:
						return p.SkipValue()
					}
				}); ae != nil {
					return ae
				}
				ancs = append(ancs, a)
				return nil
			}); e != nil {
				return e
			}
			ex.Anchors = ancs
			return nil
		case strings.EqualFold(key, "fields"):
			if p.TryNull() {
				ex.Fields = nil
				return nil
			}
			var flds analysis.Fields
			if e := p.ReadObject(func(fk string) error {
				switch {
				case strings.EqualFold(fk, "meta"):
					if p.TryNull() {
						return nil
					}
					flds.Meta = map[string]string{}
					return p.ReadObject(func(mk string) error {
						mv, err := p.ReadString()
						flds.Meta[mk] = mv
						return err
					})
				case strings.EqualFold(fk, "filters"):
					if p.TryNull() {
						return nil
					}
					flds.Filters = map[string][]string{}
					return p.ReadObject(func(mk string) error {
						mv, err := readOptStrings(p)
						flds.Filters[mk] = mv
						return err
					})
				case strings.EqualFold(fk, "sorts"):
					if p.TryNull() {
						return nil
					}
					flds.Sorts = map[string]analysis.SortValue{}
					return p.ReadObject(func(mk string) error {
						var sv analysis.SortValue
						if err := p.ReadObject(func(sk string) error {
							switch {
							case strings.EqualFold(sk, "type"):
								v, se := p.ReadString()
								sv.Type = v
								return se
							case strings.EqualFold(sk, "value"):
								v, se := p.ReadString()
								sv.Value = v
								return se
							default:
								return p.SkipValue()
							}
						}); err != nil {
							return err
						}
						flds.Sorts[mk] = sv
						return nil
					})
				default:
					return p.SkipValue()
				}
			}); e != nil {
				return e
			}
			ex.Fields = &flds
			return nil
		default:
			return p.SkipValue()
		}
	}); err != nil {
		return ex, err
	}
	return ex, p.EOF()
}

func appendUint32Array(dst []byte, xs []uint32) []byte {
	if xs == nil {
		return append(dst, "null"...)
	}
	dst = append(dst, '[')
	for i, x := range xs {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = strconv.AppendUint(dst, uint64(x), 10)
	}
	return append(dst, ']')
}

func appendFloatArray(dst []byte, xs []float64) ([]byte, error) {
	if xs == nil {
		return append(dst, "null"...), nil
	}
	dst = append(dst, '[')
	for i, x := range xs {
		if i > 0 {
			dst = append(dst, ',')
		}
		var err error
		if dst, err = jsonwire.AppendFloat(dst, x); err != nil {
			return nil, err
		}
	}
	return append(dst, ']'), nil
}

func appendRanges(dst []byte, rs []search.Range) []byte {
	if rs == nil {
		return append(dst, "null"...)
	}
	dst = append(dst, '[')
	for i, r := range rs {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, `{"start":`...)
		dst = strconv.AppendInt(dst, int64(r.Start), 10)
		dst = append(dst, `,"end":`...)
		dst = strconv.AppendInt(dst, int64(r.End), 10)
		dst = append(dst, '}')
	}
	return append(dst, ']')
}

func appendReference(dst []byte, ref search.ResultReference) ([]byte, error) {
	dst = append(dst, `{"d":`...)
	dst = strconv.AppendUint(dst, uint64(ref.DocID), 10)
	dst = append(dst, `,"l":`...)
	dst = jsonwire.AppendString(dst, ref.Profile)
	dst = append(dst, `,"g":`...)
	dst = jsonwire.AppendString(dst, ref.Generation)
	dst = append(dst, `,"n":`...)
	dst = strconv.AppendUint(dst, uint64(ref.WordCount), 10)
	dst = append(dst, `,"p":`...)
	dst = appendUint32Array(dst, ref.Positions)
	dst = append(dst, `,"w":`...)
	var err error
	if dst, err = appendFloatArray(dst, ref.Weights); err != nil {
		return nil, err
	}
	dst = append(dst, `,"f":`...)
	if ref.Locations == nil {
		dst = append(dst, "null"...)
	} else {
		dst = append(dst, '[')
		for i, loc := range ref.Locations {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, `{"field":`...)
			dst = jsonwire.AppendString(dst, loc.Field)
			dst = append(dst, `,"wordCount":`...)
			dst = strconv.AppendUint(dst, uint64(loc.WordCount), 10)
			dst = append(dst, `,"positions":`...)
			dst = appendUint32Array(dst, loc.Positions)
			dst = append(dst, `,"weights":`...)
			if dst, err = appendFloatArray(dst, loc.Weights); err != nil {
				return nil, err
			}
			dst = append(dst, '}')
		}
		dst = append(dst, ']')
	}
	return append(dst, '}'), nil
}

func appendResultData(dst []byte, d ResultData) []byte {
	dst = append(dst, '{')
	if len(d.Fields) > 0 {
		dst = append(dst, `"fields":[`...)
		for i, f := range d.Fields {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, `{"field":`...)
			dst = jsonwire.AppendString(dst, f.Field)
			dst = append(dst, `,"excerpt":`...)
			dst = jsonwire.AppendString(dst, f.Excerpt)
			dst = append(dst, `,"highlights":`...)
			dst = appendRanges(dst, f.Highlights)
			dst = append(dst, '}')
		}
		dst = append(dst, `],`...)
	}
	dst = append(dst, `"url":`...)
	dst = jsonwire.AppendString(dst, d.URL)
	dst = append(dst, `,"title":`...)
	dst = jsonwire.AppendString(dst, d.Title)
	dst = append(dst, `,"excerpt":`...)
	dst = jsonwire.AppendString(dst, d.Excerpt)
	dst = append(dst, `,"highlights":`...)
	dst = appendRanges(dst, d.Highlights)
	dst = append(dst, `,"subResults":[`...)
	for i, s := range d.SubResults {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, `{"id":`...)
		dst = jsonwire.AppendString(dst, s.ID)
		dst = append(dst, `,"title":`...)
		dst = jsonwire.AppendString(dst, s.Title)
		dst = append(dst, `,"url":`...)
		dst = jsonwire.AppendString(dst, s.URL)
		dst = append(dst, `,"excerpt":`...)
		dst = jsonwire.AppendString(dst, s.Excerpt)
		dst = append(dst, `,"highlights":`...)
		dst = appendRanges(dst, s.Highlights)
		dst = append(dst, '}')
	}
	return append(dst, `]}`...)
}

func appendAnalysisTerms(dst []byte, terms []analysis.Term) []byte {
	if terms == nil {
		return append(dst, "null"...)
	}
	dst = append(dst, '[')
	for i, t := range terms {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, `{"key":`...)
		dst = jsonwire.AppendString(dst, t.Key)
		dst = append(dst, `,"surface":`...)
		dst = jsonwire.AppendString(dst, t.Surface)
		dst = append(dst, `,"position":`...)
		dst = strconv.AppendUint(dst, uint64(t.Position), 10)
		dst = append(dst, `,"weight":`...)
		dst = strconv.AppendUint(dst, uint64(t.Weight), 10)
		dst = append(dst, `,"origin":`...)
		dst = jsonwire.AppendString(dst, t.Origin)
		dst = append(dst, `,"kind":`...)
		dst = jsonwire.AppendString(dst, t.Kind)
		if t.Variant {
			dst = append(dst, `,"variant":true`...)
		}
		dst = append(dst, '}')
	}
	return append(dst, ']')
}

func encodeReactorFailure(f reactorFailure) []byte {
	b := make([]byte, 0, 128)
	b = append(b, `{"code":`...)
	b = jsonwire.AppendString(b, f.Code)
	b = append(b, `,"message":`...)
	b = jsonwire.AppendString(b, f.Message)
	return append(b, '}')
}

func appendReactorNeed(dst []byte, n reactorNeed) []byte {
	dst = append(dst, `{"kind":`...)
	dst = strconv.AppendUint(dst, uint64(n.Kind), 10)
	dst = append(dst, `,"path":`...)
	dst = jsonwire.AppendString(dst, n.Path)
	dst = append(dst, `,"limit":`...)
	dst = strconv.AppendInt(dst, n.Limit, 10)
	dst = append(dst, `,"tokenLow":`...)
	dst = strconv.AppendUint(dst, uint64(n.TokenLow), 10)
	dst = append(dst, `,"tokenHigh":`...)
	dst = strconv.AppendUint(dst, uint64(n.TokenHigh), 10)
	return append(dst, '}')
}

func encodeWireValue(value any) ([]byte, error) {
	switch v := value.(type) {
	case reactorNeed:
		return appendReactorNeed(make([]byte, 0, 160), v), nil
	case []reactorNeed:
		b := make([]byte, 0, len(v)*160+2)
		b = append(b, '[')
		for i, n := range v {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendReactorNeed(b, n)
		}
		return append(b, ']'), nil
	case []string:
		if v == nil {
			return []byte("null"), nil
		}
		b := make([]byte, 0, len(v)*16+2)
		b = append(b, '[')
		for i, s := range v {
			if i > 0 {
				b = append(b, ',')
			}
			b = jsonwire.AppendString(b, s)
		}
		return append(b, ']'), nil
	case search.Response:
		capBytes := 64 + len(v.Results)*240
		for _, h := range v.Results {
			capBytes += len(h.Positions) * 9
			for _, loc := range h.Locations {
				capBytes += 56 + len(loc.Positions)*9
			}
		}
		b := make([]byte, 0, capBytes)
		b = append(b, `{"total":`...)
		b = strconv.AppendInt(b, int64(v.Total), 10)
		b = append(b, `,"results":[`...)
		for i, h := range v.Results {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, `{"doc":`...)
			b = strconv.AppendUint(b, uint64(h.DocID), 10)
			if h.URL != "" {
				b = append(b, `,"url":`...)
				b = jsonwire.AppendString(b, h.URL)
			}
			b = append(b, `,"score":`...)
			var err error
			if b, err = jsonwire.AppendFloat(b, h.Score); err != nil {
				return nil, err
			}
			b = append(b, `,"ref":`...)
			if b, err = appendReference(b, h.BorrowedReference()); err != nil {
				return nil, err
			}
			b = append(b, '}')
		}
		b = append(b, `],"facets":{`...)
		for fi, field := range jsonwire.SortedKeys(v.Facets) {
			if fi > 0 {
				b = append(b, ',')
			}
			b = jsonwire.AppendString(b, field)
			b = append(b, `:{`...)
			counts := v.Facets[field]
			for vi, val := range jsonwire.SortedKeys(counts) {
				if vi > 0 {
					b = append(b, ',')
				}
				b = jsonwire.AppendString(b, val)
				b = append(b, ':')
				b = strconv.AppendInt(b, int64(counts[val]), 10)
			}
			b = append(b, '}')
		}
		return append(b, `}}`...), nil
	case QueryResponse:
		capBytes := 64 + len(v.Results)*240
		for _, h := range v.Results {
			capBytes += len(h.Ref.Positions) * 9
			for _, loc := range h.Ref.Locations {
				capBytes += 56 + len(loc.Positions)*9
			}
		}
		b := make([]byte, 0, capBytes)
		b = append(b, `{"total":`...)
		b = strconv.AppendInt(b, int64(v.Total), 10)
		b = append(b, `,"results":[`...)
		for i, h := range v.Results {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, `{"doc":`...)
			b = strconv.AppendUint(b, uint64(h.DocID), 10)
			if h.URL != "" {
				b = append(b, `,"url":`...)
				b = jsonwire.AppendString(b, h.URL)
			}
			b = append(b, `,"score":`...)
			var err error
			if b, err = jsonwire.AppendFloat(b, h.Score); err != nil {
				return nil, err
			}
			b = append(b, `,"ref":`...)
			if b, err = appendReference(b, h.Ref); err != nil {
				return nil, err
			}
			b = append(b, '}')
		}
		b = append(b, `],"facets":{`...)
		for fi, field := range jsonwire.SortedKeys(v.Facets) {
			if fi > 0 {
				b = append(b, ',')
			}
			b = jsonwire.AppendString(b, field)
			b = append(b, `:{`...)
			counts := v.Facets[field]
			for vi, val := range jsonwire.SortedKeys(counts) {
				if vi > 0 {
					b = append(b, ',')
				}
				b = jsonwire.AppendString(b, val)
				b = append(b, ':')
				b = strconv.AppendInt(b, int64(counts[val]), 10)
			}
			b = append(b, '}')
		}
		return append(b, `}}`...), nil
	case ResultData:
		return appendResultData(make([]byte, 0, 512), v), nil
	case []ResultData:
		b := make([]byte, 0, len(v)*512+2)
		b = append(b, '[')
		for i, item := range v {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendResultData(b, item)
		}
		return append(b, ']'), nil
	case analysis.Analysis:
		b := make([]byte, 0, len(v.Terms)*64+64)
		b = append(b, `{"version":`...)
		b = jsonwire.AppendString(b, v.Version)
		b = append(b, `,"profile":`...)
		b = jsonwire.AppendString(b, v.Profile)
		b = append(b, `,"word_count":`...)
		b = strconv.AppendUint(b, uint64(v.WordCount), 10)
		b = append(b, `,"terms":`...)
		b = appendAnalysisTerms(b, v.Terms)
		return append(b, '}'), nil
	case []analysis.QueryWord:
		if v == nil {
			return []byte("null"), nil
		}
		b := make([]byte, 0, len(v)*128+2)
		b = append(b, '[')
		for i, qw := range v {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, `{"text":`...)
			b = jsonwire.AppendString(b, qw.Text)
			b = append(b, `,"terms":`...)
			b = appendAnalysisTerms(b, qw.Terms)
			b = append(b, '}')
		}
		return append(b, ']'), nil
	default:
		return nil, fmt.Errorf("unsupported wire output %T", value)
	}
}
