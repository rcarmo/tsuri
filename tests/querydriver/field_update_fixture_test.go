package querydriver

import "testing"

func TestFieldUpdateFixtures(t *testing.T) {
	for _, mode := range []string{"profile", "title", "body", "stats"} {
		t.Run(mode, func(t *testing.T) {
			if err := fieldUpdate(mode); err != nil {
				t.Fatal(err)
			}
		})
	}
}
