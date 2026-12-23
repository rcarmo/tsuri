package analysis

import (
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/grapheme"
	"github.com/rivo/uniseg"
)

func splitWithUniseg(s string) []string {
	var out []string
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		out = append(out, g.Str())
	}
	return out
}

func splitWithInternal(s string) []string {
	var out []string
	state := -1
	for len(s) > 0 {
		var c string
		c, s, state = grapheme.FirstInString(s, state)
		out = append(out, c)
	}
	return out
}

func TestGraphemeDifferentialOracle(t *testing.T) {
	samples := []string{
		"",
		"plain ascii",
		"garça café\r\nlinha\ndois",
		"🐟🇵🇹🇺🇸🏳️‍🌈👩‍👩‍👧‍👦👍🏽👨🏿‍💻",
		"한글 가나다",
		"e\u0301 a\u0300\u0316 \u200d",
	}
	var b strings.Builder
	for r := rune(0); r <= 0x10FFFF; r += 97 {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		b.WriteRune(r)
	}
	samples = append(samples, b.String())

	for i, s := range samples {
		got := splitWithInternal(s)
		want := splitWithUniseg(s)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("sample %d grapheme mismatch: got %d clusters, want %d", i, len(got), len(want))
		}
	}
}
