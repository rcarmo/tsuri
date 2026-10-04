package format

import (
	"strings"
	"testing"
)

func TestResultURLValidation(t *testing.T) {
	cases := []struct {
		url string
		ok  bool
	}{
		{"/page#old", true}, {"page?q=x#old", true}, {"../page", true},
		{"https://example.test/p", true}, {"http://example.test/p", true},
		{"/a%20b", true}, {"/café", true},
		{"", false}, {"javascript:alert(1)", false}, {"JaVaScRiPt:alert(1)", false},
		{"data:text/html,hello", false}, {"mailto:a@example.test", false},
		{"//example.test/p", false}, {"\\\\example.test/p", false},
		{"/\\example.test/p", false}, {" https://example.test", false},
		{"java\nscript:alert(1)", false}, {"/a\tb", false}, {"/a b", false},
		{"https:example.test", false}, {"https:///page", false},
		{"https://user:password@example.test", false},
	}
	for _, tc := range cases {
		t.Run(tc.url, func(t *testing.T) {
			records := []Record{
				&Fragment{URL: tc.url},
				&DocValues{Docs: []DocValue{{DocID: 1, Language: "en", URL: tc.url, Fragment: strings.Repeat("a", 64), FragStored: 1, FragSize: 1}}},
			}
			for _, r := range records {
				if err := r.Validate(); (err == nil) != tc.ok {
					t.Errorf("%T.Validate() = %v, allowed=%v", r, err, tc.ok)
				}
			}
		})
	}
}
