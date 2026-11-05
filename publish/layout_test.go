package publish

import (
	"gitea.local/rcarmo/tsuri/tree"
	"os"
	"testing"
)

// Structural fixtures use small limits to exercise chunked bodies and internal
// routes without allocating a production-sized corpus in every test.
func TestMain(m *testing.M) {
	tree.InlineLimit = 4 << 10
	tree.TermsRootLimit = tree.RootLimit
	os.Exit(m.Run())
}
