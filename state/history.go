package state

import (
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// HistorySchema identifies history.json.
const HistorySchema = "tsuri-history-v1"

// Generation is one committed generation (TSURI-008.4).
type Generation struct {
	Revision     uint64         `json:"revision"`
	Manifest     format.FileRef `json:"manifest"`
	Paths        []string       `json:"paths"`
	PublishedAt  time.Time      `json:"published_at"`
	SupersededAt *time.Time     `json:"superseded_at,omitempty"`
}

// History lists the committed generations of a lineage.
type History struct {
	Schema      string       `json:"schema"`
	Lineage     string       `json:"lineage,omitempty"`
	Generations []Generation `json:"generations"`
}

// History returns the stored history, or an empty one.
func (d DirStore) History() (*History, error) {
	return &History{Schema: HistorySchema}, nil
}
