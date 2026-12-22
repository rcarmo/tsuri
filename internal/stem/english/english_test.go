package english

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/stem/snowball"
)

func TestReviewedSnowballEnglishVectors(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testdata", "snowball", "english.sample.txt")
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
	if count != 1067 {
		t.Fatalf("checked %d English vectors, want 1067", count)
	}
}

func TestEnglishExceptionsAndEdgeInputs(t *testing.T) {
	cases := [][2]string{
		{"", ""},
		{"skis", "skis"},
		{"dying", "die"},
		{"lying", "lie"},
		{"tying", "tie"},
		{"news", "news"},
		{"generously", "generous"},
		{"communism", "communism"},
		{"university's", "universiti"},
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
