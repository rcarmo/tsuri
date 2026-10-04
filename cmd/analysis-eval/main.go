// Command analysis-eval measures Portuguese retrieval-key rules against a
// Snowball vocabulary file, one word per line. Snowball's stems of the
// listed (accented) words define reference classes; they are a
// morphological proxy, not relevance judgements. See
// docs/spec/TSURI-003-analysis.md.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
)

// keyFunc returns the retrieval keys of a lower-cased word.
type keyFunc func(string) []string

type rule struct {
	name string
	keys keyFunc
}

// ratio is a raw count over a denominator.
type ratio struct{ N, D int }

func (r ratio) String() string {
	if r.D == 0 {
		return "0/0"
	}
	return fmt.Sprintf("%d/%d (%.1f%%)", r.N, r.D, 100*float64(r.N)/float64(r.D))
}

type result struct {
	Exact              ratio // words found by their folded spelling and vice versa
	SameAccent         ratio // ordered class pairs, document and query accented
	DocAccented        ratio // document accented, query folded
	QueryAccented      ratio // document folded, query accented
	NeitherAccented    ratio // both folded
	Plurals            ratio // -ão/-ões|-ães|-ãos pairs found in all four combinations
	Classes            int   // Snowball reference classes
	Components         int   // connected components after joining classes that share a key
	ClassesInMulti     int   // classes in components with more than one class
	NewlyConnected     int   // class pairs sharing a key that share none under the baseline
	NewlyConnectedList []connection
}

type connection struct {
	Key           string
	ClassA, WordA string
	ClassB, WordB string
}

func main() {
	vocab := flag.String("pt", "", "Portuguese voc.txt")
	examples := flag.Int("examples", 10, "newly connected class pairs to list per rule")
	focus := flag.String("focus", "moraes", "comma-separated words whose new connections are always listed")
	flag.Parse()
	if *vocab == "" {
		fmt.Fprintln(os.Stderr, "usage: analysis-eval -pt voc.txt [-examples n] [-focus w1,w2]")
		os.Exit(2)
	}
	f, err := os.Open(*vocab)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	words, err := readWords(f)
	f.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	p := analysis.ProfileFor("pt")
	rules := portugueseRules(p.Stem, analysis.Fold)
	baseline := rules[1].keys
	fmt.Printf("%d words\n", len(words))
	for _, r := range rules {
		res := evaluate(words, p.Stem, analysis.Fold, r.keys, baseline)
		fmt.Printf("\n%s\n", r.name)
		fmt.Printf("  exact form, both directions: %v\n", res.Exact)
		fmt.Printf("  class pairs acc/acc %v, acc/unacc %v, unacc/acc %v, unacc/unacc %v\n", res.SameAccent, res.DocAccented, res.QueryAccented, res.NeitherAccented)
		fmt.Printf("  -ão plural pairs, all four combinations: %v\n", res.Plurals)
		fmt.Printf("  classes %d, components %d (reduction %d), classes in multi-class components %d\n", res.Classes, res.Components, res.Classes-res.Components, res.ClassesInMulti)
		fmt.Printf("  class pairs newly sharing a key versus stem then fold: %d\n", res.NewlyConnected)
		focused := map[string]bool{}
		for _, w := range strings.Split(*focus, ",") {
			focused[strings.TrimSpace(w)] = true
		}
		shown := 0
		for _, c := range res.NewlyConnectedList {
			if shown < *examples || focused[c.WordA] || focused[c.WordB] {
				fmt.Printf("    %s: %s (%s) ~ %s (%s)\n", c.Key, c.WordA, c.ClassA, c.WordB, c.ClassB)
				shown++
			}
		}
	}
}

// portugueseRules returns the compared rules. Index 1 is the baseline.
func portugueseRules(stem, fold func(string) string) []rule {
	none := func(w string) string { return w }
	build := func(prep func(string) string, variant bool) keyFunc {
		return func(w string) []string {
			k := fold(stem(prep(w)))
			if variant {
				if v := fold(stem(prep(fold(w)))); v != k {
					return []string{k, v}
				}
			}
			return []string{k}
		}
	}
	both := func(w string) string { return analysis.PortuguesePlural(analysis.PortugueseRestore(w)) }
	return []rule{
		{"fold then stem", func(w string) []string { return []string{stem(fold(w))} }},
		{"stem then fold (baseline)", build(none, false)},
		{"+ variant", build(none, true)},
		{"+ restoration", build(analysis.PortugueseRestore, false)},
		{"+ plural", build(analysis.PortuguesePlural, false)},
		{"+ restoration + plural", build(both, false)},
		{"+ restoration + plural + variant (tsuri-analysis-v1)", build(both, true)},
	}
}

