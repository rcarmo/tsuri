package index

import "gitea.local/rcarmo/tsuri/format"

// HotPostings uses the complete ordinary-leaf payload, excluding compression.
func HotPostings(analyser, profile string, term format.TermPostings, leafBytes int) (bool, error) {
	leaf := &format.PostingsLeaf{Analyser: analyser, Profile: profile, Terms: []format.TermPostings{term}}
	if err := leaf.Validate(); err != nil {
		return false, err
	}
	size, err := format.PayloadSize(leaf)
	return size > leafBytes, err
}
