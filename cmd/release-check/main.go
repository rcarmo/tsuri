// release-check validates recorded acceptance without executing or inventing it.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/internal/evidence"
)

func main() {
	root := flag.String("root", ".", "repository root")
	report := flag.String("report", "tests/release-report.json", "release report path relative to root, or absolute")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "release-check: no positional arguments accepted")
		os.Exit(2)
	}
	path := *report
	if !filepath.IsAbs(path) {
		path = filepath.Join(*root, path)
	}
	if err := evidence.CheckRelease(*root, path); err != nil {
		fmt.Fprintln(os.Stderr, "release-check:", err)
		os.Exit(1)
	}
	fmt.Println("Release evidence complete for the report revision; no scenarios executed by this command.")
}
