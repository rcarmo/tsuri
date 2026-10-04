// Command analysis-eval measures Portuguese retrieval keys against a
// Snowball vocabulary file, one word per line. See
// docs/spec/TSURI-003-analysis.md.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
)

type rule struct {
	name string
	keys func(string) []string
}

func main() {
	vocab := flag.String("pt", "", "Portuguese voc.txt")
	flag.Parse()
	if *vocab == "" {
		fmt.Fprintln(os.Stderr, "usage: analysis-eval -pt voc.txt")
		os.Exit(2)
	}
	words, err := readWords(*vocab)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	p := analysis.ProfileFor("pt")
	rules := []rule{
		{"Fold, then stem", func(w string) []string { return []string{p.Stem(analysis.Fold(w))} }},
		{"tsuri-analysis-v0 pt", func(w string) []string {
			k, v, ok := p.Keys(w)
			if ok {
				return []string{k, v}
			}
			return []string{k}
		}},
	}
	classes := map[string][]string{}
	for _, w := range words {
		classes[p.Stem(w)] = append(classes[p.Stem(w)], w)
	}
	vocabSet := map[string]bool{}
	for _, w := range words {
		vocabSet[w] = true
	}
	fmt.Printf("%d words, %d Snowball classes\n", len(words), len(classes))
	for _, r := range rules {
		report(r, words, classes, vocabSet)
	}
}

func readWords(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var words []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		if w := strings.TrimSpace(s.Text()); w != "" {
			words = append(words, w)
		}
	}
	return words, s.Err()
}

func report(r rule, words []string, classes map[string][]string, vocab map[string]bool) {
	set := func(w string) map[string]bool {
		m := map[string]bool{}
		for _, k := range r.keys(w) {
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
	fold := analysis.Fold
	exact := 0
	for _, w := range words {
		if hit(w, fold(w)) && hit(fold(w), w) {
			exact++
		}
	}
	var pairs, aa, au, ua, uu int
	for _, ws := range classes {
		for i := range ws {
			for j := range ws {
				if i == j {
					continue
				}
				pairs++
				aa += b(hit(ws[i], ws[j]))
				au += b(hit(ws[i], fold(ws[j])))
				ua += b(hit(fold(ws[i]), ws[j]))
				uu += b(hit(fold(ws[i]), fold(ws[j])))
			}
		}
	}
	plurals, pluralHits := 0, 0
	for _, w := range words {
		base, ok := strings.CutSuffix(w, "ão")
		if !ok {
			continue
		}
		for _, end := range []string{"ões", "ães", "ãos"} {
			pl := base + end
			if !vocab[pl] {
				continue
			}
			plurals++
			if hit(w, pl) && hit(w, fold(pl)) && hit(fold(w), pl) && hit(fold(w), fold(pl)) {
				pluralHits++
			}
		}
	}
	// Classes sharing any key with another class, counted by union-find.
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
	owner := map[string]string{}
	for class, ws := range classes {
		for _, w := range ws {
			for _, k := range r.keys(w) {
				if o, ok := owner[k]; ok {
					parent[find(o)] = find(class)
				} else {
					owner[k] = class
				}
			}
		}
	}
	roots := map[string]bool{}
	for class := range classes {
		roots[find(class)] = true
	}
	pct := func(n int) string { return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(pairs)) }
	fmt.Printf("%s: exact %.1f%%; pairs %s %s %s %s; -ão plurals %d of %d; merged classes %d\n",
		r.name, 100*float64(exact)/float64(len(words)), pct(aa), pct(au), pct(ua), pct(uu),
		pluralHits, plurals, len(classes)-len(roots))
}

func b(v bool) int {
	if v {
		return 1
	}
	return 0
}
