// Package tidy puts one space between the words of a text, and none around them.
package tidy

import (
	"strings"
	"unicode"
)

// Text returns s itself when it is tidy already, as most texts are that somebody has tidied before.
func Text(s string) string {
	if isTidy(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	begin := -1 // of a word
	for i, r := range s {
		if !unicode.IsSpace(r) {
			if begin < 0 {
				begin = i
			}
			continue
		}
		if begin >= 0 {
			add(&b, s[begin:i])
			begin = -1
		}
	}
	if begin >= 0 {
		add(&b, s[begin:])
	}
	return b.String()
}

func add(b *strings.Builder, word string) {
	if b.Len() > 0 {
		b.WriteByte(' ')
	}
	b.WriteString(word)
}

func isTidy(s string) bool {
	wasSpace := true
	for _, r := range s {
		isSpace := unicode.IsSpace(r)
		if isSpace && (wasSpace || r != ' ') {
			return false
		}
		wasSpace = isSpace
	}
	return !wasSpace || s == ""
}
