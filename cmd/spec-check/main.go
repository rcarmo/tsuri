// spec-check validates the planning seed; it does not run behavioural tests.
package main

import (
	"flag"
	"fmt"
	"os"

	"gitea.local/rcarmo/tsuri/internal/specseed"
)

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "spec-check: no positional arguments accepted")
		os.Exit(2)
	}
	counts, err := specseed.Check(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "spec-check:", err)
		os.Exit(1)
	}
	fmt.Printf("Seed integrity OK (planning only): %d standalone requirements, %d standalone scenarios; %d external requirements, %d external scenarios checked but excluded from standalone. No behavioural tests executed.\n", counts.Requirements, counts.Scenarios, counts.ExternalRequirements, counts.ExternalScenarios)
}
