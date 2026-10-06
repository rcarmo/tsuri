package format

import "strings"

// SearchFieldName reports a public searchable field identity.
func SearchFieldName(name string) bool {
	return FieldText(name) && (name == "body" || name == "title" || (strings.HasPrefix(name, "meta:") && len(name) > 5 && name != "meta:title"))
}

func validateFieldRoots(l LanguageRoot) error {
	body, title := false, false
	for i, f := range l.Fields {
		if !SearchFieldName(f.Name) {
			return fail(CodeInvalid, "invalid search field %q", f.Name)
		}
		if i > 0 && l.Fields[i-1].Name >= f.Name {
			return orderOrDuplicate(l.Fields[i-1].Name == f.Name, "search field %q", f.Name)
		}
		if f.Documents == 0 || f.Documents > l.Documents {
			return fail(CodeInvalid, "field %q document count %d", f.Name, f.Documents)
		}
		switch f.Name {
		case "body":
			body = true
			if f.Documents != l.Documents || f.TotalWords != l.TotalWords {
				return fail(CodeInvalid, "body statistics differ from profile %q", l.Profile)
			}
		case "title":
			title = true
			if f.Documents != l.Documents {
				return fail(CodeInvalid, "title membership differs from profile %q", l.Profile)
			}
		}
		if f.Postings != (Descriptor{}) {
			if err := checkDescriptor(f.Postings, KindDirectory); err != nil {
				return err
			}
		}
		if err := checkDescriptor(f.QueryStats, KindDirectory); err != nil {
			return err
		}
	}
	if !body || !title {
		return fail(CodeInvalid, "profile %q lacks body or title field", l.Profile)
	}
	return nil
}
