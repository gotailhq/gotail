// Package tidy puts one space between the words of a text, and none around them.
package tidy

import (
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// Text returns s itself when it is tidy already, as most texts are that somebody has tidied before.
func Text(s string) string {
	if isTidy(s) {
		return s
	}
	var b Builder
	b.Grow(len(s))
	b.WriteString(s)
	return b.String()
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

// Builder makes a tidy text of pieces. A word may be in several of them.
type Builder struct {
	b     strings.Builder
	isGap bool // before the next word
}

func (w *Builder) Grow(n int) { w.b.Grow(n) }

// Space ends a word.
func (w *Builder) Space() { w.isGap = true }

// WriteBytes does not keep s.
func (w *Builder) WriteBytes(s []byte) { w.WriteString(unsafe.String(unsafe.SliceData(s), len(s))) }

func (w *Builder) String() string { return w.b.String() }

func (w *Builder) WriteString(s string) {
	begin := 0 // of what is not written yet
	flush := func(end int) {
		if begin == end {
			return
		}
		if w.isGap && w.b.Len() > 0 {
			w.b.WriteByte(' ')
		}
		w.isGap = false
		w.b.WriteString(s[begin:end])
	}
	for i, r := range s {
		if !unicode.IsSpace(r) {
			continue
		}
		// A single space between two words is right already, so a whole sentence is written at once.
		if r == ' ' && i > begin && i+1 < len(s) && s[i+1] > ' ' && s[i+1] < utf8.RuneSelf {
			continue
		}
		flush(i)
		w.isGap, begin = true, i+utf8.RuneLen(r)
	}
	flush(len(s))
}
