package analysis

import (
	"strings"
	"testing"
	"unsafe"
)

func TestExtractionRetainsOwnedDisplaySpans(t *testing.T) {
	e, err := ExtractText("heron café 🙂", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range e.Tokens {
		if token.Text != e.DisplayText[token.Start:token.End] {
			t.Fatal("display coordinates differ")
		}
		if unsafe.StringData(token.Text) != unsafe.StringData(e.DisplayText[token.Start:token.End]) {
			t.Fatal("token copies an already owned display span")
		}
	}
}

func TestPlainTextExtractionStorage(t *testing.T) {
	input := strings.Repeat("heron ", 3000)
	var e Extraction
	measured := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			var err error
			e, err = ExtractText(input, "en", 24)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	if len(e.Tokens) != 3000 || e.DisplayText != strings.TrimSpace(input) {
		t.Fatal("extraction semantics changed")
	}
	t.Logf("extraction %d bytes/op", measured.AllocedBytesPerOp())
	if measured.AllocedBytesPerOp() > 320<<10 {
		t.Fatalf("extraction allocated %d bytes; want <=320 KiB", measured.AllocedBytesPerOp())
	}
}

func TestInvisibleInputDoesNotReserveDisplayStorage(t *testing.T) {
	var b text
	b.add(strings.Repeat(" \u200b\u2060\n", 10000), style{origin: originBody})
	if len(b.runes) != 0 || cap(b.runes) != 0 || cap(b.styles) != 0 {
		t.Fatal("discarded input reserved display storage")
	}
}
