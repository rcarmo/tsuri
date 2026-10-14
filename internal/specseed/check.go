// Package specseed checks the planning seed against its feature inventory.
// It does not execute Gherkin steps or verify product behaviour.
package specseed

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	standalone = "tsuri-standalone"
	external   = "consumer-external"
)

type requirement struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	Scenarios []string `json:"scenarios"`
	Profile   string   `json:"profile"`
}
type scenario struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Requirements   []string        `json:"requirements"`
	Feature        string          `json:"feature"`
	Profile        string          `json:"profile"`
	Status         string          `json:"status"`
	ExecutableTest json.RawMessage `json:"executable_test"`
	Evidence       json.RawMessage `json:"evidence"`
}
type seed struct {
	Schema       string        `json:"schema"`
	Status       string        `json:"status"`
	Date         string        `json:"date"`
	Note         string        `json:"note"`
	Requirements []requirement `json:"requirements"`
	Scenarios    []scenario    `json:"scenarios"`
}

// Counts counts seed entries, not tested acceptance criteria. External entries
// are checked for integrity but excluded from standalone totals.
type Counts struct {
	Requirements         int
	Scenarios            int
	ExternalRequirements int
	ExternalScenarios    int
}

func validProfile(p string) bool { return p == standalone || p == external }

func unique(ids []string, owner string) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s: empty mapping", owner)
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("%s: empty mapping ID", owner)
		}
		if out[id] {
			return nil, fmt.Errorf("%s: duplicate mapping reference %s", owner, id)
		}
		out[id] = true
	}
	return out, nil
}

func safeFeature(root, path, profile string) (string, error) {
	prefix := "specs/features/"
	if profile == external {
		prefix = "specs/external/"
	}
	if !filepath.IsLocal(path) || strings.Contains(path, "\\") || filepath.ToSlash(filepath.Clean(path)) != path || !strings.HasPrefix(path, prefix) || filepath.Ext(path) != ".feature" {
		return "", fmt.Errorf("unsafe or mismatched feature path %q", path)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, path))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || !filepath.IsLocal(rel) || !strings.HasPrefix(filepath.ToSlash(rel), prefix) {
		return "", fmt.Errorf("feature path escapes profile directory: %q", path)
	}
	return path, nil
}

type featureScenario struct {
	title string
	tags  map[string]bool
}

var header = regexp.MustCompile(`^Scenario(?: Outline)?:\s*(.*?)\s*$`)

// scanFeature deliberately recognizes only ordinary Scenario/Scenario Outline
// headers and immediately preceding tag lines. This is not a Gherkin parser.
// seedExemptFeature recognises operational acceptance suites that intentionally
// live outside the planning-only traceability seed.
func seedExemptFeature(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	for _, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if header.MatchString(line) {
			return false, nil
		}
		if strings.HasPrefix(line, "@") {
			for _, tag := range strings.Fields(line) {
				if tag == "@seed-exempt" {
					return true, nil
				}
			}
		}
		return false, nil
	}
	return false, nil
}

func scanFeature(path string) (map[string]featureScenario, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := make(map[string]featureScenario)
	tags := make(map[string]bool)
	for i, raw := range strings.Split(string(b), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		if strings.HasPrefix(line, "@") {
			for _, tag := range strings.Fields(line) {
				if !strings.HasPrefix(tag, "@") {
					return nil, fmt.Errorf("%s:%d: malformed tag line", path, i+1)
				}
				if tags[tag[1:]] {
					return nil, fmt.Errorf("%s:%d: duplicate tag %s", path, i+1, tag)
				}
				tags[tag[1:]] = true
			}
			continue
		}
		if m := header.FindStringSubmatch(line); m != nil {
			id := ""
			for tag := range tags {
				if strings.HasPrefix(tag, "SC-") {
					if id != "" {
						return nil, fmt.Errorf("%s:%d: multiple SC tags", path, i+1)
					}
					id = tag
				}
			}
			if id == "" || strings.TrimSpace(m[1]) == "" {
				return nil, fmt.Errorf("%s:%d: scenario missing SC tag or title", path, i+1)
			}
			if _, exists := out[id]; exists {
				return nil, fmt.Errorf("%s: duplicate scenario %s", path, id)
			}
			out[id] = featureScenario{m[1], tags}
			tags = make(map[string]bool)
			continue
		}
		tags = make(map[string]bool)
	}
	return out, nil
}

