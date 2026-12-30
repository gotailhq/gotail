// Package slugs makes the end of an address out of a name.
package slugs

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// OfTitle is Of for the title of a page, as the admin does it in slugify in frontend/src/format.ts.
func OfTitle(title string) string { return Of(strings.NewReplacer("'", "", "’", "").Replace(title)) }

// Of reduces a name to lower-case ASCII letters and digits, with dashes between them.
func Of(name string) string {
	name = norm.NFC.String(strings.ToLower(name))
	isUkrainian := strings.ContainsAny(name, "іїєґ")
	var b strings.Builder
	for _, letter := range name {
		for _, r := range latin(letter, isUkrainian) {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				b.WriteRune(r)
			} else if s := b.String(); s != "" && !strings.HasSuffix(s, "-") {
				b.WriteByte('-')
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// latin writes a letter as the address of a page has it, see slugify in frontend/src/format.ts.
func latin(letter rune, isUkrainian bool) string {
	if written, ok := ukrainian[letter]; ok && isUkrainian {
		return written
	}
	plain := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.M, r) { // an accent
			return -1
		}
		return r
	}, norm.NFKD.String(string(letter)))
	for _, known := range []string{string(letter), plain} {
		if written, ok := letters[known]; ok {
			return written
		}
	}
	return plain
}

var letters = map[string]string{
	"ß": "ss", "æ": "ae", "œ": "oe", "ø": "o", "ł": "l", "đ": "d", "ð": "d", "þ": "th", "ı": "i",
	"а": "a", "б": "b", "в": "v", "г": "g", "ґ": "g", "д": "d", "ђ": "dj", "е": "e", "ё": "yo", "є": "ye", "ж": "zh", "з": "z",
	"и": "i", "і": "i", "ї": "yi", "й": "y", "ј": "j", "к": "k", "л": "l", "љ": "lj", "м": "m", "н": "n", "њ": "nj", "о": "o",
	"п": "p", "р": "r", "с": "s", "т": "t", "ћ": "c", "у": "u", "ў": "u", "ф": "f", "х": "kh", "ц": "ts", "ч": "ch", "џ": "dz",
	"ш": "sh", "щ": "shch", "ъ": "", "ы": "y", "ь": "", "э": "e", "ю": "yu", "я": "ya",
	"α": "a", "β": "v", "γ": "g", "δ": "d", "ε": "e", "ζ": "z", "η": "i", "θ": "th", "ι": "i", "κ": "k", "λ": "l", "μ": "m",
	"ν": "n", "ξ": "x", "ο": "o", "π": "p", "ρ": "r", "σ": "s", "ς": "s", "τ": "t", "υ": "y", "φ": "f", "χ": "ch", "ψ": "ps", "ω": "o",
}

var ukrainian = map[rune]string{'г': "h", 'и': "y"}
