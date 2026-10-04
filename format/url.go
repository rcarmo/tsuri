package format

import (
	"net/url"
	"strings"
	"unicode"
)

// ValidateResultURL rejects active schemes and ambiguous browser URL syntax.
// Callers may publish relative paths or credential-free HTTP(S) URLs.
func ValidateResultURL(raw string) error {
	if raw == "" || strings.HasPrefix(raw, "//") || strings.ContainsRune(raw, '\\') || strings.IndexFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return fail(CodeInvalid, "unsafe result URL")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return fail(CodeInvalid, "invalid result URL")
	}
	if u.Scheme == "" {
		if u.Host != "" {
			return fail(CodeInvalid, "result URL has an authority without a scheme")
		}
		return nil
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fail(CodeInvalid, "result URL must use HTTP or HTTPS with a host")
	}
	return nil
}
