package portuguese

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/stem/snowball"
)

func TestReviewedSnowballPortugueseVectors(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testdata", "snowball", "portuguese.sample.txt")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	reused := snowball.NewEnv("")
	scanner := bufio.NewScanner(f)
	count := 0
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		word, want, ok := strings.Cut(line, " ")
		if !ok {
			t.Fatalf("malformed vector line %q", line)
		}
		fresh := snowball.NewEnv(word)
		Stem(fresh)
		if got := fresh.Current(); got != want {
			t.Fatalf("fresh Stem(%q) = %q, want %q", word, got, want)
		}
		reused.SetCurrent(word)
		Stem(reused)
		if got := reused.Current(); got != want {
			t.Fatalf("reused Stem(%q) = %q, want %q", word, got, want)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 801 {
		t.Fatalf("checked %d Portuguese vectors, want 801", count)
	}
}

func TestPortugueseNasalAndEdgeInputs(t *testing.T) {
	cases := [][2]string{
		{"", ""},
		{"ações", "açõ"},
		{"corações", "coraçõ"},
		{"pães", "pã"},
		{"alemães", "alemã"},
		{"organizações", "organiz"},
	}
	env := snowball.NewEnv("")
	for _, tc := range cases {
		env.SetCurrent(tc[0])
		Stem(env)
		if got := env.Current(); got != tc[1] {
			t.Errorf("Stem(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}
