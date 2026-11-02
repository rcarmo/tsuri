package analysis

import (
	"reflect"
	"regexp"
	"testing"
)

func TestSortNumberGrammar(t *testing.T) {
	grammar := regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
	alphabet := "01.eE+-x"
	var compare func(string, int)
	compare = func(value string, remaining int) {
		if isNumberText(value) != grammar.MatchString(value) {
			t.Fatalf("numeric scanner differs for %q", value)
		}
		if remaining == 0 {
			return
		}
		for _, char := range alphabet {
			compare(value+string(char), remaining-1)
		}
	}
	compare("", 4)
	for _, value := range []string{"0", "-0", "001", "1.25", "-12e+3", "2E-4", "1e400", "", "+1", " 1", "1 ", ".1", "1.", "1e", "1e+", "--1", "1_000", "NaN", "Inf", "１２", "1\n"} {
		want := SortString
		if grammar.MatchString(value) && value != "1e400" {
			want = SortNumber
		}
		if got := sortValue(value); got.Type != want {
			t.Fatalf("grammar %q type%s want%s", value, got.Type, want)
		}
	}
}

func TestSortCanonicalNumbers(t *testing.T) {
	for input, want := range map[string]string{"-0": "0", "-0.00": "0", "0012.50": "12.5", "1e20": "1e+20", "2E-4": "0.0002", "5e-324": "5e-324"} {
		if got := sortValue(input); got.Type != SortNumber || got.Value != want {
			t.Fatalf("sort %q: %+v, want numeric %q", input, got, want)
		}
	}
}

func TestFieldText(t *testing.T) {
	doc := `<html lang="en"><head><title data-tsuri-meta="title"> A  title </title>
<script data-tsuri-filter="tag">secret</script></head>
<body><p data-tsuri-filter="tag">one<script>hidden</script> <b>two</b></p>
<div data-pagefind-sort="n"><p>1</p><p>5</p></div>
<span data-tsuri-filter="tag:">empty</span><span data-tsuri-sort="big:1e400"></span>
<span data-tsuri-sort="neg:-0.0"></span><p>Body</p></body></html>`
	e, err := ExtractHTML("k", []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := &Fields{
		Meta:    map[string]string{"title": "A title"},
		Filters: map[string][]string{"tag": {"one two"}},
		Sorts: map[string]SortValue{
			"n":   {Type: SortString, Value: "1 5"},
			"big": {Type: SortString, Value: "1e400"},
			"neg": {Type: SortNumber, Value: "0"},
		},
	}
	if !reflect.DeepEqual(e.Fields, want) {
		t.Fatalf("fields %+v, want %+v", e.Fields, want)
	}
	if e, _ := ExtractHTML("k", []byte(`<p>No fields</p>`)); e.Fields != nil {
		t.Fatalf("fields without attributes: %+v", e.Fields)
	}
}
