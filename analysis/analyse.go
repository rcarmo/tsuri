package analysis

// AnalyserVersion identifies the term analysis rules. Indexes built with a
// different version are incompatible.
const AnalyserVersion = "tsuri-analysis-v0"

// Term kinds.
const (
	KindWord     = "word"
	KindCompound = "compound"
	KindEmoji    = "emoji"
)

// Term is one searchable occurrence. Key is the retrieval key: the surface
// with diacritics removed, then stemmed under the profile. Surface is the
// lower-cased spelling before diacritic removal. Several terms can share a
// display-token position.
type Term struct {
	Key      string `json:"key"`
	Surface  string `json:"surface"`
	Position uint32 `json:"position"`
	Weight   uint8  `json:"weight"`
	Origin   string `json:"origin"`
	Kind     string `json:"kind"`
}

// Analysis is the analysed form of one document.
type Analysis struct {
	Version   string `json:"version"`
	Profile   string `json:"profile"`
	WordCount uint32 `json:"word_count"`
	Terms     []Term `json:"terms"`
}

// AnalyseDocument derives terms from an extraction. Not implemented yet.
func AnalyseDocument(e Extraction) Analysis {
	return Analysis{}
}

// QueryWord is one space-delimited query word and its terms.
type QueryWord struct {
	Text  string `json:"text"`
	Terms []Term `json:"terms"`
}

// AnalyseQuery analyses a query. Not implemented yet.
func AnalyseQuery(query, language string) []QueryWord {
	return nil
}
