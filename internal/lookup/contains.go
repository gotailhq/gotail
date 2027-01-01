package lookup

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// around is what may be beside a word without being a part of it.
const around = `.,;:!?()[]{}"'“”„‚‘’«»‹›`

// Words returns the first 20 different words of a search, in lower case and without the quotes and
// commas around them. Each costs a query.
func Words(text string) []string {
	var words []string
	text = strings.ReplaceAll(text, "\x00", "") // PostgreSQL has no such character
	for word := range strings.FieldsSeq(strings.ToLower(text)) {
		word = cmp.Or(strings.Trim(word, around), word)
		if len(words) < 20 && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	return words
}

// Phrase returns patterns for PostgreSQL that find a text which begins with these words, one which goes on with another
// word then, and one which has no more.
func Phrase(words []string) (begins, goesOn, all string) {
	gap := `[\s` + regexp.QuoteMeta(around) + `]`
	var forms []string
	for _, word := range words {
		forms = append(forms, anyCase(word, regexp.QuoteMeta))
	}
	begins = "^" + gap + "*" + strings.Join(forms, gap+"+")
	return begins, begins + "(" + gap + "|$)", begins + gap + "*$"
}

// Contains is true where one of the columns has text in it, in capitals or not.
func Contains(text string, columns ...string) clause.Expression {
	return contains{text: text, columns: columns}
}

// Begins is Contains for one column, whose beginning it looks at.
func Begins(text, column string) clause.Expression {
	return contains{text: text, columns: []string{column}, begins: true}
}

// Is is true where a column has this text and nothing else, in capitals or not.
func Is(text, column string) clause.Expression {
	return contains{text: text, columns: []string{column}, begins: true, ends: true}
}

// HasWord is Contains for one column and a whole word: "art" is not in "Party".
func HasWord(word, column string) clause.Expression { return hasWord{word, column} }

type hasWord struct{ word, column string }

func (w hasWord) Build(b clause.Builder) {
	_, _ = b.WriteString("' ' || CAST(")
	b.WriteQuoted(w.column)
	if b.(*gorm.Statement).Dialector.Name() == "postgres" {
		_, _ = b.WriteString(" AS TEXT) || ' ' ~ ")
		gap := `[\s` + regexp.QuoteMeta(around) + `]`
		b.AddVar(b, gap+anyCase(w.word, regexp.QuoteMeta)+gap)
		return
	}
	_, _ = b.WriteString(" AS TEXT) || ' ' GLOB ")
	gap := "[]" + strings.ReplaceAll(around, "]", "") + " ]" // the bracket has to be the first one
	b.AddVar(b, "*"+gap+anyCase(w.word, globText.Replace)+gap+"*")
}

type contains struct {
	text         string
	columns      []string
	begins, ends bool
}

var globText = strings.NewReplacer("*", "[*]", "?", "[?]", "[", "[[]")

// Build does not use LIKE. Its capitals are those of A to Z only, on SQLite and, when the
// database has the C locale, on PostgreSQL.
func (c contains) Build(b clause.Builder) {
	operator, patterns := " GLOB ", globs(c.text)
	if b.(*gorm.Statement).Dialector.Name() == "postgres" {
		operator, patterns = " ~ ", []string{anyCase(c.text, regexp.QuoteMeta)}
	}
	for i, pattern := range patterns {
		isGlob := operator == " GLOB "
		if c.begins && isGlob {
			pattern = strings.TrimPrefix(pattern, "*")
		} else if c.begins {
			pattern = "^" + pattern
		}
		if c.ends && isGlob {
			pattern = strings.TrimSuffix(pattern, "*")
		} else if c.ends {
			pattern += "$"
		}
		patterns[i] = pattern
	}
	b.WriteByte('(')
	for i, column := range c.columns {
		for j, pattern := range patterns {
			if i+j > 0 {
				b.WriteString(" OR ")
			}
			b.WriteString("CAST(")
			b.WriteQuoted(column)
			b.WriteString(" AS TEXT)" + operator)
			b.AddVar(b, pattern)
		}
	}
	b.WriteByte(')')
}

// globs has a pattern for each form of the first letter. SQLite is much slower with one that begins with a choice.
func globs(text string) []string {
	if text == "" {
		return []string{"*"}
	}
	first, size := utf8.DecodeRuneInString(text)
	var patterns []string
	for _, form := range forms(first) {
		patterns = append(patterns, "*"+globText.Replace(string(form))+anyCase(text[size:], globText.Replace)+"*")
	}
	return patterns
}

// anyCase turns "no" into "[nN][oO]", and quotes what is not a letter.
func anyCase(text string, quote func(string) string) string {
	var b strings.Builder
	for _, r := range text {
		if all := forms(r); len(all) > 1 {
			b.WriteString("[" + string(all) + "]")
		} else {
			b.WriteString(quote(string(r)))
		}
	}
	return b.String()
}

// forms returns r and its other case, but not the letters that only look like one, such as the sign for Kelvin.
func forms(r rune) []rune {
	if unicode.ToLower(r) == 'i' {
		return []rune("iIİ")
	}
	all := []rune{r}
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f != 'ſ' && f != '\u212a' {
			all = append(all, f)
		}
	}
	return all
}
