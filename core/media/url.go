package media

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// URL is the public URL of an image, or an empty string when it has no file.
func (i Image) URL() string { return storedURL(i.File) }

func (d Document) URL() string { return storedURL(d.File) }

// storedURL asks the backend the app installed, or uses localURL when there is none.
func storedURL(storedPath string) string {
	if storedPath == "" {
		return ""
	}
	if s := defaultStore.Load(); s != nil {
		return s.FileURL(storedPath)
	}
	return localURL(storedPath)
}

// localURL is the disk backend's convention: a file is served at /media/<path>.
func localURL(storedPath string) string {
	return "/media/" + strings.TrimPrefix(strings.TrimSpace(storedPath), "/")
}

// UseDefaultStore sets the process-wide store: a field knows only the ID of its image.
func UseDefaultStore(s *Store) { defaultStore.Store(s) }

var defaultStore atomic.Pointer[Store]

// slug reduces a name to lower-case ASCII letters and digits, with dashes between them.
func slug(name string) string {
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

// firstSlug is the slug of the first name that has one, at most 60 characters long, or "file".
func firstSlug(names ...string) string {
	for _, name := range names {
		if s := slug(name); s != "" {
			return strings.TrimRight(s[:min(len(s), 60)], "-")
		}
	}
	return "file"
}

// baseName is the last element of a client's path, which may use backslashes. It is empty
// for an empty path.
func baseName(path string) string {
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

func withoutExt(filename string) string {
	return strings.TrimSuffix(filename, filepath.Ext(filename))
}

// safeExt reports whether an extension is short and holds only ASCII letters and digits.
func safeExt(ext string) bool {
	return len(ext) >= 2 && len(ext) <= 10 && slug(ext[1:]) == strings.ToLower(ext[1:])
}