func readWords(r io.Reader) ([]string, error) {
	var words []string
	s := bufio.NewScanner(r)
	for s.Scan() {
		if w := strings.TrimSpace(s.Text()); w != "" {
			words = append(words, w)
		}
	}
	return words, s.Err()
}

func evaluate(words []string, stem, fold func(string) string, keys, baseline keyFunc) result {
	var res result
	classOf := map[string]string{}
	classes := map[string][]string{}
	vocab := map[string]bool{}
	for _, w := range words {
		c := stem(w)
		classOf[w] = c
		classes[c] = append(classes[c], w)
		vocab[w] = true
	}
	res.Classes = len(classes)
	set := func(w string) map[string]bool {
		m := map[string]bool{}
		for _, k := range keys(w) {
			m[k] = true
		}
		return m
	}
	hit := func(doc, query string) bool {
		d := set(doc)
		for k := range set(query) {
			if d[k] {
				return true
			}
		}
		return false
	}
	add := func(r *ratio, ok bool) {
		r.D++
		if ok {
			r.N++
		}
	}
	for _, w := range words {
		add(&res.Exact, hit(w, fold(w)) && hit(fold(w), w))
	}
	for _, ws := range classes {
		for i := range ws {
			for j := range ws {
				if i == j {
					continue
				}
				add(&res.SameAccent, hit(ws[i], ws[j]))
				add(&res.DocAccented, hit(ws[i], fold(ws[j])))
				add(&res.QueryAccented, hit(fold(ws[i]), ws[j]))
				add(&res.NeitherAccented, hit(fold(ws[i]), fold(ws[j])))
			}
		}
	}
	for _, w := range words {
		base, ok := strings.CutSuffix(w, "ão")
		if !ok {
			continue
		}
		for _, end := range []string{"ões", "ães", "ãos"} {
			if pl := base + end; vocab[pl] {
				add(&res.Plurals, hit(w, pl) && hit(w, fold(pl)) && hit(fold(w), pl) && hit(fold(w), fold(pl)))
			}
		}
	}

	// Classes are joined when any of their words share a key.
	byKey := classesByKey(words, classOf, keys)
	parent := map[string]string{}
	var find func(string) string
	find = func(a string) string {
		if p, ok := parent[a]; ok && p != a {
			parent[a] = find(p)
			return parent[a]
		}
		parent[a] = a
		return a
	}
	for _, cs := range byKey {
		for _, c := range cs.classes[1:] {
			parent[find(c)] = find(cs.classes[0])
		}
	}
	size := map[string]int{}
	for c := range classes {
		size[find(c)]++
	}
	res.Components = len(size)
	for _, n := range size {
		if n > 1 {
			res.ClassesInMulti += n
		}
	}

	// Class pairs sharing a key now but no key under the baseline.
	old := map[[2]string]bool{}
	for _, cs := range classesByKey(words, classOf, baseline) {
		for i := range cs.classes {
			for j := i + 1; j < len(cs.classes); j++ {
				old[[2]string{cs.classes[i], cs.classes[j]}] = true
			}
		}
	}
	seen := map[[2]string]bool{}
	keysSorted := make([]string, 0, len(byKey))
	for k := range byKey {
		keysSorted = append(keysSorted, k)
	}
	sort.Strings(keysSorted)
	for _, k := range keysSorted {
		cs := byKey[k]
		for i := range cs.classes {
			for j := i + 1; j < len(cs.classes); j++ {
				pair := [2]string{cs.classes[i], cs.classes[j]}
				if old[pair] || seen[pair] {
					continue
				}
				seen[pair] = true
				res.NewlyConnectedList = append(res.NewlyConnectedList, connection{
					Key: k, ClassA: pair[0], WordA: cs.word[pair[0]], ClassB: pair[1], WordB: cs.word[pair[1]],
				})
			}
		}
	}
	res.NewlyConnected = len(res.NewlyConnectedList)
	return res
}

type keyClasses struct {
	classes []string          // sorted, unique
	word    map[string]string // first word, in vocabulary order, per class
}

func classesByKey(words []string, classOf map[string]string, keys keyFunc) map[string]*keyClasses {
	out := map[string]*keyClasses{}
	for _, w := range words {
		c := classOf[w]
		for _, k := range keys(w) {
			kc := out[k]
			if kc == nil {
				kc = &keyClasses{word: map[string]string{}}
				out[k] = kc
			}
			if _, ok := kc.word[c]; !ok {
				kc.word[c] = w
				kc.classes = append(kc.classes, c)
			}
		}
	}
	for _, kc := range out {
		sort.Strings(kc.classes)
	}
	return out
}