// Check validates only planning-seed IDs, mappings, statuses and feature headers.
// It does not interpret step prose, execute scenarios, or establish release evidence.
func Check(root string) (Counts, error) {
	var counts Counts
	b, err := os.ReadFile(filepath.Join(root, "specs/tsuri-traceability-seed.json"))
	if err != nil {
		return counts, err
	}
	var doc seed
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return counts, fmt.Errorf("seed JSON: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return counts, fmt.Errorf("seed JSON: trailing data")
	}
	if len(doc.Requirements) == 0 || len(doc.Scenarios) == 0 {
		return counts, fmt.Errorf("seed inventory must not be empty")
	}
	if doc.Schema != "tsuri-traceability-seed-v1" || doc.Status != "planning-only" {
		return counts, fmt.Errorf("only planning-only tsuri-traceability-seed-v1 is supported")
	}
	reqs := make(map[string]requirement)
	scs := make(map[string]scenario)
	reqRefs := make(map[string]map[string]bool)
	scRefs := make(map[string]map[string]bool)
	for _, r := range doc.Requirements {
		if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.Title) == "" || !validProfile(r.Profile) || r.Status != "planned" {
			return counts, fmt.Errorf("invalid requirement %q: ID/title/profile/status", r.ID)
		}
		if _, ok := reqs[r.ID]; ok {
			return counts, fmt.Errorf("duplicate requirement %s", r.ID)
		}
		refs, err := unique(r.Scenarios, r.ID)
		if err != nil {
			return counts, err
		}
		reqs[r.ID], reqRefs[r.ID] = r, refs
		if r.Profile == external {
			counts.ExternalRequirements++
		} else {
			counts.Requirements++
		}
	}
	for _, s := range doc.Scenarios {
		if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.Title) == "" || !validProfile(s.Profile) || s.Status != "specified-not-implemented" {
			return Counts{}, fmt.Errorf("invalid scenario %q: ID/title/profile/status", s.ID)
		}
		if strings.TrimSpace(string(s.ExecutableTest)) != "null" || strings.TrimSpace(string(s.Evidence)) != "null" {
			return Counts{}, fmt.Errorf("%s: executable_test and evidence must be null", s.ID)
		}
		if _, ok := scs[s.ID]; ok {
			return Counts{}, fmt.Errorf("duplicate scenario %s", s.ID)
		}
		if _, err := safeFeature(root, s.Feature, s.Profile); err != nil {
			return Counts{}, fmt.Errorf("%s: %w", s.ID, err)
		}
		refs, err := unique(s.Requirements, s.ID)
		if err != nil {
			return Counts{}, err
		}
		scs[s.ID], scRefs[s.ID] = s, refs
		if s.Profile == external {
			counts.ExternalScenarios++
		} else {
			counts.Scenarios++
		}
	}
	for id, r := range reqs {
		for sid := range reqRefs[id] {
			s, ok := scs[sid]
			if !ok || !scRefs[sid][id] || s.Profile != r.Profile {
				return Counts{}, fmt.Errorf("%s: invalid or nonreciprocal scenario mapping %s", id, sid)
			}
		}
	}
	for id := range scs {
		for rid := range scRefs[id] {
			r, ok := reqs[rid]
			if !ok || !reqRefs[rid][id] || r.Profile != scs[id].Profile {
				return Counts{}, fmt.Errorf("%s: invalid or nonreciprocal requirement mapping %s", id, rid)
			}
		}
	}
	seen := make(map[string]bool)
	for _, dir := range []string{"specs/features", "specs/external"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".feature" {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			profile := standalone
			if dir == "specs/external" {
				profile = external
			}
			if _, err = safeFeature(root, rel, profile); err != nil {
				return err
			}
			exempt, err := seedExemptFeature(path)
			if err != nil {
				return err
			}
			if exempt {
				return nil
			}
			found, err := scanFeature(path)
			if err != nil {
				return err
			}
			for id, f := range found {
				s, ok := scs[id]
				if !ok || seen[id] || s.Feature != rel || s.Profile != profile {
					return fmt.Errorf("%s: unindexed, duplicated or misplaced feature scenario %s", rel, id)
				}
				if f.title != s.Title {
					return fmt.Errorf("%s: title mismatch for %s", rel, id)
				}
				for tag := range f.tags {
					if strings.HasPrefix(tag, "TSURI-") && !scRefs[id][tag] {
						return fmt.Errorf("%s: unexpected requirement tag %s for %s", rel, tag, id)
					}
				}
				for rid := range scRefs[id] {
					if !f.tags[rid] {
						return fmt.Errorf("%s: missing requirement tag %s for %s", rel, rid, id)
					}
				}
				seen[id] = true
			}
			return nil
		})
		if err != nil {
			return Counts{}, err
		}
	}
	for id := range scs {
		if !seen[id] {
			return Counts{}, fmt.Errorf("scenario %s missing from feature inventory", id)
		}
	}
	return counts, nil
}
