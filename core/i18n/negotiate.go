package i18n

import (
	"sort"
	"strings"

	"golang.org/x/text/language"
)

// NegotiateLanguage picks one of the available locales: the user's preference, then
// the Accept-Language header, then def.
func NegotiateLanguage(userPref, acceptHeader string, available []string, def string) string {
	avail := make(map[string]bool, len(available))
	for _, l := range available {
		avail[strings.ToLower(l)] = true
	}

	if loc, ok := matchLocale(userPref, avail); ok {
		return loc
	}
	if acceptHeader != "" {
		tags, _, err := language.ParseAcceptLanguage(acceptHeader)
		if err == nil {
			for _, t := range tags {
				if loc, ok := matchLocale(t.String(), avail); ok {
					return loc
				}
			}
		}
	}
	if avail[strings.ToLower(def)] {
		return def
	}
	// Last resort: first available locale.
	for _, l := range available {
		return l
	}
	return def
}

// matchLocale finds an available locale equal to the tag or to its base language, so
// "en-US" matches "en".
func matchLocale(tag string, avail map[string]bool) (string, bool) {
	tag = strings.TrimSpace(strings.ToLower(tag))
	if tag == "" {
		return "", false
	}
	l, _ := language.Parse(tag)
	base, _ := l.Base()
	for _, loc := range sortedKeys(avail) {
		if loc == tag || loc == base.String() {
			return loc, true
		}
	}
	return "", false
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out) // Deterministic order for stable matching.
	return out
}
