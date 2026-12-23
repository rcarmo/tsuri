package analysis

import "unicode"

// IsCJKRune reports whether r is a Han ideograph, Hiragana or Katakana character
// that appears in unspaced text and is segmented into a per-character token.
func IsCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		r == '\u3005' || r == '\u30fc' || r == '\uff70'
}

// IsCJKDelimiter reports CJK and fullwidth punctuation that separates tokens.
func IsCJKDelimiter(r rune) bool {
	if IsCJKRune(r) || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || unicode.Is(unicode.So, r) {
		return false
	}
	return (r >= 0x3000 && r <= 0x303f) || (r >= 0xff01 && r <= 0xff65)
}
