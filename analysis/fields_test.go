package analysis

import (
	"reflect"
	"testing"
)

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
