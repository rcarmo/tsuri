package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateJSONFraming(t *testing.T) {
	s, err := json.Marshal(candidate(1, "a"))
	if err != nil {
		t.Fatal(err)
	}
	j, err := json.Marshal(journal(PhaseHeadVisible, 1, "", "a"))
	if err != nil {
		t.Fatal(err)
	}
	store := DirStore{Dir: t.TempDir()}
	for _, tail := range []string{"", " \n\t", "{}", "null", " garbage"} {
		t.Run(tail, func(t *testing.T) {
			valid := tail == "" || tail == " \n\t"
			_, err := Unmarshal(gz(string(s) + tail))
			if (err == nil) != valid || (!valid && CodeOf(err) != CodeCorrupt) {
				t.Errorf("state framing: %v", err)
			}
			if err := os.WriteFile(filepath.Join(store.Dir, "journal.json"), append(append([]byte(nil), j...), tail...), 0600); err != nil {
				t.Fatal(err)
			}
			_, err = store.Journal()
			if (err == nil) != valid || (!valid && CodeOf(err) != CodeCorrupt) {
				t.Errorf("journal framing: %v", err)
			}
		})
	}
}
